package importv1

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/craftarr/craftarr/v2/internal/store"
)

// published : installation du Craftarr publié (v2.14.0), avec des écritures restées dans le journal WAL.
func published(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	schema, err := os.ReadFile("testdata/v1_published.sql")
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "craftarr.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(work)+"?_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	hash, _ := bcrypt.GenerateFromPassword([]byte("mot de passe"), 4)
	for _, q := range []string{string(schema),
		`INSERT INTO api_sources (id, name, base_url, api_key_encrypted, format, is_builtin) VALUES ('curseforge', 'CurseForge', 'x', '` + v1Encrypt(t, "cle") + `', 'curseforge', 1)`,
		`INSERT INTO users (id, username, password_hash) VALUES ('u', 'admin', '` + string(hash) + `')`,
		`INSERT INTO servers (id, name, modpack_id, modpack_name, modpack_source, modpack_version_id, rcon_password, mc_version, loader_type, sleep_mode, port)
			VALUES ('pack', 'Pack', '1', 'Pack', 'curseforge', '9', 'x', '21.1.5', 'neoforge', NULL, 25565),
			('vieux', 'Vieux', '2', 'Vieux', 'modrinth', NULL, 'x', '1.20.1', 'fabric', 'stop', 25566),
			('simple', 'Simple', 'paper', 'paper', 'vanilla', NULL, 'x', '1.21', 'paper', 'off', 25567)`,
		`INSERT INTO players (server_id, username) VALUES ('simple', 'Steve')`,
		`INSERT INTO player_sessions (server_id, username, joined_at, left_at) VALUES ('simple', 'Steve', '2026-01-01T10:00:00.000Z', '2026-01-01T11:00:00.000Z'),
			('simple', 'Steve', '2026-01-02 10:00:00', '2026-01-02 10:30:00'), ('simple', 'Steve', '2026-01-03 10:00:00', NULL)`,
		`INSERT INTO schedules (id, server_id, name, trigger_type, cron, steps_json) VALUES ('a', 'simple', 'Nuit', 'cron', '0 4 * * *', '[{"type":"backup"}]')`,
		`INSERT INTO schedules (id, server_id, name, trigger_type, event, steps_json) VALUES ('b', 'simple', 'Vide', 'event', 'server:empty', '[{"type":"power","action":"stop"}]')`,
		`INSERT INTO activity_log (username, action, at) VALUES ('admin', 'server.start', '2026-01-01 10:00:00')`,
		`INSERT INTO api_keys (id, user_id, name, prefix, hash) VALUES ('k', 'u', 'script', 'cra_x', '` + sha("cra_x") + `')`,
		`INSERT INTO server_profiles (id, server_id, name) VALUES ('p', 'simple', 'Rangé')`,
		`INSERT INTO backups (id, server_id, filename, path, size_bytes) VALUES ('s', 'simple', 'a.zip', '/data/backups/a.zip', NULL)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.60s : %v", q, err)
		}
	}
	for _, ext := range []string{"", "-wal"} { // comme après un arrêt brutal
		b, err := os.ReadFile(work + ext)
		if err != nil || len(b) == 0 && ext != "" {
			t.Fatalf("journal WAL absent : %v", err)
		}
		os.WriteFile(filepath.Join(dir, "craftarr.db"+ext), b, 0o600)
	}
	put := func(rel, body string) {
		p := filepath.Join(dir, "servers", filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	put("pack/server/libraries/net/neoforged/neoforge/21.1.99/unix_args.txt", "")
	put("pack/server/libraries/net/neoforged/neoforge/21.1.226/unix_args.txt", "")
	put("pack/server/server-setup-config.yaml.done", "install:\n  loaderVersion: \"21.1.99\"\n")
	put("vieux/server/.craftarr-pack.json", `{"mcVersion":"1.20.1","loader":"fabric","loaderVersion":"0.16.9"}`)
	os.WriteFile(filepath.Join(dir, "secrets.json"), []byte(`{"encryption_key":"`+v1EncKey+`"}`), 0o600)
	return dir
}

func TestImportPublished(t *testing.T) {
	ctx := context.Background()
	v1 := published(t)
	before, _ := os.ReadFile(filepath.Join(v1, "craftarr.db"))
	st, data, key, nt := target(t)
	rep, err := Run(ctx, st, Options{From: v1, DataDir: data, Key: key, Hooks: nt, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Users != 1 || rep.Servers != 3 || rep.Players != 1 || rep.Automations != 2 || rep.Audit != 1 || rep.Keys != 1 || !rep.CurseForgeKey {
		t.Fatalf("rapport = %+v", rep)
	}
	if after, _ := os.ReadFile(filepath.Join(v1, "craftarr.db")); string(after) != string(before) {
		t.Fatal("la base v1 a été modifiée")
	}
	if u, _ := st.UserByName(ctx, "admin"); u == nil || u.Role != "admin" {
		t.Fatal("administrateur perdu")
	}
	all, _ := st.ListServers(ctx)
	by := map[string]*store.Server{}
	for _, s := range all {
		by[s.Name] = s
	}
	if s := by["Pack"]; s.MCVersion != "1.21.1" || s.Pack.LoaderVersion != "21.1.99" || s.Pack.VersionID != "9" {
		t.Errorf("Pack = %s %+v", s.MCVersion, s.Pack)
	}
	if s := by["Vieux"]; s.MCVersion != "1.20.1" || s.Pack.LoaderVersion != "0.16.9" || s.Pack.VersionID == "" || s.Extras.SleepMode != "stop" {
		t.Errorf("Vieux = %s %+v", s.MCVersion, s.Pack)
	}
	pl, _ := st.Players(ctx, by["Simple"].ID)
	if len(pl) != 1 || pl[0].Playtime != 5400_000 {
		t.Errorf("joueurs = %+v", pl)
	}
}

func TestNeoforgeMC(t *testing.T) {
	for v, want := range map[string]string{"21.1.226": "1.21.1", "21.0.10-beta": "1.21", "26.1.2.97": "26.1.2", "26.2.0.88": "26.2", "47.2.0": ""} {
		if got := neoforgeMC(v); got != want {
			t.Errorf("%s → %q, attendu %q", v, got, want)
		}
	}
}
