package importv1

import (
	"archive/zip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/backup"
	"github.com/craftarr/craftarr/v2/internal/notify"
	"github.com/craftarr/craftarr/v2/internal/secret"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const v1EncKey = "0123456789abcdef0123456789abcdef" // 32 caractères, comme secrets.json

// v1Encrypt reproduit config/encryption.js de la v1.
func v1Encrypt(t *testing.T, plain string) string {
	blk, _ := aes.NewCipher([]byte(v1EncKey))
	gcm, _ := cipher.NewGCM(blk)
	iv := make([]byte, 12)
	rand.Read(iv)
	sealed := gcm.Seal(nil, iv, []byte(plain), nil)
	data, tag := sealed[:len(sealed)-16], sealed[len(sealed)-16:]
	return base64.StdEncoding.EncodeToString(append(append(iv, tag...), data...))
}

func sha(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// fixture : une installation v1 complète dans un dossier temporaire.
func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	schema, err := os.ReadFile("testdata/v1_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, "craftarr.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(string(schema)); err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("mot de passe v1"), 4)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s : %v", q, err)
		}
	}
	exec(`INSERT INTO schema_migrations (version, name) VALUES (1, '001_initial.sql')`)
	exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES ('u-admin', 'alix', ?, 'admin', '2025-01-02 10:00:00')`, string(hash))
	exec(`INSERT INTO users (id, username, password_hash, role, totp_enabled, totp_secret, recovery_codes) VALUES ('u-mod', 'modo', ?, 'user', 1, ?, ?)`,
		string(hash), v1Encrypt(t, "JBSWY3DPEHPK3PXP"), `["`+auth.HashRecoveryCode("ABCD-EF01-2345-6789")+`"]`)
	exec(`INSERT INTO users (id, username, password_hash, role, totp_enabled, totp_secret) VALUES ('u-tiers', 'tiers', ?, 'user', 1, 'illisible')`, string(hash))
	exec(`INSERT INTO users (id, username, password_hash, role, disabled) VALUES ('u-old', 'ancien', ?, 'user', 1)`, string(hash))
	srv := `INSERT INTO servers (id, name, modpack_id, modpack_name, modpack_source, modpack_version, modpack_version_id, port,
		rcon_password_encrypted, ram_mb, max_players, motd, difficulty, mc_version, loader_type, loader_version, sleep_mode, hostname, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'x', ?, ?, ?, ?, ?, ?, ?, ?, ?, '2025-03-01 08:00:00')`
	exec(srv, "s-pack", "All the Mods", "123", "ATM 9", "curseforge", "0.3.2", "456", 25570, 8192, 12, "Salut §aTous", "hard", "1.20.1", "forge", "47.2.0", "stop", "atm.example.org")
	exec(srv, "s-paper", "Survie", "paper-1.21", "paper-1.21", "vanilla", nil, nil, 25565, 2048, 20, "", "normal", "1.21", "paper", nil, "off", nil)
	exec(`INSERT INTO server_permissions VALUES ('u-mod', 's-paper', 'view,console,players,power')`)
	exec(`INSERT INTO server_permissions VALUES ('u-admin', 's-paper', 'view')`) // ignoré : administrateur
	exec(`INSERT INTO api_keys (id, user_id, name, prefix, hash, read_only) VALUES ('k1', 'u-admin', 'script', 'cra_AbCd', ?, 1)`, sha("cra_cle-valide"))
	exec(`INSERT INTO api_keys (id, user_id, name, prefix, hash, server_ids_json) VALUES ('k2', 'u-admin', 'limitée', 'cra_Zz', ?, '["s-paper"]')`, sha("cra_limitee"))
	exec(`INSERT INTO api_keys (id, user_id, name, prefix, hash, revoked) VALUES ('k3', 'u-admin', 'révoquée', 'cra_Rv', ?, 1)`, sha("cra_revoquee"))
	exec(`INSERT INTO api_keys (id, user_id, name, prefix, hash, scopes_json) VALUES ('k4', 'u-admin', 'portée', 'cra_Sc', ?, '["servers:read"]')`, sha("cra_portee"))
	exec(`INSERT INTO players (server_id, username, uuid, first_seen, last_seen, playtime_seconds, session_count) VALUES
		('s-paper', 'Steve', 'uuid-1', '2025-03-02 10:00:00', '2025-04-01 18:30:00', 7200, 4)`)
	exec(`INSERT INTO player_events (server_id, player_name, type, detail, timestamp) VALUES
		('s-paper', 'Steve', 'join', NULL, '2025-04-01 18:00:00'), ('s-paper', 'Steve', 'chat', 'salut', '2025-04-01 18:01:00'),
		('s-paper', 'Steve', 'death', 'Steve was slain by Zombie', '2025-04-01 18:02:00'), ('s-paper', 'Steve', 'kick', 'spam', '2025-04-01 18:29:00'),
		('s-paper', 'Steve', 'leave', 'Kicked', '2025-04-01 18:30:00'), ('s-paper', 'Steve', 'join', NULL, '2025-04-02 18:00:00')`)
	exec(`INSERT INTO activity_log (user_id, username, ip, action, server_id, details, created_at) VALUES
		('u-admin', 'alix', '10.0.0.2', 'server.start', 's-paper', 'ok', '2025-04-01 18:00:00')`)
	sched := `INSERT INTO schedules (id, server_id, name, trigger_type, cron_expr, interval_mins, event_name, only_if_players, steps_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	exec(sched, "a1", "s-paper", "Redémarrage nocturne", "cron", "30 4 * * 1-5", nil, nil, "any",
		`[{"type":"say","message":"Redémarrage dans 5 min"},{"type":"wait","seconds":240},{"type":"say","message":"1 min"},{"type":"wait","seconds":60},{"type":"power","action":"restart"}]`)
	exec(sched, "a2", "s-paper", "Sauvegarde", "interval", nil, 120, nil, "any", `[{"type":"backup"}]`)
	exec(sched, "a3", "s-paper", "Annonce si vide", "interval", nil, 60, nil, "empty", `[{"type":"say","message":"x"}]`)
	exec(sched, "a4", "s-paper", "Au démarrage", "event", nil, nil, "server:started", "any", `[{"type":"command","command":"/time set day"}]`)
	exec(sched, "a5", "s-paper", "Complexe", "interval", nil, 60, nil, "any", `[{"type":"backup"},{"type":"command","command":"say fini"}]`)
	exec(sched, "a6", "s-paper", "Rapide", "interval", nil, 5, nil, "online", `[{"type":"command","command":"save-all"}]`)
	exec(sched, "a7", "s-paper", "Vide", "event", nil, nil, "server:empty", "any", `[{"type":"power","action":"stop"}]`)
	exec(sched, "a8", "s-paper", "Inconnu", "event", nil, nil, "server:explode", "any", `[{"type":"backup"}]`)
	exec(sched, "a9", "s-paper", "Boucle", "event", nil, nil, "server:started", "any", `[{"type":"power","action":"restart"}]`)
	exec(`INSERT INTO app_settings (key, value) VALUES ('notify_webhook_url', 'https://discord.com/api/webhooks/1/jeton')`)
	exec(`INSERT INTO api_sources (id, name, base_url, api_key_encrypted, format, is_builtin) VALUES ('cf', 'CurseForge', 'https://api.curseforge.com', ?, 'curseforge', 1)`, v1Encrypt(t, "cle-curseforge"))
	exec(`UPDATE servers SET bluemap_enabled = 1, bluemap_port = 8123, geyser_enabled = 1, geyser_port = 19140, sleep_after_minutes = 15, auto_update = 1 WHERE id = 's-pack'`)
	exec(`INSERT INTO app_settings (key, value) VALUES ('router_enabled', '1'), ('router_domain', 'mc.example.org')`)
	exec(`INSERT INTO api_sources (id, name, base_url, api_key_encrypted, format, field_mapping_json) VALUES ('perso', 'Maison', 'https://packs.example.org/api', ?, 'custom', '{"_itemsPath":"data","name":"title"}')`, v1Encrypt(t, "cle-perso"))
	exec(`INSERT INTO metrics_hourly (server_id, ts, cpu, mem_mb, players, cpu_max) VALUES ('s-pack', ?, 50, 2048, 3, 100000), ('s-pack', 3600, 1, 1, 1, 1)`, time.Now().Unix()/3600*3600)
	exec(`INSERT INTO backups (id, server_id, filename, path, trigger, created_at) VALUES ('b1', 's-paper', 'a.zip', '/data/backups/a.zip', 'manual', '2025-03-05 12:00:00')`)
	exec(`INSERT INTO backups (id, server_id, filename, path, format) VALUES ('b2', 's-paper', 'b.tar.zst', '/data/backups/b.tar.zst', 'zst')`)
	exec(`INSERT INTO backups (id, server_id, filename, path) VALUES ('b3', 's-paper', 'perdu.zip', '/data/backups/perdu.zip')`)
	os.MkdirAll(filepath.Join(dir, "backups", "s-paper"), 0o755)
	if zf, err := os.Create(filepath.Join(dir, "backups", "s-paper", "a.zip")); err == nil {
		zw := zip.NewWriter(zf)
		w, _ := zw.Create("world/level.dat")
		w.Write([]byte("ancien monde"))
		zw.Close()
		zf.Close()
	}
	// prégénération en cours, profil actif nommé, un profil rangé, sauvegarde hors site
	exec(`UPDATE servers SET pregen_enabled = 1, pregen_radius = 5000, pregen_worlds = 'minecraft:overworld,minecraft:the_nether',
		pregen_status = 'running', pregen_progress = 42.5, active_profile_name = 'Principal', offsite_enabled = 1 WHERE id = 's-paper'`)
	exec(`INSERT INTO server_profiles (id, server_id, name, modpack_id, modpack_name, modpack_source, mc_version, loader_type, created_at)
		VALUES ('p1', 's-paper', 'Créatif', 'fabric-1.20', 'fabric-1.20', 'vanilla', '1.20.4', 'fabric', '2025-02-01 09:00:00')`)
	prof := filepath.Join(dir, "servers", "s-paper", "profiles", "p1", "world")
	os.MkdirAll(prof, 0o755)
	os.WriteFile(filepath.Join(prof, "level.dat"), []byte("créatif"), 0o644)
	exec(`INSERT INTO app_settings (key, value, is_secret) VALUES ('offsite_repository', '/mnt/offsite', 0), ('offsite_password', ?, 1),
		('offsite_env', ?, 1), ('offsite_keep_daily', '3', 0)`, v1Encrypt(t, "mot-de-passe-distant"), v1Encrypt(t, "AWS_ACCESS_KEY_ID=identifiant\n"))
	os.WriteFile(filepath.Join(dir, "secrets.json"), []byte(`{"jwt_secret":"x","encryption_key":"`+v1EncKey+`"}`), 0o600)
	world := filepath.Join(dir, "servers", "s-paper", "server", "world")
	os.MkdirAll(world, 0o755)
	os.WriteFile(filepath.Join(world, "level.dat"), []byte("monde"), 0o644)
	os.WriteFile(filepath.Join(dir, "servers", "s-paper", "server", "server.properties"), []byte("motd=Survie\n"), 0o644)
	return dir
}

func target(t *testing.T) (*store.Store, string, []byte, *notify.Service) {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(data, "craftarr.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	key := make([]byte, 32)
	rand.Read(key)
	return st, data, key, notify.New(st, key, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// fakeArchiver : service de sauvegarde factice (conversions et dépôt hors site enregistrés).
type fakeArchiver struct {
	zips    []string
	notes   []string
	offsite *backup.OffsiteConfig
}

func (f *fakeArchiver) Available() bool { return true }
func (f *fakeArchiver) ImportArchive(_ context.Context, srvID, zipPath string, at time.Time, note string) (*store.Backup, error) {
	f.zips = append(f.zips, zipPath)
	f.notes = append(f.notes, note+" @"+at.UTC().Format("2006-01-02 15:04"))
	return &store.Backup{ID: store.NewID(), ServerID: srvID}, nil
}
func (f *fakeArchiver) Offsite(context.Context) (backup.OffsiteConfig, bool, error) {
	if f.offsite == nil {
		return backup.OffsiteConfig{}, false, nil
	}
	return *f.offsite, true, nil
}
func (f *fakeArchiver) SetOffsite(_ context.Context, c backup.OffsiteConfig) error {
	f.offsite = &c
	return nil
}

func TestImport(t *testing.T) {
	ctx := context.Background()
	v1 := fixture(t)
	before, _ := os.ReadFile(filepath.Join(v1, "craftarr.db"))
	st, data, key, nt := target(t)
	// la v2 a déjà un compte « alix » et un serveur sur 25565
	h, _ := auth.HashPassword("mot de passe v2 !")
	st.CreateUser(ctx, &store.User{Username: "alix", PasswordHash: h, Role: "admin"})
	st.CreateServer(ctx, &store.Server{Name: "Existant", Kind: "vanilla", RAMMB: 1024, Port: 25565})

	arch := &fakeArchiver{}
	opt := Options{From: v1, DataDir: data, Key: key, Hooks: nt, Backups: arch}
	// à blanc : rien n'est écrit
	dry, err := Run(ctx, st, opt)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := st.CountUsers(ctx); n != 1 || dry.Servers != 2 || dry.Users != 3 || dry.Bytes == 0 || dry.Profiles != 1 || dry.Backups != 1 ||
		!dry.Offsite || len(arch.zips) != 0 || arch.offsite != nil {
		t.Fatalf("à blanc : %d comptes en base, rapport %+v", n, dry)
	}
	if _, err := os.Stat(filepath.Join(data, "servers")); err == nil {
		entries, _ := os.ReadDir(filepath.Join(data, "servers"))
		if len(entries) > 0 {
			t.Fatal("fichiers copiés à blanc")
		}
	}

	opt.Apply = true
	rep, err := Run(ctx, st, opt)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Users != 3 || rep.TwoFactor != 1 || rep.Servers != 2 || rep.Grants != 1 || rep.Keys != 2 || rep.Players != 1 || rep.Audit != 1 ||
		rep.Automations != 7 || rep.Webhooks != 1 || !rep.CurseForgeKey || rep.Files != 3 || rep.Profiles != 1 || rep.Pregen != 1 ||
		rep.Backups != 1 || !rep.Offsite {
		t.Fatalf("rapport = %+v", rep)
	}
	notes := strings.Join(rep.Notes, "\n")
	for _, want := range []string{"« alix » : déjà présent", "port 25565 est déjà pris", "port 19140 en TCP",
		"laissé désactivé : un serveur utilise le port 25565", "« portée »", "« tiers » : double authentification non reprise", "1 sauvegarde(s) de la v1 au format zst",
		"1 sauvegarde(s) de la v1 introuvable", "tous les serveurs"} {
		if !strings.Contains(notes, want) {
			t.Errorf("note manquante %q dans :\n%s", want, notes)
		}
	}
	if strings.Contains(notes, "jeton") || strings.Contains(notes, "cle-curseforge") || strings.Contains(notes, "cle-perso") || strings.Contains(notes, "mot-de-passe-distant") {
		t.Fatal("un secret apparaît dans le rapport")
	}

	// modules, veille, sous-domaine, catalogue, routeur et mesures
	var pack *store.Server
	if all, _ := st.ListServers(ctx); true {
		for _, s := range all {
			if s.Kind == "modpack" {
				pack = s
			}
		}
	}
	if e := pack.Extras; e.MapPort != 8123 || e.BedrockPort != 19140 || !e.Floodgate || e.SleepMode != "stop" || e.SleepMinutes != 15 || e.Subdomain != "atm" || !e.AutoUpdate {
		t.Errorf("modules = %+v", e)
	}
	if src, _ := st.Sources(ctx); rep.Sources != 1 || len(src) != 1 || !strings.Contains(src[0].Config, `"items":"data"`) || !strings.Contains(src[0].Config, `"title":"title"`) {
		t.Errorf("catalogues = %+v", src)
	}
	if rc, _ := st.Router(ctx); rc.Enabled || rc.Domain != "mc.example.org" {
		t.Errorf("routeur = %+v", rc)
	}
	var mem, cpuMax float64
	if err := st.DB.QueryRow(`SELECT mem, cpu_max FROM metrics_hour WHERE server_id = ?`, pack.ID).Scan(&mem, &cpuMax); err != nil || rep.Metrics != 1 || mem != 2048<<20 || cpuMax != 1 {
		t.Errorf("mesures : %v %v %v %d", mem, cpuMax, err, rep.Metrics)
	}

	// la v1 est intacte
	after, _ := os.ReadFile(filepath.Join(v1, "craftarr.db"))
	if string(before) != string(after) {
		t.Fatal("la base v1 a été modifiée")
	}
	if _, err := os.Stat(filepath.Join(v1, "craftarr.db-wal")); err == nil {
		t.Fatal("WAL créé dans la v1")
	}

	// comptes : le mot de passe v1 fonctionne, l'ancien compte reste désactivé, « alix » garde son mot de passe v2
	modo, err := st.UserByName(ctx, "modo")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := auth.VerifyPassword(modo.PasswordHash, "mot de passe v1"); !ok || !auth.IsLegacyHash(modo.PasswordHash) {
		t.Fatal("mot de passe v1 refusé")
	}
	if old, _ := st.UserByName(ctx, "ancien"); old == nil || !old.Disabled {
		t.Fatal("compte désactivé perdu")
	}
	alix, _ := st.UserByName(ctx, "alix")
	if ok, _ := auth.VerifyPassword(alix.PasswordHash, "mot de passe v2 !"); !ok {
		t.Fatal("le compte v2 existant a été modifié")
	}

	// serveurs, fichiers, réglages, droits
	all, _ := st.ListServers(ctx)
	byName := map[string]*store.Server{}
	for _, s := range all {
		byName[s.Name] = s
	}
	paper, pack := byName["Survie"], byName["All the Mods"]
	if paper == nil || pack == nil || paper.Kind != "paper" || paper.Port == 25565 || pack.Kind != "modpack" || pack.Port != 25570 ||
		pack.Pack.ProjectID != "123" || pack.Pack.Loader != "forge" || pack.RAMMB != 8192 || pack.Settings["motd"] != "Salut §aTous" ||
		pack.Settings["difficulty"] != "hard" || pack.Settings["max-players"] != "12" {
		t.Fatalf("serveurs = %+v / %+v", paper, pack)
	}
	if b, err := os.ReadFile(filepath.Join(data, "servers", paper.ID, "server", "world", "level.dat")); err != nil || string(b) != "monde" {
		t.Fatalf("monde non copié : %v", err)
	}
	// les deux mondes sont indépendants : écrire dans la v2 ne touche pas la v1
	f, _ := os.OpenFile(filepath.Join(data, "servers", paper.ID, "server", "world", "level.dat"), os.O_WRONLY, 0)
	f.WriteAt([]byte("MONDE"), 0)
	f.Close()
	if b, _ := os.ReadFile(filepath.Join(v1, "servers", "s-paper", "server", "world", "level.dat")); string(b) != "monde" {
		t.Fatal("le monde de la v1 a été modifié par la v2")
	}
	if p, ok, _ := st.ServerPerms(ctx, modo.ID, paper.ID); !ok || !auth.Perm(p).Has(auth.PermConsole|auth.PermPlayers|auth.PermControl) || auth.Perm(p).Has(auth.PermFilesRead) {
		t.Fatalf("droits = %v", auth.Perm(p).Names())
	}

	// clé d'API v1 toujours valable, en lecture seule
	k, u, err := st.APIKeyUser(ctx, auth.HashToken("cra_cle-valide"), store.Now())
	if err != nil || u.Username != "alix" || !k.ReadOnly {
		t.Fatalf("clé : %v", err)
	}

	// joueurs, automatisations
	pl, _ := st.Players(ctx, paper.ID)
	if len(pl) != 1 || pl[0].Name != "Steve" || pl[0].Playtime != 7_200_000 {
		t.Fatalf("joueurs = %+v", pl)
	}
	evs, _ := st.PlayerEvents(ctx, paper.ID, "steve", store.PlayerEventFilter{Limit: 20})
	if len(evs) != 7 || evs[2].Type != "leave" || !strings.Contains(string(evs[2].Data), `"durationMs":1800000`) || evs[3].Type != "admin" || evs[4].Detail != "was slain by Zombie" {
		t.Fatalf("historique de Steve = %+v", evs)
	}
	if open, _ := st.OpenPlayerSessions(ctx, paper.ID); len(open) != 0 {
		t.Fatalf("sessions laissées ouvertes : %v", open)
	}
	// double authentification reprise : secret rechiffré, code de secours v1 valable
	modo, _ = st.UserByName(ctx, "modo")
	if !modo.TOTP {
		t.Fatal("2FA de modo non reprise")
	}
	if n, ct, err := st.Secret(ctx, "totp", modo.ID); err != nil {
		t.Fatal(err)
	} else if plain, err := secret.NewBox(key).Open("totp", modo.ID, n, ct); err != nil || string(plain) != "JBSWY3DPEHPK3PXP" {
		t.Fatal("secret TOTP illisible")
	}
	if ok, _ := st.UseRecoveryCode(ctx, modo.ID, auth.HashRecoveryCode("abcd-ef01-2345-6789")); !ok {
		t.Fatal("code de secours v1 refusé")
	}
	if tiers, _ := st.UserByName(ctx, "tiers"); tiers.TOTP {
		t.Fatal("2FA sans secret lisible activée")
	}
	// clé limitée : rattachée au serveur v2 correspondant
	lk, _, err2 := st.APIKeyUser(ctx, auth.HashToken("cra_limitee"), store.Now())
	if err2 != nil || len(lk.Servers) != 1 || lk.Servers[0] != paper.ID {
		t.Fatalf("clé limitée = %+v, %v", lk, err2)
	}
	autos, _ := st.Automations(ctx, paper.ID)
	got := map[string]store.Automation{}
	for _, a := range autos {
		got[a.Name] = a
	}
	if a := got["Redémarrage nocturne"]; a.Action != "steps" || a.Trigger != "daily" || a.At != "04:30" || a.Days != 31 || len(a.Steps) != 5 ||
		a.Steps[1].Seconds != 240 || a.Steps[4].Action != "restart" {
		t.Fatalf("redémarrage = %+v", a)
	}
	if a := got["Annonce si vide"]; a.Action != "steps" || a.Players != "empty" || len(a.Steps) != 1 || a.Steps[0].Message != "x" {
		t.Fatalf("annonce = %+v", a)
	}
	if a := got["Au démarrage"]; a.Action != "command" || a.Command != "time set day" || a.Trigger != "event" || a.Event != "server.started" {
		t.Fatalf("événement = %+v", a)
	}
	if a := got["Complexe"]; a.Action != "steps" || len(a.Steps) != 2 || a.Steps[1].Command != "say fini" {
		t.Fatalf("suite = %+v", a)
	}
	if a := got["Rapide"]; a.Trigger != "cron" || a.Cron != "*/5 * * * *" || a.Players != "online" {
		t.Fatalf("intervalle court = %+v", a)
	}
	if a := got["Vide"]; a.Event != "server.empty" || a.Action != "stop" {
		t.Fatalf("serveur vide = %+v", a)
	}
	for _, want := range []string{"« Inconnu »", "« Boucle »"} {
		if !strings.Contains(strings.Join(rep.Notes, "\n"), want) {
			t.Fatalf("note manquante %s : %v", want, rep.Notes)
		}
	}
	if a := got["Sauvegarde"]; a.Action != "backup" || a.Trigger != "interval" || a.EveryMinutes != 120 {
		t.Fatalf("sauvegarde = %+v", a)
	}

	// clé CurseForge rechiffrée avec la clé de la v2
	n, ct, err := st.Secret(ctx, "instance", "curseforge_api_key")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := secret.NewBox(key).Open("instance", "curseforge_api_key", n, ct); err != nil || string(plain) != "cle-curseforge" {
		t.Fatal("clé CurseForge illisible")
	}
	hooks, _ := st.Webhooks(ctx)
	if len(hooks) != 1 || hooks[0].Kind != "discord" || hooks[0].Host != "discord.com" {
		t.Fatalf("webhooks = %+v", hooks)
	}

	// sauvegarde ZIP convertie, datée de sa création v1
	if len(arch.zips) != 1 || filepath.Base(arch.zips[0]) != "a.zip" || arch.notes[0] != "Reprise v1 · manuelle @2025-03-05 12:00" {
		t.Fatalf("conversions = %v %v", arch.zips, arch.notes)
	}
	// dépôt hors site : secrets déchiffrés avec la clé v1, rétention reprise
	if o := arch.offsite; o == nil || o.Repository != "/mnt/offsite" || o.Password != "mot-de-passe-distant" || o.Env["AWS_ACCESS_KEY_ID"] != "identifiant" ||
		o.KeepDaily != 3 || o.KeepWeekly != 4 || !o.Enabled {
		t.Fatalf("hors site = %+v", arch.offsite)
	}
	// profil actif nommé, profil rangé copié
	if paper.ProfileName != "Principal" {
		t.Fatalf("nom du profil actif = %q", paper.ProfileName)
	}
	profs, _ := st.Profiles(ctx, paper.ID)
	if len(profs) != 1 || profs[0].Name != "Créatif" || profs[0].Kind != "fabric" || profs[0].MCVersion != "1.20.4" {
		t.Fatalf("profils = %+v", profs)
	}
	if b, err := os.ReadFile(filepath.Join(data, "servers", paper.ID, "profiles", profs[0].ID, "world", "level.dat")); err != nil || string(b) != "créatif" {
		t.Fatalf("profil non copié : %v", err)
	}
	// prégénération : reprise avec son avancement
	if pg, _ := st.PregenOf(ctx, paper.ID); !pg.Enabled || pg.Radius != 5000 || pg.Worlds != "minecraft:overworld,minecraft:the_nether" || pg.Progress != 42.5 || pg.Status != "" {
		t.Fatalf("prégénération = %+v", pg)
	}

	// relancé : rien n'est importé deux fois
	again, err := Run(ctx, st, opt)
	if err != nil {
		t.Fatal(err)
	}
	if again.Users+again.Servers+again.Keys+again.Players+again.Audit+again.Automations+again.Webhooks+again.Grants+again.Profiles+again.Backups != 0 || again.Skipped == 0 || len(arch.zips) != 1 {
		t.Fatalf("second passage = %+v", again)
	}
	if all2, _ := st.ListServers(ctx); len(all2) != len(all) {
		t.Fatal("serveurs dupliqués")
	}
}

func TestRefusesNonV1AndSameDir(t *testing.T) {
	st, data, key, _ := target(t)
	if _, err := Run(context.Background(), st, Options{From: t.TempDir(), DataDir: data, Key: key}); err == nil {
		t.Fatal("dossier vide accepté")
	}
	if _, err := Run(context.Background(), st, Options{From: data, DataDir: data, Key: key}); err == nil {
		t.Fatal("même dossier accepté")
	}
}

func TestCron(t *testing.T) {
	cases := map[string]string{
		"0 4 * * *":     "daily 04:00 127",
		"15 23 * * 0,6": "daily 23:15 96",
		"*/30 * * * *":  "interval 30",
		"0 */6 * * *":   "interval 360",
		"0 4 1 * *":     "",
		"5 */2 * * *":   "",
		"0 4 * * MON":   "",
	}
	for expr, want := range cases {
		var a store.Automation
		ok := cronToAuto(expr, &a)
		got := ""
		if ok && a.Trigger == "daily" {
			got = a.Trigger + " " + a.At + " " + strconv.Itoa(a.Days)
		} else if ok {
			got = a.Trigger + " " + strconv.Itoa(a.EveryMinutes)
		}
		if got != want {
			t.Errorf("%q → %q, attendu %q", expr, got, want)
		}
	}
}

// TestWriteFixture écrit l'installation v1 de test dans $IMPORTV1_FIXTURE (essais manuels de bout en bout).
func TestWriteFixture(t *testing.T) {
	out := os.Getenv("IMPORTV1_FIXTURE")
	if out == "" {
		t.Skip("IMPORTV1_FIXTURE non défini")
	}
	if err := os.CopyFS(out, os.DirFS(fixture(t))); err != nil {
		t.Fatal(err)
	}
}
