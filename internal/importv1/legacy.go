package importv1

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Le Craftarr publié (jusqu'à la v2.14) n'a pas toutes les colonnes que lit l'import, et en nomme
// certaines autrement. La base est copiée avec son journal WAL (sinon les dernières écritures seraient
// perdues), et c'est la copie qui est mise en forme : l'original n'est jamais ouvert en écriture.

// openV1 copie la base de la v1 dans un dossier temporaire et l'adapte. close supprime la copie.
func openV1(ctx context.Context, dbPath string) (db *sql.DB, closeDB func(), err error) {
	dir, err := os.MkdirTemp("", "craftarr-v1-")
	if err != nil {
		return nil, nil, err
	}
	clean := func() { os.RemoveAll(dir) }
	tmp := filepath.Join(dir, "craftarr.db")
	for _, ext := range []string{"", "-wal"} {
		if err := copyPlain(dbPath+ext, tmp+ext); err != nil && (ext == "" || !os.IsNotExist(err)) {
			clean()
			return nil, nil, fmt.Errorf("copie de la base v1 : %w", err)
		}
	}
	db, err = sql.Open("sqlite", "file:"+filepath.ToSlash(tmp))
	if err != nil {
		clean()
		return nil, nil, err
	}
	closeDB = func() { db.Close(); clean() }
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('api_sources','servers','users')`).Scan(&n); err != nil || n != 3 {
		closeDB()
		return nil, nil, fmt.Errorf("%w (%s)", ErrNotV1, dbPath)
	}
	if err := adapt(ctx, db); err != nil {
		closeDB()
		return nil, nil, fmt.Errorf("lecture de la base v1 : %w", err)
	}
	return db, closeDB, nil
}

func copyPlain(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if e := out.Close(); err == nil {
		err = e
	}
	return err
}

// renamed : colonnes dont le nom diffère (table, nom publié, nom attendu).
var renamed = [][3]string{
	{"schedules", "cron", "cron_expr"},
	{"schedules", "interval_minutes", "interval_mins"},
	{"schedules", "event", "event_name"},
	{"activity_log", "at", "created_at"},
	{"player_events", "created_at", "timestamp"},
}

// expected : colonnes lues par l'import, avec leur valeur quand la v1 ne les connaît pas.
var expected = map[string][]string{
	"users": {"role TEXT DEFAULT 'admin'", "disabled INTEGER DEFAULT 0", "totp_enabled INTEGER DEFAULT 0", "totp_secret TEXT", "recovery_codes TEXT"},
	"servers": {"motd TEXT", "difficulty TEXT DEFAULT 'normal'", "view_distance INTEGER DEFAULT 10", "spawn_protection INTEGER DEFAULT 16",
		"whitelist_enabled INTEGER DEFAULT 0", "online_mode INTEGER DEFAULT 1", "loader_version TEXT", "auto_update INTEGER DEFAULT 0",
		"sleep_mode TEXT DEFAULT 'off'", "sleep_after_minutes INTEGER DEFAULT 10", "hostname TEXT", "bluemap_enabled INTEGER DEFAULT 0",
		"bluemap_port INTEGER", "geyser_enabled INTEGER DEFAULT 0", "geyser_port INTEGER", "geyser_floodgate INTEGER DEFAULT 1",
		"pregen_enabled INTEGER DEFAULT 0", "pregen_radius INTEGER DEFAULT 3000", "pregen_pause_players INTEGER DEFAULT 1",
		"pregen_worlds TEXT DEFAULT 'minecraft:overworld'", "pregen_world_index INTEGER DEFAULT 0", "pregen_status TEXT",
		"pregen_progress REAL DEFAULT 0", "offsite_enabled INTEGER DEFAULT 0", "active_profile_name TEXT"},
	"server_profiles": {"id TEXT", "server_id TEXT", "name TEXT", "modpack_id TEXT", "modpack_name TEXT", "modpack_source TEXT", "modpack_version TEXT",
		"modpack_version_id TEXT", "mc_version TEXT", "loader_type TEXT", "created_at TEXT", "last_used_at TEXT"},
	"server_permissions": {"user_id TEXT", "server_id TEXT", "perms TEXT"},
	"backups": {"id TEXT", "server_id TEXT", "filename TEXT", "path TEXT", "format TEXT DEFAULT 'zip'", "size_bytes INTEGER DEFAULT 0",
		"trigger TEXT DEFAULT 'manual'", "modpack_version_at_backup TEXT", "created_at TEXT"},
	"api_keys": {"id TEXT", "user_id TEXT", "name TEXT", "prefix TEXT", "hash TEXT", "read_only INTEGER DEFAULT 0", "scopes_json TEXT",
		"server_ids_json TEXT", "revoked INTEGER DEFAULT 0", "expires_at TEXT", "last_used_at TEXT", "created_at TEXT"},
	"players": {"server_id TEXT", "username TEXT", "uuid TEXT", "first_seen TEXT", "last_seen TEXT", "playtime_seconds INTEGER DEFAULT 0",
		"session_count INTEGER DEFAULT 0"},
	"player_sessions": {"server_id TEXT", "username TEXT", "joined_at TEXT", "left_at TEXT"},
	"player_events":   {"id INTEGER PRIMARY KEY", "server_id TEXT", "player_name TEXT", "type TEXT", "detail TEXT", "timestamp TEXT"},
	"schedules": {"id TEXT", "server_id TEXT", "name TEXT", "enabled INTEGER DEFAULT 1", "trigger_type TEXT", "cron_expr TEXT", "interval_mins INTEGER",
		"event_name TEXT", "only_if_players TEXT DEFAULT 'any'", "steps_json TEXT DEFAULT '[]'", "created_at TEXT"},
	"activity_log": {"id INTEGER PRIMARY KEY", "user_id TEXT", "username TEXT", "ip TEXT", "action TEXT", "server_id TEXT", "details TEXT", "created_at TEXT"},
	"app_settings": {"key TEXT", "value TEXT"},
	"metrics_hourly": {"server_id TEXT", "ts INTEGER", "cpu REAL", "mem_mb INTEGER", "players INTEGER", "tps REAL", "cpu_max REAL", "mem_max INTEGER",
		"players_max INTEGER"},
}

// adapt met la copie dans la forme lue par l'import.
func adapt(ctx context.Context, db *sql.DB) error {
	columns := func(table string) (map[string]bool, error) {
		rows, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				return nil, err
			}
			out[c] = true
		}
		return out, rows.Err()
	}
	exec := func(q string) error {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s : %w", q, err)
		}
		return nil
	}
	hadPlaytime := false
	if c, err := columns("players"); err != nil {
		return err
	} else {
		hadPlaytime = c["playtime_seconds"]
	}
	for _, r := range renamed {
		c, err := columns(r[0])
		if err != nil {
			return err
		}
		if c[r[1]] && !c[r[2]] {
			if err := exec(fmt.Sprintf(`ALTER TABLE %s RENAME COLUMN "%s" TO %s`, r[0], r[1], r[2])); err != nil {
				return err
			}
		}
	}
	for table, cols := range expected {
		have, err := columns(table)
		if err != nil {
			return err
		}
		if len(have) == 0 {
			if err := exec("CREATE TABLE " + table + " (" + strings.Join(cols, ", ") + ")"); err != nil {
				return err
			}
			continue
		}
		for _, c := range cols {
			name, def, _ := strings.Cut(c, " ")
			if !have[name] {
				if err := exec("ALTER TABLE " + table + " ADD COLUMN " + c); err != nil {
					return err
				}
			} else if _, val, ok := strings.Cut(def, " DEFAULT "); ok { // la v1 accepte des valeurs nulles que l'import ne lit pas
				if err := exec(fmt.Sprintf(`UPDATE %s SET %s = %s WHERE %s IS NULL`, table, name, val, name)); err != nil {
					return err
				}
			}
		}
	}
	for _, c := range []string{"modpack_id", "modpack_name", "modpack_source"} {
		if err := exec(fmt.Sprintf(`UPDATE server_profiles SET %s = '' WHERE %s IS NULL`, c, c)); err != nil {
			return err
		}
	}
	if hadPlaytime {
		return nil
	}
	// temps de jeu : la v1 publiée ne garde que les connexions
	return exec(`UPDATE players SET
		session_count = (SELECT count(*) FROM player_sessions s WHERE s.server_id = players.server_id AND s.username = players.username),
		playtime_seconds = coalesce((SELECT CAST(round(sum(max(0, julianday(s.left_at) - julianday(s.joined_at))) * 86400) AS INTEGER) FROM player_sessions s
			WHERE s.server_id = players.server_id AND s.username = players.username AND s.left_at IS NOT NULL), 0)`)
}

// ---- version de Minecraft et loader réellement installés ----

type installedLoader struct{ MC, Loader, Version string }

var (
	mcVersionRE  = regexp.MustCompile(`^(1\.\d{1,2}(\.\d{1,2})?|2[6-9]\.\d{1,2}(\.\d{1,2})?)$`)
	setupLoader  = regexp.MustCompile(`(?m)^\s*loaderVersion:\s*["']?([0-9][^\s"'#]*)`)
	setupMC      = regexp.MustCompile(`(?mi)^\s*mcVersion:[ \t]*["']?(\d+\.\d[\d.]{0,8})`)
	scriptLoader = regexp.MustCompile(`NEOFORGE_VERSION\s*=\s*["']?([0-9][^\s"']+)`)
)

func versionNumbers(v string) []int {
	v, _, _ = strings.Cut(v, "-")
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

func newest(versions []string) string {
	if len(versions) == 0 {
		return ""
	}
	sort.SliceStable(versions, func(i, j int) bool {
		a, b := versionNumbers(versions[i]), versionNumbers(versions[j])
		for k := 0; k < max(len(a), len(b)); k++ {
			x, y := 0, 0
			if k < len(a) {
				x = a[k]
			}
			if k < len(b) {
				y = b[k]
			}
			if x != y {
				return x < y
			}
		}
		return false
	})
	return versions[len(versions)-1]
}

// neoforgeMC : 21.1.226 → 1.21.1 ; 26.1.2.97 → 26.1.2 ; 26.2.0.88 → 26.2.
func neoforgeMC(v string) string {
	n := versionNumbers(v)
	if len(n) < 2 {
		return ""
	}
	mc := ""
	switch {
	case n[0] >= 26:
		mc = fmt.Sprintf("%d.%d", n[0], n[1])
		if len(n) > 2 && n[2] > 0 {
			mc += fmt.Sprintf(".%d", n[2])
		}
	case n[0] == 20 || n[0] == 21:
		mc = fmt.Sprintf("1.%d", n[0])
		if n[1] > 0 {
			mc += fmt.Sprintf(".%d", n[1])
		}
	}
	if !mcVersionRE.MatchString(mc) {
		return ""
	}
	return mc
}

// detectLoader lit dans les fichiers d'un serveur v1 le loader avec lequel il tourne : la v1 ne l'écrit pas dans
// sa base, et sans lui l'image installerait le dernier publié, souvent incompatible avec les mods du pack.
func detectLoader(dir, mc, loader string) installedLoader {
	out := installedLoader{MC: mc, Loader: strings.ToLower(loader)}
	var meta struct{ McVersion, Loader, LoaderVersion string }
	if b, err := os.ReadFile(filepath.Join(dir, ".craftarr-pack.json")); err == nil && json.Unmarshal(b, &meta) == nil {
		if out.Loader == "" {
			out.Loader = strings.ToLower(meta.Loader)
		}
		if mcVersionRE.MatchString(meta.McVersion) {
			out.MC = meta.McVersion
		}
		if strings.EqualFold(meta.Loader, out.Loader) {
			out.Version = meta.LoaderVersion
		}
	}
	setup := ""
	for _, n := range []string{"server-setup-config.yaml", "server-setup-config.yaml.done"} {
		if b, err := os.ReadFile(filepath.Join(dir, n)); err == nil {
			setup = string(b)
			break
		}
	}
	first := func(re *regexp.Regexp, s string) string {
		if m := re.FindStringSubmatch(s); m != nil {
			return m[1]
		}
		return ""
	}
	if out.Loader == "neoforge" {
		// ce qui est installé sur le disque prime : le monde a déjà tourné avec
		libs := filepath.Join(dir, "libraries", "net", "neoforged", "neoforge")
		var found []string
		if entries, err := os.ReadDir(libs); err == nil {
			for _, e := range entries {
				if _, err := os.Stat(filepath.Join(libs, e.Name(), "unix_args.txt")); err == nil {
					found = append(found, e.Name())
				}
			}
		}
		has := func(v string) bool {
			for _, f := range found {
				if f == v {
					return true
				}
			}
			return false
		}
		want := first(setupLoader, setup)
		switch {
		case want != "" && has(want):
			out.Version = want
		case out.Version != "" && has(out.Version): // celui que le pack demande
		case len(found) > 0:
			out.Version = newest(found)
		case out.Version == "":
			var scripts []string
			for _, pat := range []string{"startserver.*", "*/startserver.*"} {
				files, _ := filepath.Glob(filepath.Join(dir, pat))
				for _, f := range files {
					if b, err := os.ReadFile(f); err == nil {
						if v := first(scriptLoader, string(b)); v != "" {
							scripts = append(scripts, v)
						}
					}
				}
			}
			if out.Version = newest(scripts); out.Version == "" {
				out.Version = want
			}
		}
		if v := neoforgeMC(out.Version); v != "" {
			out.MC = v
		}
	} else if out.Version == "" && setup != "" {
		out.Version = first(setupLoader, setup)
	}
	if v := first(setupMC, setup); mcVersionRE.MatchString(v) && !mcVersionRE.MatchString(out.MC) {
		out.MC = v
	}
	if !mcVersionRE.MatchString(out.MC) { // « latest », ou une version de loader rangée au mauvais endroit
		out.MC = ""
	}
	return out
}
