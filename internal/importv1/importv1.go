// Package importv1 reprend les données d'une installation de Craftarr v1 : comptes, droits, clés d'API,
// serveurs (avec leurs fichiers), joueurs, journal d'activité, automatisations, webhook et clé CurseForge.
//
// Garanties :
//   - la v1 n'est jamais modifiée : sa base est lue sur une copie (voir legacy.go), ses fichiers sont copiés ;
//   - à blanc par défaut : Run sans Apply produit le rapport sans rien écrire ;
//   - relançable : chaque élément importé est noté dans v1_imports et n'est pas importé deux fois ;
//   - rien n'est élargi : ce que la v2 ne sait pas représenter (clé d'API limitée à certains serveurs,
//     automatisation conditionnelle…) n'est pas importé et figure dans le rapport.
package importv1

import (
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/automation"
	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/install"
	"github.com/craftarr/craftarr/v2/internal/router"
	"github.com/craftarr/craftarr/v2/internal/secret"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// Hooks : validation et chiffrement des URL de webhook (fournis par le service de notifications).
type Hooks interface {
	CheckURL(raw string) (host string, err error)
	Seal(id, raw string) (nonce, ct []byte)
}

type Options struct {
	From    string // dossier de données de la v1 (contient craftarr.db, secrets.json, servers/)
	DataDir string // dossier de données de la v2
	Key     []byte // clé maîtresse de la v2
	V1Key   string // ENCRYPTION_KEY de la v1 si elle n'est pas dans secrets.json
	Apply   bool   // false : à blanc
	Hooks   Hooks
	Backups Archiver  // conversion des sauvegardes ZIP et dépôt hors site (facultatif)
	Out     io.Writer // progression (facultatif)
}

// Report : ce qui est (ou serait) importé, et tout ce qui ne l'est pas.
type Report struct {
	Users, Grants, Keys, Servers, Players, Audit, Automations, Webhooks int
	TwoFactor                                                           int // comptes dont la double authentification est reprise
	Files                                                               int
	Bytes                                                               int64
	Profiles, Pregen, Backups                                           int // profils rangés, prégénérations, sauvegardes converties
	BackupBytes                                                         int64
	Sources, Metrics                                                    int // catalogues personnalisés, mesures horaires
	CurseForgeKey, Offsite                                              bool
	Skipped                                                             int // déjà importés lors d'un passage précédent
	Notes                                                               []string
}

func (r *Report) note(format string, a ...any) { r.Notes = append(r.Notes, fmt.Sprintf(format, a...)) }

type run struct {
	o       Options
	st      *store.Store
	v1      *sql.DB
	v1key   []byte
	r       *Report
	users   map[string]string // id v1 → id v2
	admins  map[string]bool   // ids v1 des administrateurs
	names   map[string]string // id v1 → nom
	servers map[string]string // id v1 → id v2
	snames  map[string]string // id v1 → nom
}

var ErrNotV1 = errors.New("ce dossier ne contient pas de base Craftarr v1")

// Run importe (ou simule l'import de) la v1 située dans o.From vers la base st.
func Run(ctx context.Context, st *store.Store, o Options) (*Report, error) {
	if o.Out == nil {
		o.Out = io.Discard
	}
	dbPath := filepath.Join(o.From, "craftarr.db")
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("%w : %s introuvable", ErrNotV1, dbPath)
	}
	if abs1, abs2 := absPath(o.From), absPath(o.DataDir); abs1 == abs2 {
		return nil, errors.New("le dossier de la v1 et celui de la v2 doivent être différents")
	}
	v1, closeV1, err := openV1(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	defer closeV1()
	r := &run{o: o, st: st, v1: v1, r: &Report{}, users: map[string]string{}, admins: map[string]bool{}, names: map[string]string{},
		servers: map[string]string{}, snames: map[string]string{}}
	r.v1key = r.loadV1Key()
	steps := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"comptes", r.importUsers},
		{"serveurs", r.importServers},
		{"profils", r.importProfiles},
		{"sauvegardes", r.importBackups},
		{"droits", r.importGrants},
		{"clés d'API", r.importKeys},
		{"joueurs", r.importPlayers},
		{"historique des joueurs", r.importPlayerEvents},
		{"automatisations", r.importAutomations},
		{"journal d'activité", r.importAudit},
		{"réglages", r.importSettings},
		{"hors site", r.importOffsite},
		{"non repris", r.leftovers},
	}
	for _, s := range steps {
		if err := ctx.Err(); err != nil {
			return r.r, err
		}
		fmt.Fprintf(o.Out, "· %s\n", s.name)
		if err := s.fn(ctx); err != nil {
			return r.r, fmt.Errorf("%s : %w", s.name, err)
		}
	}
	return r.r, nil
}

func absPath(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return filepath.Clean(a)
}

// ---- correspondances v1 → v2 ----

func (r *run) mapped(ctx context.Context, kind, v1 string) (string, bool) {
	var id string
	err := r.st.DB.QueryRowContext(ctx, `SELECT v2_id FROM v1_imports WHERE kind = ? AND v1_id = ?`, kind, v1).Scan(&id)
	return id, err == nil
}

func (r *run) remember(ctx context.Context, kind, v1, v2 string) error {
	if !r.o.Apply {
		return nil
	}
	_, err := r.st.DB.ExecContext(ctx, `INSERT INTO v1_imports (kind, v1_id, v2_id, at) VALUES (?, ?, ?, ?)
		ON CONFLICT (kind, v1_id) DO UPDATE SET v2_id = excluded.v2_id, at = excluded.at`, kind, v1, v2, store.Now())
	return err
}

// ms convertit un horodatage SQLite de la v1 (UTC, « AAAA-MM-JJ HH:MM:SS » ou ISO) en millisecondes.
func ms(s sql.NullString) int64 {
	if !s.Valid || s.String == "" {
		return 0
	}
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339Nano, "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, s.String, time.UTC); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func orNow(v int64) int64 {
	if v == 0 {
		return store.Now()
	}
	return v
}

// ---- secrets de la v1 (AES-256-GCM : base64(iv[12] | tag[16] | données)) ----

func (r *run) loadV1Key() []byte {
	k := r.o.V1Key
	if k == "" {
		var s struct {
			EncryptionKey string `json:"encryption_key"`
		}
		if b, err := os.ReadFile(filepath.Join(r.o.From, "secrets.json")); err == nil && json.Unmarshal(b, &s) == nil {
			k = s.EncryptionKey
		}
	}
	if len(k) < 32 {
		return nil
	}
	return []byte(k[:32])
}

func (r *run) decrypt(v sql.NullString) (string, error) {
	if !v.Valid || v.String == "" {
		return "", errors.New("vide")
	}
	if r.v1key == nil {
		return "", errors.New("clé de chiffrement de la v1 absente (secrets.json ou ENCRYPTION_KEY)")
	}
	buf, err := base64.StdEncoding.DecodeString(v.String)
	if err != nil || len(buf) < 28 {
		return "", errors.New("valeur chiffrée illisible")
	}
	blk, err := aes.NewCipher(r.v1key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return "", err
	}
	iv, tag, data := buf[:12], buf[12:28], buf[28:]
	plain, err := gcm.Open(nil, iv, append(append([]byte{}, data...), tag...), nil)
	if err != nil {
		return "", errors.New("déchiffrement impossible (mauvaise clé ?)")
	}
	return string(plain), nil
}

// ---- comptes ----

// importTOTP reprend la double authentification : secret déchiffré avec la clé v1 et rechiffré avec
// celle de la v2, codes de secours repris tels quels (même empreinte SHA-256).
func (r *run) importTOTP(ctx context.Context, userID, name string, enc sql.NullString, codes string) error {
	sec, err := r.decrypt(enc)
	if err == nil {
		if _, err2 := auth.TOTPCode(sec, time.Now()); err2 != nil {
			err = errors.New("secret illisible")
		}
	}
	if err != nil || len(r.o.Key) == 0 {
		if err == nil {
			err = errors.New("clé de la v2 absente")
		}
		r.r.note("Compte « %s » : double authentification non reprise (%v) ; elle sera à réactiver.", name, err)
		return nil
	}
	var hashes []string
	json.Unmarshal([]byte(codes), &hashes)
	r.r.TwoFactor++
	if !r.o.Apply {
		return nil
	}
	n, ct := secret.NewBox(r.o.Key).Seal("totp", userID, []byte(sec))
	if err := r.st.PutSecret(ctx, "totp", userID, n, ct); err != nil {
		return err
	}
	return r.st.EnableTOTP(ctx, userID, 0, hashes)
}

func (r *run) importUsers(ctx context.Context) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT id, username, password_hash, role, disabled, totp_enabled, totp_secret, coalesce(recovery_codes, ''), created_at FROM users ORDER BY created_at`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, hash, role, codes string
		var disabled, totp int
		var created, totpSecret sql.NullString
		if err := rows.Scan(&id, &name, &hash, &role, &disabled, &totp, &totpSecret, &codes, &created); err != nil {
			return err
		}
		r.names[id] = name
		r.admins[id] = role == "admin"
		if v2, ok := r.mapped(ctx, "user", id); ok {
			r.users[id] = v2
			r.r.Skipped++
			continue
		}
		if l := len([]rune(name)); l < 2 || l > 32 {
			r.r.note("Compte « %s » non repris : la v2 exige un nom de 2 à 32 caractères.", name)
			continue
		}
		if !auth.IsLegacyHash(hash) {
			r.r.note("Compte « %s » non repris : empreinte de mot de passe inconnue.", name)
			continue
		}
		if u, err := r.st.UserByName(ctx, name); err == nil {
			// même nom des deux côtés : c'est la même personne ; le compte v2 garde son mot de passe et son rôle
			r.users[id] = u.ID
			r.r.note("Compte « %s » : déjà présent dans la v2, conservé tel quel (droits et clés de la v1 rattachés).", name)
			if err := r.remember(ctx, "user", id, u.ID); err != nil {
				return err
			}
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if role != "admin" {
			role = "user"
		}
		u := &store.User{ID: store.NewID(), Username: name, PasswordHash: hash, Role: role, Disabled: disabled == 1}
		if r.o.Apply {
			if err := r.st.CreateUser(ctx, u); err != nil {
				return fmt.Errorf("compte %s : %w", name, err)
			}
			r.st.DB.ExecContext(ctx, `UPDATE users SET created_at = ? WHERE id = ?`, orNow(ms(created)), u.ID)
		}
		r.users[id] = u.ID
		r.r.Users++
		if totp == 1 {
			if err := r.importTOTP(ctx, u.ID, name, totpSecret, codes); err != nil {
				return err
			}
		}
		if err := r.remember(ctx, "user", id, u.ID); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ---- serveurs (et leurs fichiers) ----

var standalone = map[string]string{"vanilla": "vanilla", "paper": "paper", "purpur": "purpur", "fabric": "fabric"}

func (r *run) importServers(ctx context.Context) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT id, name, modpack_id, modpack_name, modpack_source, coalesce(modpack_version,''),
		coalesce(modpack_version_id,''), port, ram_mb, max_players, coalesce(seed,''), coalesce(motd,''), difficulty, view_distance,
		spawn_protection, whitelist_enabled, online_mode, coalesce(mc_version,''), coalesce(loader_type,''), coalesce(loader_version,''),
		auto_update, sleep_mode, coalesce(sleep_after_minutes,10), coalesce(hostname,''), bluemap_enabled, coalesce(bluemap_port,0),
		geyser_enabled, coalesce(geyser_port,0), geyser_floodgate, pregen_enabled, offsite_enabled,
		coalesce(active_profile_name,''), created_at, pregen_radius, pregen_pause_players, pregen_worlds, pregen_world_index,
		coalesce(pregen_status,''), pregen_progress
		FROM servers ORDER BY created_at`)
	if err != nil {
		return err
	}
	type v1srv struct {
		id, name, packID, packName, source, packVer, packVerID string
		port, ram, maxPlayers                                  int
		seed, motd, difficulty                                 string
		view, spawnProt, whitelist, online                     int
		mc, loader, loaderVer                                  string
		autoUpdate                                             int
		sleep, hostname                                        string
		sleepMin, bluemap, mapPort, geyser, geyserPort         int
		floodgate, pregen, offsite                             int
		profile                                                string
		created                                                sql.NullString
		pgRadius, pgPause, pgIndex                             int
		pgWorlds, pgStatus                                     string
		pgProgress                                             float64
	}
	var list []v1srv
	for rows.Next() {
		var s v1srv
		if err := rows.Scan(&s.id, &s.name, &s.packID, &s.packName, &s.source, &s.packVer, &s.packVerID, &s.port, &s.ram, &s.maxPlayers,
			&s.seed, &s.motd, &s.difficulty, &s.view, &s.spawnProt, &s.whitelist, &s.online, &s.mc, &s.loader, &s.loaderVer,
			&s.autoUpdate, &s.sleep, &s.sleepMin, &s.hostname, &s.bluemap, &s.mapPort,
			&s.geyser, &s.geyserPort, &s.floodgate, &s.pregen, &s.offsite, &s.profile, &s.created,
			&s.pgRadius, &s.pgPause, &s.pgWorlds, &s.pgIndex, &s.pgStatus, &s.pgProgress); err != nil {
			rows.Close()
			return err
		}
		list = append(list, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	used := map[int]bool{}
	if all, err := r.st.ListServers(ctx); err == nil {
		for _, s := range all {
			used[s.Port] = true
			for _, p := range s.Extras.Ports() {
				used[p] = true
			}
		}
	}
	for _, s := range list {
		r.snames[s.id] = s.name
		if v2, ok := r.mapped(ctx, "server", s.id); ok {
			r.servers[s.id] = v2
			r.r.Skipped++
			continue
		}
		sv := &store.Server{ID: store.NewID(), Name: s.name, RAMMB: min(max(s.ram, 512), 262144)}
		src := filepath.Join(r.o.From, "servers", s.id, "server")
		if s.source != "vanilla" && s.source != "" {
			d := detectLoader(src, s.mc, s.loader)
			s.mc, s.loader, s.loaderVer = d.MC, d.Loader, cmp.Or(s.loaderVer, d.Version)
		}
		sv.Kind, sv.MCVersion, sv.Pack = installOf(s.source, s.loader, s.mc, s.packID, s.packVerID, s.packName, s.packVer, s.loaderVer)
		if sv.Kind == "modpack" {
			// sans version, la v2 y verrait un modpack jamais installé et refuserait de le démarrer
			sv.Pack.VersionID = cmp.Or(sv.Pack.VersionID, "v1")
			if s.mc == "" {
				r.r.note("Serveur « %s » : version de Minecraft inconnue ; vérifiez-la avant de le démarrer.", s.name)
			}
			if s.source != "curseforge" && s.source != "modrinth" {
				sv.Pack.Source = sourceID(s.source)
			}
		}
		if s.port > 0 && !used[s.port] {
			sv.Port = s.port
			used[s.port] = true
		} else if s.port > 0 {
			r.r.note("Serveur « %s » : le port %d est déjà pris dans la v2 ; un autre port lui sera attribué.", s.name, s.port)
		}
		sv.Settings = map[string]string{
			"max-players":      strconv.Itoa(s.maxPlayers),
			"difficulty":       s.difficulty,
			"view-distance":    strconv.Itoa(s.view),
			"spawn-protection": strconv.Itoa(s.spawnProt),
			"white-list":       strconv.FormatBool(s.whitelist == 1),
			"online-mode":      strconv.FormatBool(s.online == 1),
		}
		if s.motd != "" {
			sv.Settings["motd"] = s.motd
		}
		if s.seed != "" {
			sv.Settings["level-seed"] = s.seed
		}
		port := func(what string, want int) int {
			for p := max(want, 1024); p <= 65535; p++ {
				if !used[p] {
					if used[p] = true; p != want {
						r.r.note("Serveur « %s » : le port de %s devient %d (celui de la v1 est pris).", s.name, what, p)
					}
					return p
				}
			}
			return 0
		}
		x := &sv.Extras
		x.AutoUpdate = s.autoUpdate == 1 && sv.Kind == "modpack"
		if s.sleep == "pause" || s.sleep == "stop" {
			x.SleepMode, x.SleepMinutes = s.sleep, min(max(s.sleepMin, 1), 1440)
		}
		if host, _, _ := strings.Cut(strings.ToLower(s.hostname), "."); router.ValidHost(host) {
			x.Subdomain = host
		}
		if s.bluemap == 1 {
			x.MapPort = port("la carte", cmp.Or(s.mapPort, 8100))
		}
		if s.geyser == 1 {
			x.BedrockPort, x.Floodgate = port("Bedrock", cmp.Or(s.geyserPort, 19132)), s.floodgate == 1
			r.r.note("Serveur « %s » : les joueurs Bedrock ont aussi besoin du port %d en TCP ; indiquez l'adresse de la machine dans Réglages → Réseau.", s.name, x.BedrockPort)
		}
		dst := filepath.Join(r.o.DataDir, "servers", sv.ID, "server")
		files, bytes, links, err := r.copyTree(ctx, src, dst)
		if err != nil {
			if r.o.Apply {
				os.RemoveAll(filepath.Join(r.o.DataDir, "servers", sv.ID))
			}
			return fmt.Errorf("fichiers de « %s » : %w", s.name, err)
		}
		if files == 0 {
			r.r.note("Serveur « %s » : aucun fichier trouvé dans %s ; il sera installé au premier démarrage.", s.name, src)
		}
		if links > 0 {
			r.r.note("Serveur « %s » : %d lien(s) symbolique(s) ignoré(s).", s.name, links)
		}
		if r.o.Apply {
			if err := r.st.CreateServer(ctx, sv); err != nil {
				os.RemoveAll(filepath.Join(r.o.DataDir, "servers", sv.ID))
				return fmt.Errorf("serveur %s : %w", s.name, err)
			}
			if err := r.st.UpdateServer(ctx, sv); err != nil { // réglages de jeu
				return fmt.Errorf("réglages de %s : %w", s.name, err)
			}
			r.st.DB.ExecContext(ctx, `UPDATE servers SET created_at = ? WHERE id = ?`, orNow(ms(s.created)), sv.ID)
			if x.BedrockPort != 0 {
				if err := install.ConfigureBedrock(dst, sv); err != nil {
					r.r.note("Serveur « %s » : réglages de Geyser non mis à jour : %v.", s.name, err)
				}
			}
			if err := r.importMetrics(ctx, s.id, sv.ID); err != nil {
				return err
			}
			if s.profile != "" {
				if err := r.st.SetProfileName(ctx, sv.ID, s.profile); err != nil {
					return err
				}
			}
			if s.pregen == 1 || s.pgProgress > 0 {
				if err := r.st.SavePregen(ctx, pregenOf(sv.ID, s.pregen, s.pgRadius, s.pgPause, s.pgWorlds, s.pgIndex, s.pgStatus, s.pgProgress)); err != nil {
					return err
				}
			}
		}
		if s.pregen == 1 {
			r.r.Pregen++
		}
		r.servers[s.id] = sv.ID
		r.r.Servers++
		r.r.Files += files
		r.r.Bytes += bytes
		if err := r.remember(ctx, "server", s.id, sv.ID); err != nil {
			return err
		}
	}
	return nil
}

// copyTree copie src dans dst. À blanc : compte seulement.
// Les liens symboliques ne sont jamais suivis.
func (r *run) copyTree(ctx context.Context, src, dst string) (files int, bytes int64, links int, err error) {
	if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
		return 0, 0, 0, nil
	}
	if r.o.Apply {
		if entries, err := os.ReadDir(dst); err == nil && len(entries) > 0 {
			return 0, 0, 0, fmt.Errorf("%s existe déjà et n'est pas vide", dst)
		}
	}
	var last time.Time
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.Type()&fs.ModeSymlink != 0 {
			links++
			return nil
		}
		if d.IsDir() {
			if r.o.Apply {
				return os.MkdirAll(target, 0o755)
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		bytes += info.Size()
		if time.Since(last) > 2*time.Second {
			last = time.Now()
			fmt.Fprintf(r.o.Out, "  %d fichiers, %s\n", files, human(bytes))
		}
		if !r.o.Apply {
			return nil
		}
		// toujours une vraie copie : un lien physique partagerait les fichiers de région, que Minecraft
		// réécrit sur place ; jouer sur la v2 modifierait alors le monde de la v1.
		return copyFile(p, target, info)
	})
	return files, bytes, links, err
}

func copyFile(src, dst string, info fs.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, info.ModTime(), info.ModTime())
}

func human(n int64) string {
	switch {
	case n >= 1<<30:
		return strings.Replace(strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64), ".", ",", 1) + " Gio"
	case n >= 1<<20:
		return strings.Replace(strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64), ".", ",", 1) + " Mio"
	default:
		return strconv.FormatInt(n>>10, 10) + " Kio"
	}
}

// ---- droits par serveur ----

// v1 : view, console, power, files, players, backups, manage.
var permMap = map[string]auth.Perm{
	"view":    auth.PermView,
	"console": auth.PermConsole,
	"power":   auth.PermControl,
	"files":   auth.PermFilesRead | auth.PermFilesWrite,
	"players": auth.PermPlayers,
	"backups": auth.PermBackup | auth.PermRestore,
	"manage":  auth.PermSettings | auth.PermContent,
}

func (r *run) importGrants(ctx context.Context) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT user_id, server_id, perms FROM server_permissions`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var uid, sid, perms string
		if err := rows.Scan(&uid, &sid, &perms); err != nil {
			return err
		}
		u, s := r.users[uid], r.servers[sid]
		if u == "" || s == "" || r.admins[uid] {
			continue
		}
		var p auth.Perm
		found := false
		for _, name := range strings.Split(perms, ",") {
			if v, ok := permMap[strings.TrimSpace(name)]; ok {
				p |= v
				found = true
			}
		}
		if !found {
			continue
		}
		if _, ok, err := r.st.ServerPerms(ctx, u, s); err != nil {
			return err
		} else if ok {
			continue // déjà défini dans la v2 : on ne l'écrase pas
		}
		if r.o.Apply {
			if err := r.st.SetGrant(ctx, u, s, int64(p)); err != nil {
				return err
			}
		}
		r.r.Grants++
	}
	return rows.Err()
}

// ---- clés d'API (même empreinte : SHA-256 hexadécimal de la clé complète) ----

func (r *run) importKeys(ctx context.Context) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT id, user_id, name, prefix, hash, read_only, coalesce(scopes_json,''), coalesce(server_ids_json,''),
		revoked, expires_at, last_used_at, created_at FROM api_keys`)
	if err != nil {
		return err
	}
	defer rows.Close()
	now := store.Now()
	for rows.Next() {
		var id, uid, name, prefix, hash, scopes, srvs string
		var ro, revoked int
		var exp, used, created sql.NullString
		if err := rows.Scan(&id, &uid, &name, &prefix, &hash, &ro, &scopes, &srvs, &revoked, &exp, &used, &created); err != nil {
			return err
		}
		if _, ok := r.mapped(ctx, "key", id); ok {
			r.r.Skipped++
			continue
		}
		u := r.users[uid]
		switch {
		case revoked == 1 || u == "":
			continue
		case exp.Valid && ms(exp) > 0 && ms(exp) <= now:
			continue
		case !emptyJSONList(scopes):
			r.r.note("Clé d'API « %s » (%s) non reprise : elle était limitée à certains usages, ce que la v2 ne sait pas restreindre (elle sait limiter aux serveurs). Créez-en une nouvelle.", name, r.names[uid])
			continue
		}
		limit := []string{}
		if !emptyJSONList(srvs) {
			var ids []string
			json.Unmarshal([]byte(srvs), &ids)
			for _, sid := range ids {
				if v := r.servers[sid]; v != "" {
					limit = append(limit, v)
				}
			}
			if len(limit) == 0 { // aucun de ses serveurs n'existe plus : la clé ne donnerait accès à rien
				r.r.note("Clé d'API « %s » (%s) non reprise : ses serveurs n'ont pas été repris.", name, r.names[uid])
				continue
			}
		}
		limitJSON, _ := json.Marshal(limit)
		var dup int
		r.st.DB.QueryRowContext(ctx, `SELECT count(*) FROM api_keys WHERE key_hash = ?`, hash).Scan(&dup)
		if dup > 0 {
			continue
		}
		if l := len([]rune(prefix)); l > 12 {
			prefix = string([]rune(prefix)[:12])
		}
		v2 := store.NewID()
		if r.o.Apply {
			if _, err := r.st.DB.ExecContext(ctx, `INSERT INTO api_keys (id, user_id, name, prefix, key_hash, read_only, created_at, last_used_at, expires_at, servers)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, v2, u, name, prefix, hash, ro, orNow(ms(created)), nullMS(used), nullMS(exp), string(limitJSON)); err != nil {
				return fmt.Errorf("clé %s : %w", name, err)
			}
		}
		r.r.Keys++
		if err := r.remember(ctx, "key", id, v2); err != nil {
			return err
		}
	}
	return rows.Err()
}

func emptyJSONList(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || s == "null" {
		return true
	}
	var v []any
	return json.Unmarshal([]byte(s), &v) == nil && len(v) == 0
}

func nullMS(s sql.NullString) any {
	if v := ms(s); v > 0 {
		return v
	}
	return nil
}

// ---- joueurs ----

func (r *run) importPlayers(ctx context.Context) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT server_id, username, coalesce(uuid,''), first_seen, last_seen, playtime_seconds, session_count FROM players`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sid, name, uuid string
		var first, last sql.NullString
		var play, sessions int64
		if err := rows.Scan(&sid, &name, &uuid, &first, &last, &play, &sessions); err != nil {
			return err
		}
		s := r.servers[sid]
		if s == "" {
			continue
		}
		if r.o.Apply {
			res, err := r.st.DB.ExecContext(ctx, `INSERT OR IGNORE INTO players (server_id, name, uuid, first_seen, last_seen, playtime_ms, sessions)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, s, name, uuid, orNow(ms(first)), orNow(ms(last)), play*1000, sessions)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
		}
		r.r.Players++
	}
	return rows.Err()
}

// v1Admin : actions des administrateurs notées dans l'historique d'un joueur v1.
var v1Admin = map[string]string{"kick": "kick", "warn": "msg", "ban": "ban", "unban": "pardon", "op": "op", "deop": "deop",
	"whitelist": "whitelist", "whitelist_add": "whitelist", "whitelist_remove": "unwhitelist"}

// importPlayerEvents reprend l'historique de chaque joueur. La durée d'une session se déduit de l'arrivée qui précède.
func (r *run) importPlayerEvents(ctx context.Context) error {
	if !r.o.Apply {
		return nil
	}
	var from int64
	if v, ok := r.mapped(ctx, "player_events", "last"); ok {
		from, _ = strconv.ParseInt(v, 10, 64)
	}
	rows, err := r.v1.QueryContext(ctx, `SELECT id, server_id, player_name, type, coalesce(detail,''), timestamp FROM player_events WHERE id > ? ORDER BY id`, from)
	if err != nil {
		return err
	}
	defer rows.Close()
	tx, err := r.st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	last, joined := from, map[string]int64{}
	for rows.Next() {
		var id int64
		var sid, name, typ, detail string
		var ts sql.NullString
		if err := rows.Scan(&id, &sid, &name, &typ, &detail, &ts); err != nil {
			return err
		}
		last = id
		s, at := r.servers[sid], ms(ts)
		if s == "" || at == 0 {
			continue
		}
		data, key := map[string]any{}, s+"/"+strings.ToLower(name)
		switch typ {
		case "join":
			joined[key] = at
		case "leave":
			if j := joined[key]; j > 0 {
				data["since"], data["durationMs"] = j, max(0, at-j)
			}
			delete(joined, key)
		case "death":
			detail = strings.TrimPrefix(detail, name+" ")
		case "chat", "command", "advancement":
		default:
			a := v1Admin[typ]
			if a == "" {
				continue
			}
			typ, data["action"] = "admin", a
		}
		js, _ := json.Marshal(data)
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_events (server_id, name, at, type, detail, data) VALUES (?, ?, ?, ?, ?, ?)`,
			s, name, at, typ, detail, string(js)); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// arrivées sans départ connu : la session n'est plus en cours
	for key, at := range joined {
		s, name, _ := strings.Cut(key, "/")
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_events (server_id, name, at, type, data) SELECT ?, coalesce((SELECT name FROM players WHERE server_id = ? AND name = ?), ?), ?, 'leave', '{"lost":true}'`,
			s, s, name, name, at+1); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO v1_imports (kind, v1_id, v2_id, at) VALUES ('player_events', 'last', ?, ?)
		ON CONFLICT (kind, v1_id) DO UPDATE SET v2_id = excluded.v2_id, at = excluded.at`, strconv.FormatInt(last, 10), store.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// ---- journal d'activité ----

func (r *run) importAudit(ctx context.Context) error {
	var from int64
	if v, ok := r.mapped(ctx, "audit", "last"); ok {
		from, _ = strconv.ParseInt(v, 10, 64)
	}
	rows, err := r.v1.QueryContext(ctx, `SELECT id, coalesce(user_id,''), coalesce(username,''), coalesce(ip,''), action, coalesce(server_id,''),
		coalesce(details,''), created_at FROM activity_log WHERE id > ? ORDER BY id`, from)
	if err != nil {
		return err
	}
	defer rows.Close()
	var tx *sql.Tx
	if r.o.Apply {
		if tx, err = r.st.DB.BeginTx(ctx, nil); err != nil {
			return err
		}
		defer tx.Rollback()
	}
	last := from
	for rows.Next() {
		var id int64
		var uid, uname, ip, action, sid, details string
		var at sql.NullString
		if err := rows.Scan(&id, &uid, &uname, &ip, &action, &sid, &details, &at); err != nil {
			return err
		}
		last = id
		actor := uname
		if actor == "" {
			actor = "v1"
		}
		target := sid
		if n := r.snames[sid]; n != "" {
			target = store.Slugify(n)
		}
		var detail any
		if details != "" {
			detail = details
		}
		var user any
		if v := r.users[uid]; v != "" {
			user = v
		}
		if tx != nil {
			var dj any
			if detail != nil {
				b, _ := json.Marshal(detail)
				dj = string(b)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO audit_log (at, user_id, actor, action, target, ip, detail) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				orNow(ms(at)), user, actor, "v1."+action, target, ip, dj); err != nil {
				return err
			}
		}
		r.r.Audit++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if tx != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO v1_imports (kind, v1_id, v2_id, at) VALUES ('audit', 'last', ?, ?)
			ON CONFLICT (kind, v1_id) DO UPDATE SET v2_id = excluded.v2_id, at = excluded.at`, strconv.FormatInt(last, 10), store.Now()); err != nil {
			return err
		}
		return tx.Commit()
	}
	return nil
}

// ---- automatisations : reprises fidèlement (étapes, cron, événement, condition sur les joueurs) ----

type step struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Message string `json:"message"`
	Seconds int    `json:"seconds"`
	Action  string `json:"action"`
}

func (r *run) importAutomations(ctx context.Context) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT id, server_id, name, enabled, trigger_type, coalesce(cron_expr,''), coalesce(interval_mins,0),
		coalesce(event_name,''), only_if_players, steps_json FROM schedules ORDER BY created_at`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, sid, name, trig, cron, event, cond, stepsJSON string
		var enabled, interval int
		if err := rows.Scan(&id, &sid, &name, &enabled, &trig, &cron, &interval, &event, &cond, &stepsJSON); err != nil {
			return err
		}
		s := r.servers[sid]
		if s == "" {
			continue
		}
		if _, ok := r.mapped(ctx, "automation", id); ok {
			r.r.Skipped++
			continue
		}
		skip := func(why string) { r.r.note("Automatisation « %s » (%s) non reprise : %s.", name, r.snames[sid], why) }
		a := store.Automation{ServerID: s, Name: name, Enabled: enabled == 1, Players: cond}
		switch trig {
		case "interval":
			a.Trigger, a.EveryMinutes = "interval", interval
			if interval > 0 && interval < 15 && 60%interval == 0 { // la v2 demande 15 min : même rythme en cron
				a.Trigger, a.EveryMinutes, a.Cron = "cron", 0, fmt.Sprintf("*/%d * * * *", interval)
			}
		case "cron":
			if !cronToAuto(cron, &a) { // heure fixe ou intervalle quand c'est équivalent, plus lisible
				a.Trigger, a.Cron = "cron", cron
			}
		case "event":
			k, ok := v1Event(event)
			if !ok {
				skip("événement « " + event + " » inconnu de la v2")
				continue
			}
			a.Trigger, a.Event = "event", k
		default:
			skip("déclencheur « " + trig + " » inconnu")
			continue
		}
		var steps []step
		if json.Unmarshal([]byte(stepsJSON), &steps) != nil || len(steps) == 0 {
			skip("étapes illisibles")
			continue
		}
		stepsToAuto(steps, &a)
		if err := automation.Validate(&a); err != nil {
			skip(err.Error())
			continue
		}
		if r.o.Apply {
			if err := r.st.CreateAutomation(ctx, &a); err != nil {
				if errors.Is(err, store.ErrConflict) {
					skip("limite d'automatisations atteinte pour ce serveur")
					continue
				}
				return err
			}
		}
		r.r.Automations++
		if err := r.remember(ctx, "automation", id, a.ID); err != nil {
			return err
		}
	}
	return rows.Err()
}

// stepsToAuto : une seule étape d'action devient une action simple ; sinon la suite est reprise telle quelle.
func stepsToAuto(steps []step, a *store.Automation) {
	if len(steps) == 1 {
		switch st := steps[0]; st.Type {
		case "power":
			a.Action = st.Action
			return
		case "backup":
			a.Action = "backup"
			return
		case "command":
			a.Action, a.Command = "command", st.Command
			return
		}
	}
	a.Action = "steps"
	for _, st := range steps {
		a.Steps = append(a.Steps, store.Step{Type: st.Type, Message: st.Message, Seconds: st.Seconds, Command: st.Command, Action: st.Action})
	}
}

// v1Event : nom d'événement v1 (server:started, player:join, server:empty…) → v2.
func v1Event(e string) (string, bool) {
	k := strings.NewReplacer(":", ".", "_", ".").Replace(strings.ToLower(strings.TrimSpace(e)))
	switch k {
	case "server.start":
		k = "server.started"
	case "server.stop":
		k = "server.stopped"
	case "server.crash":
		k = "server.crashed"
	}
	for _, t := range automation.TriggerEvents {
		if string(t) == k {
			return k, true
		}
	}
	return "", false
}

// cronToAuto reconnaît « m h * * jours » (heure fixe), « */n * * * * » et « m */n * * * » (intervalle).
func cronToAuto(expr string, a *store.Automation) bool {
	f := strings.Fields(expr)
	if len(f) != 5 || f[2] != "*" || f[3] != "*" {
		return false
	}
	if strings.HasPrefix(f[0], "*/") && f[1] == "*" && f[4] == "*" {
		n, err := strconv.Atoi(f[0][2:])
		if err != nil || n < 15 { // intervalle trop court pour la v2 : reste en cron
			return false
		}
		a.Trigger, a.EveryMinutes = "interval", n
		return true
	}
	m, err := strconv.Atoi(f[0])
	if err != nil || m < 0 || m > 59 {
		return false
	}
	if strings.HasPrefix(f[1], "*/") && f[4] == "*" {
		n, err := strconv.Atoi(f[1][2:])
		a.Trigger, a.EveryMinutes = "interval", n*60
		return err == nil && m == 0
	}
	h, err := strconv.Atoi(f[1])
	if err != nil || h < 0 || h > 23 {
		return false
	}
	days, ok := cronDays(f[4])
	if !ok {
		return false
	}
	a.Trigger, a.At, a.Days = "daily", fmt.Sprintf("%02d:%02d", h, m), days
	return true
}

// cronDays : « * », listes et plages de 0 à 7 (0 et 7 = dimanche) → masque lundi = bit 0.
func cronDays(s string) (int, bool) {
	if s == "*" {
		return 127, true
	}
	mask := 0
	for _, part := range strings.Split(s, ",") {
		lo, hi := part, part
		if i := strings.IndexByte(part, '-'); i > 0 {
			lo, hi = part[:i], part[i+1:]
		}
		a, err1 := strconv.Atoi(lo)
		b, err2 := strconv.Atoi(hi)
		if err1 != nil || err2 != nil || a < 0 || b > 7 || a > b {
			return 0, false
		}
		for d := a; d <= b; d++ {
			mask |= 1 << ((d + 6) % 7)
		}
	}
	return mask, mask != 0
}

// ---- réglages de l'instance ----

func (r *run) importSettings(ctx context.Context) error {
	// webhook de notification (Discord, ou Slack/JSON)
	var hook sql.NullString
	r.v1.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = 'notify_webhook_url'`).Scan(&hook)
	if hook.Valid && hook.String != "" {
		if _, ok := r.mapped(ctx, "webhook", "notify_webhook_url"); ok {
			r.r.Skipped++
		} else if r.o.Hooks == nil {
			r.r.note("Webhook de notification non repris (service de notifications indisponible).")
		} else if host, err := r.o.Hooks.CheckURL(hook.String); err != nil {
			r.r.note("Webhook de notification non repris : %v.", err)
		} else {
			kind := "json"
			if u, err := url.Parse(hook.String); err == nil && (strings.HasSuffix(u.Hostname(), "discord.com") || strings.HasSuffix(u.Hostname(), "discordapp.com")) {
				kind = "discord"
			} else {
				r.r.note("Webhook %s repris au format JSON générique : la v2 ne met en forme que pour Discord.", host)
			}
			h := &store.Webhook{ID: store.NewID(), Name: "Repris de la v1", Kind: kind, Host: host, Enabled: true,
				Events: []string{string(events.ServerCrashed), string(events.BackupFailed), string(events.AutomationFailed)}, Servers: []string{}}
			if r.o.Apply {
				n, ct := r.o.Hooks.Seal(h.ID, hook.String)
				if err := r.st.InsertWebhook(ctx, h, n, ct); err != nil {
					return err
				}
			}
			r.r.Webhooks++
			if err := r.remember(ctx, "webhook", "notify_webhook_url", h.ID); err != nil {
				return err
			}
		}
	}
	// clé CurseForge (source intégrée de la v1)
	var enc sql.NullString
	r.v1.QueryRowContext(ctx, `SELECT api_key_encrypted FROM api_sources WHERE format = 'curseforge' AND api_key_encrypted IS NOT NULL
		AND api_key_encrypted != '' ORDER BY is_builtin DESC LIMIT 1`).Scan(&enc)
	if enc.Valid && enc.String != "" {
		const owner, name = "instance", "curseforge_api_key"
		if _, _, err := r.st.Secret(ctx, owner, name); err == nil {
			// la v2 a déjà sa clé : on la garde
		} else if key, err := r.decrypt(enc); err != nil {
			r.r.note("Clé CurseForge non reprise : %v.", err)
		} else {
			if r.o.Apply {
				n, ct := secret.NewBox(r.o.Key).Seal(owner, name, []byte(strings.TrimSpace(key)))
				if err := r.st.PutSecret(ctx, owner, name, n, ct); err != nil {
					return err
				}
			}
			r.r.CurseForgeKey = true
		}
	}
	return nil
}

// leftovers : ce qui reste dans la v1, signalé une fois.
func (r *run) leftovers(ctx context.Context) error {
	if err := r.importSources(ctx); err != nil {
		return err
	}
	var on, domain string
	r.v1.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM app_settings WHERE key = 'router_enabled'), ''),
		coalesce((SELECT value FROM app_settings WHERE key = 'router_domain'), '')`).Scan(&on, &domain)
	domain = strings.ToLower(strings.TrimSpace(domain))
	if on != "1" || !router.ValidDomain(domain) {
		return nil
	}
	if cur, err := r.st.Router(ctx); err != nil || cur.Domain != "" {
		return err
	}
	r.r.note("Routeur de sous-domaines : %s, port 25565 (à changer dans Réglages si ROUTER_PORT était différent dans la v1).", domain)
	if !r.o.Apply {
		return nil
	}
	err := r.st.SetRouter(ctx, store.RouterConfig{Enabled: true, Domain: domain, Port: 25565})
	if errors.Is(err, store.ErrPortTaken) {
		r.r.note("Routeur de sous-domaines laissé désactivé : un serveur utilise le port 25565.")
		err = r.st.SetRouter(ctx, store.RouterConfig{Domain: domain, Port: 25565})
	}
	return err
}

// sourceID : identifiant v2 d'un catalogue de la v1, le même à chaque passage.
func sourceID(v1 string) string {
	h := sha256.Sum256([]byte("v1:" + v1))
	return "src_" + hex.EncodeToString(h[:6])
}

// importSources reprend les catalogues de modpacks personnalisés et leur clé.
func (r *run) importSources(ctx context.Context) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT id, name, base_url, format, api_key_encrypted, coalesce(field_mapping_json,''), enabled
		FROM api_sources WHERE is_builtin = 0`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, base, format, mapping string
		var enc sql.NullString
		var enabled int
		if err := rows.Scan(&id, &name, &base, &format, &enc, &mapping, &enabled); err != nil {
			return err
		}
		if _, ok := r.mapped(ctx, "source", id); ok {
			r.r.Skipped++
			continue
		}
		if format != "custom" {
			r.r.note("Catalogue « %s » non repris : format %s à une autre adresse que l'officielle.", name, format)
			continue
		}
		m := map[string]string{}
		if mapping != "" && json.Unmarshal([]byte(mapping), &m) != nil {
			r.r.note("Catalogue « %s » non repris : correspondance des champs illisible.", name)
			continue
		}
		c := content.CustomConfig{BaseURL: base, Search: m["_searchEndpoint"], Param: m["_queryParam"], Items: m["_itemsPath"], ID: m["id"], Title: m["name"],
			Summary: m["description"], Count: m["downloads"], MC: m["mcVersion"], Version: m["version"], Download: m["downloadUrl"]}
		c.Defaults()
		r.r.Sources++
		if !r.o.Apply {
			continue
		}
		cfg, _ := json.Marshal(c)
		if err := r.st.PutSource(ctx, store.Source{ID: sourceID(id), Name: name, Config: string(cfg), Enabled: enabled == 1, CreatedAt: time.Now().UnixMilli()}); err != nil {
			return err
		}
		if enc.String != "" {
			if key, err := r.decrypt(enc); err != nil {
				r.r.note("Catalogue « %s » : clé non reprise : %v.", name, err)
			} else {
				owner := install.SourceOwner(sourceID(id))
				n, ct := secret.NewBox(r.o.Key).Seal(owner, "key", []byte(strings.TrimSpace(key)))
				if err := r.st.PutSecret(ctx, owner, "key", n, ct); err != nil {
					return err
				}
			}
		}
		if err := r.remember(ctx, "source", id, sourceID(id)); err != nil {
			return err
		}
	}
	return rows.Err()
}

// importMetrics reprend les mesures horaires des 30 derniers jours. La v1 compte le processeur en % d'un cœur
// et la mémoire en Mo ; la v2 en fraction de la machine et en octets.
func (r *run) importMetrics(ctx context.Context, v1ID, v2ID string) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT ts, cpu, mem_mb, players, tps, cpu_max, mem_max, players_max FROM metrics_hourly
		WHERE server_id = ? AND ts > ? ORDER BY ts`, v1ID, time.Now().Add(-30*24*time.Hour).Unix())
	if err != nil {
		return nil // v1 trop ancienne : pas d'historique
	}
	defer rows.Close()
	return r.st.Tx(ctx, func(tx *sql.Tx) error {
		for rows.Next() {
			var ts int64
			var cpu, mem, players, tps, cpuMax, memMax, playersMax sql.NullFloat64
			if err := rows.Scan(&ts, &cpu, &mem, &players, &tps, &cpuMax, &memMax, &playersMax); err != nil {
				return err
			}
			for _, c := range []*sql.NullFloat64{&cpu, &cpuMax} {
				c.Float64 = min(c.Float64/100/float64(runtime.NumCPU()), 1)
			}
			bytes := func(m sql.NullFloat64) any {
				if !m.Valid {
					return nil
				}
				return int64(m.Float64) << 20
			}
			top := any(nil)
			if playersMax.Valid {
				top = int64(playersMax.Float64)
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO metrics_hour (server_id, at, cpu, cpu_max, mem, mem_max, tps, players, players_max)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, v2ID, ts*1000, cpu, cpuMax, bytes(mem), bytes(memMax), tps, players, top); err != nil {
				return err
			}
			r.r.Metrics++
		}
		return rows.Err()
	})
}
