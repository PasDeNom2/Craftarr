package importv1

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/craftarr/craftarr/v2/internal/backup"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// Archiver : ce que l'import demande au service de sauvegarde (conversion des ZIP, dépôt hors site).
type Archiver interface {
	Available() bool
	ImportArchive(ctx context.Context, srvID, zipPath string, at time.Time, note string) (*store.Backup, error)
	Offsite(ctx context.Context) (backup.OffsiteConfig, bool, error)
	SetOffsite(ctx context.Context, c backup.OffsiteConfig) error
}

// installOf : type d'installation v2 d'un serveur ou d'un profil v1.
func installOf(source, loader, mc, packID, packVerID, packName, packVer, loaderVer string) (kind, version string, pack store.Pack) {
	if source == "vanilla" || source == "" {
		k, ok := standalone[strings.ToLower(loader)]
		if !ok {
			k = "vanilla"
		}
		if mc == "latest" {
			mc = ""
		}
		return k, mc, store.Pack{}
	}
	return "modpack", mc, store.Pack{Source: source, ProjectID: packID, VersionID: packVerID, Name: packName, VersionName: packVer,
		Loader: strings.ToLower(loader), LoaderVersion: loaderVer}
}

// ---- prégénération ----

// pregenOf : réglages et avancement de la prégénération d'un serveur v1. Une tâche en cours reprend
// là où elle en était (l'état de Chunky est dans les fichiers du serveur, copiés avec lui).
func pregenOf(srvID string, enabled, radius, pause int, worlds string, index int, status string, progress float64) *store.Pregen {
	p := store.DefaultPregen
	p.ServerID = srvID
	p.Enabled, p.PausePlayers = enabled == 1, pause == 1
	p.Radius = min(max(radius, 100), 50000)
	if worlds != "" {
		p.Worlds = worlds
	}
	p.WorldIndex, p.Progress = max(index, 0), min(max(progress, 0), 100)
	if status == "done" {
		p.Status, p.Progress = "done", 100
	}
	return &p
}

// ---- profils rangés ----

func (r *run) importProfiles(ctx context.Context) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT id, server_id, name, modpack_id, modpack_name, modpack_source, coalesce(modpack_version,''),
		coalesce(modpack_version_id,''), coalesce(mc_version,''), coalesce(loader_type,''), created_at, last_used_at
		FROM server_profiles ORDER BY server_id, created_at`)
	if err != nil {
		return err
	}
	type v1prof struct {
		id, srv, name, packID, packName, source, packVer, packVerID, mc, loader string
		created, used                                                           sql.NullString
	}
	var list []v1prof
	for rows.Next() {
		var p v1prof
		if err := rows.Scan(&p.id, &p.srv, &p.name, &p.packID, &p.packName, &p.source, &p.packVer, &p.packVerID, &p.mc, &p.loader,
			&p.created, &p.used); err != nil {
			rows.Close()
			return err
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range list {
		srvID, ok := r.servers[p.srv]
		if !ok {
			continue
		}
		if _, ok := r.mapped(ctx, "profile", p.id); ok {
			r.r.Skipped++
			continue
		}
		src := filepath.Join(r.o.From, "servers", p.srv, "profiles", p.id)
		loaderVer := ""
		if p.source != "vanilla" && p.source != "" {
			d := detectLoader(src, p.mc, p.loader)
			p.mc, p.loader, loaderVer = d.MC, d.Loader, d.Version
			p.packVerID = cmp.Or(p.packVerID, "v1")
		}
		kind, mc, pack := installOf(p.source, p.loader, p.mc, p.packID, p.packVerID, p.packName, p.packVer, loaderVer)
		if kind == "modpack" && p.source != "curseforge" && p.source != "modrinth" {
			pack.Source = sourceID(p.source)
		}
		name := strings.TrimSpace(p.name)
		if name == "" {
			name = "Profil"
		} else if rs := []rune(name); len(rs) > 48 {
			name = string(rs[:48])
		}
		prof := &store.Profile{ID: store.NewID(), ServerID: srvID, Name: name, Kind: kind, MCVersion: mc, Pack: pack,
			Installed: []store.InstalledFile{}, CreatedAt: orNow(ms(p.created)), LastUsedAt: ms(p.used)}
		if _, err := os.Stat(src); err != nil {
			r.r.note("Profil « %s » de « %s » : dossier %s introuvable, non repris.", p.name, r.snames[p.srv], src)
			continue
		}
		dst := filepath.Join(r.o.DataDir, "servers", srvID, "profiles", prof.ID)
		files, bytes, _, err := r.copyTree(ctx, src, dst)
		if err != nil {
			if r.o.Apply {
				os.RemoveAll(dst)
			}
			return fmt.Errorf("profil « %s » : %w", p.name, err)
		}
		if r.o.Apply {
			if err := r.st.InsertProfile(ctx, prof); err != nil {
				os.RemoveAll(dst)
				return fmt.Errorf("profil « %s » : %w", p.name, err)
			}
		}
		r.r.Profiles++
		r.r.Files += files
		r.r.Bytes += bytes
		if err := r.remember(ctx, "profile", p.id, prof.ID); err != nil {
			return err
		}
	}
	return nil
}

// ---- sauvegardes ZIP → instantanés restic ----

// backupFile retrouve l'archive d'une sauvegarde v1 : chemin enregistré (dans le conteneur v1, sous /data),
// puis dossier backups/<serveur>/ du dossier de la v1.
func (r *run) backupFile(serverID, filename, path string) string {
	var cands []string
	if path != "" {
		cands = append(cands, path)
		if rel, ok := strings.CutPrefix(filepath.ToSlash(path), "/data/"); ok {
			cands = append(cands, filepath.Join(r.o.From, filepath.FromSlash(rel)))
		}
	}
	if base := filepath.Base(filename); base != "." && base != "/" {
		cands = append(cands, filepath.Join(r.o.From, "backups", serverID, base), filepath.Join(r.o.From, "backups", base))
	}
	for _, c := range cands {
		if fi, err := os.Stat(c); err == nil && fi.Mode().IsRegular() {
			return c
		}
	}
	return ""
}

var v1Triggers = map[string]string{"manual": "manuelle", "scheduled": "planifiée", "auto": "planifiée", "pre-update": "avant mise à jour",
	"pre_update": "avant mise à jour", "pre-restore": "avant restauration", "pre-profile": "avant changement de profil"}

func (r *run) importBackups(ctx context.Context) error {
	rows, err := r.v1.QueryContext(ctx, `SELECT id, server_id, filename, path, format, size_bytes, trigger, coalesce(modpack_version_at_backup,''),
		created_at FROM backups ORDER BY server_id, created_at`)
	if err != nil {
		return err
	}
	type v1bk struct {
		id, srv, filename, path, format string
		size                            int64
		trigger, packVer                string
		created                         sql.NullString
	}
	var list []v1bk
	for rows.Next() {
		var b v1bk
		if err := rows.Scan(&b.id, &b.srv, &b.filename, &b.path, &b.format, &b.size, &b.trigger, &b.packVer, &b.created); err != nil {
			rows.Close()
			return err
		}
		list = append(list, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return err
	}
	if r.o.Backups == nil || !r.o.Backups.Available() {
		r.r.note("%d sauvegarde(s) ZIP de la v1 non converties : restic est introuvable. Elles restent dans %s.", len(list), filepath.Join(r.o.From, "backups"))
		return nil
	}
	missing, other := 0, 0
	for i, b := range list {
		srvID, ok := r.servers[b.srv]
		if !ok {
			continue
		}
		if _, ok := r.mapped(ctx, "backup", b.id); ok {
			r.r.Skipped++
			continue
		}
		if b.format != "zip" {
			other++
			continue
		}
		file := r.backupFile(b.srv, b.filename, b.path)
		if file == "" {
			missing++
			continue
		}
		fi, _ := os.Stat(file)
		r.r.BackupBytes += fi.Size()
		r.r.Backups++
		if !r.o.Apply {
			continue
		}
		at := time.UnixMilli(orNow(ms(b.created)))
		note := "Reprise v1"
		if t, ok := v1Triggers[b.trigger]; ok {
			note += " · " + t
		}
		if b.packVer != "" {
			note += " · modpack " + b.packVer
		}
		fmt.Fprintf(r.o.Out, "  sauvegarde %d/%d : %s (%s)\n", i+1, len(list), b.filename, human(fi.Size()))
		nb, err := r.o.Backups.ImportArchive(ctx, srvID, file, at, note)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.r.Backups--
			r.r.note("Sauvegarde %s de « %s » non convertie : %v.", b.filename, r.snames[b.srv], err)
			continue
		}
		if err := r.remember(ctx, "backup", b.id, nb.ID); err != nil {
			return err
		}
	}
	if missing > 0 {
		r.r.note("%d sauvegarde(s) de la v1 introuvable(s) sur le disque (fichier supprimé ou déplacé).", missing)
	}
	if other > 0 {
		r.r.note("%d sauvegarde(s) de la v1 au format zst non converties (seul le ZIP est repris) : elles restent dans %s.", other, filepath.Join(r.o.From, "backups"))
	}
	return nil
}

// ---- dépôt hors site ----

func (r *run) importOffsite(ctx context.Context) error {
	get := func(k string) sql.NullString {
		var v sql.NullString
		r.v1.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, k).Scan(&v)
		return v
	}
	repo := get("offsite_repository")
	if !repo.Valid || strings.TrimSpace(repo.String) == "" {
		return nil
	}
	if r.o.Backups == nil {
		r.r.note("Dépôt hors site de la v1 non repris (service de sauvegarde indisponible).")
		return nil
	}
	if _, ok, _ := r.o.Backups.Offsite(ctx); ok {
		r.r.note("Dépôt hors site de la v1 non repris : la v2 en a déjà un.")
		return nil
	}
	pw, err := r.decrypt(get("offsite_password"))
	if err != nil {
		r.r.note("Dépôt hors site de la v1 non repris : mot de passe illisible (%v).", err)
		return nil
	}
	c := backup.DefaultOffsite
	c.Repository, c.Password, c.Env = strings.TrimSpace(repo.String), pw, map[string]string{}
	if env := get("offsite_env"); env.Valid && env.String != "" {
		plain, err := r.decrypt(env)
		if err != nil {
			r.r.note("Dépôt hors site de la v1 non repris : variables illisibles (%v).", err)
			return nil
		}
		if c.Env, err = backup.ParseEnv(plain); err != nil {
			r.r.note("Dépôt hors site de la v1 non repris : %v.", err)
			return nil
		}
	}
	for k, p := range map[string]*int{"offsite_keep_daily": &c.KeepDaily, "offsite_keep_weekly": &c.KeepWeekly, "offsite_keep_monthly": &c.KeepMonthly} {
		if v := get(k); v.Valid {
			if n, err := strconv.Atoi(strings.TrimSpace(v.String)); err == nil && n >= 0 && n <= 1000 {
				*p = n
			}
		}
	}
	var on int
	r.v1.QueryRowContext(ctx, `SELECT count(*) FROM servers WHERE offsite_enabled = 1`).Scan(&on)
	c.Enabled = on > 0
	if err := backup.ValidateOffsite(&c); err != nil {
		r.r.note("Dépôt hors site de la v1 non repris : %v.", err)
		return nil
	}
	if r.o.Apply {
		if err := r.o.Backups.SetOffsite(ctx, c); err != nil {
			return err
		}
	}
	r.r.Offsite = true
	if c.Enabled {
		r.r.note("Sauvegarde hors site : la v2 envoie les sauvegardes de tous les serveurs (une fois par jour), pas seulement de ceux choisis dans la v1. Réglable dans Réglages → Hors site.")
	}
	return nil
}
