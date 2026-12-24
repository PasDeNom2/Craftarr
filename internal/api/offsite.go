package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/backup"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const tagOffsite = "Hors site"

func offsiteErr(err error) error {
	switch {
	case errors.Is(err, backup.ErrBadOffsite):
		return huma.Error422UnprocessableEntity(err.Error())
	case errors.Is(err, backup.ErrNoOffsite):
		return huma.Error409Conflict(err.Error())
	}
	return backupErr(err)
}

type OffsiteRunDTO struct {
	ID         string `json:"id"`
	ServerID   string `json:"serverId"`
	Kind       string `json:"kind" enum:"send,fetch"`
	Status     string `json:"status" enum:"running,success,failed"`
	Copied     int    `json:"copied"`
	Message    string `json:"message,omitempty"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
}

func runDTOs(list []store.OffsiteRun) []OffsiteRunDTO {
	out := make([]OffsiteRunDTO, 0, len(list))
	for _, r := range list {
		out = append(out, OffsiteRunDTO{ID: r.ID, ServerID: r.ServerID, Kind: r.Kind, Status: r.Status, Copied: r.Copied, Message: r.Message,
			StartedAt: r.StartedAt, FinishedAt: r.FinishedAt})
	}
	return out
}

type OffsiteDTO struct {
	Available   bool            `json:"available" doc:"restic est présent"`
	Configured  bool            `json:"configured"`
	Enabled     bool            `json:"enabled" doc:"Envois planifiés"`
	Repository  string          `json:"repository" doc:"Identifiants éventuels masqués"`
	EnvKeys     []string        `json:"envKeys" doc:"Noms des variables d'environnement définies (jamais leurs valeurs)"`
	EveryHours  int             `json:"everyHours"`
	KeepDaily   int             `json:"keepDaily"`
	KeepWeekly  int             `json:"keepWeekly"`
	KeepMonthly int             `json:"keepMonthly"`
	Runs        []OffsiteRunDTO `json:"runs" doc:"Derniers envois, tous serveurs"`
}

// maskRepo retire d'une adresse de dépôt les identifiants qu'elle contiendrait (rest:https://u:p@hôte/).
func maskRepo(r string) string {
	for _, pfx := range []string{"rest:", "s3:", "swift:", ""} {
		rest, ok := strings.CutPrefix(r, pfx)
		if !ok || !strings.Contains(rest, "://") {
			continue
		}
		if u, err := url.Parse(rest); err == nil && u.User != nil {
			u.User = url.User("***")
			return pfx + u.String()
		}
	}
	return r
}

type OffsiteBody struct {
	Enabled     bool    `json:"enabled"`
	Repository  string  `json:"repository" minLength:"1" maxLength:"1024" doc:"s3:…, b2:…, azure:…, gs:…, rest:…, swift:… ou chemin absolu d'un dossier monté"`
	Password    string  `json:"password,omitempty" maxLength:"256" doc:"Mot de passe du dépôt distant ; vide : inchangé"`
	Env         *string `json:"env,omitempty" maxLength:"16384" doc:"Variables (identifiants du stockage), une par ligne CLE=valeur ; absent : inchangées"`
	EveryHours  int     `json:"everyHours" minimum:"0" maximum:"720" doc:"0 : envois manuels seulement"`
	KeepDaily   int     `json:"keepDaily" minimum:"0" maximum:"1000"`
	KeepWeekly  int     `json:"keepWeekly" minimum:"0" maximum:"1000"`
	KeepMonthly int     `json:"keepMonthly" minimum:"0" maximum:"1000"`
}

func (s *Server) offsiteDTO(ctx context.Context) (*OffsiteDTO, error) {
	c, ok, err := s.backups.Offsite(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("Configuration hors site illisible (clé de l'instance différente ?).")
	}
	out := &OffsiteDTO{Available: s.backups.Available(), Configured: ok, Enabled: c.Enabled, EveryHours: c.EveryHours, KeepDaily: c.KeepDaily,
		KeepWeekly: c.KeepWeekly, KeepMonthly: c.KeepMonthly, EnvKeys: []string{}}
	if ok {
		out.Repository = maskRepo(c.Repository)
		for k := range c.Env {
			out.EnvKeys = append(out.EnvKeys, k)
		}
		slices.Sort(out.EnvKeys)
	}
	runs, err := s.store.OffsiteRuns(ctx, "", 20)
	if err != nil {
		return nil, err
	}
	out.Runs = runDTOs(runs)
	return out, nil
}

func (s *Server) registerOffsite() {
	need := func(ctx context.Context) error {
		if s.backups == nil {
			return huma.Error503ServiceUnavailable("Sauvegardes indisponibles.")
		}
		return requireAdmin(ctx)
	}

	huma.Register(s.API, huma.Operation{
		OperationID: "getOffsite", Method: http.MethodGet, Path: "/api/offsite", Tags: []string{tagOffsite},
		Summary: "Dépôt hors site : configuration (sans secrets) et derniers envois",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body *OffsiteDTO }, error) {
		if err := need(ctx); err != nil {
			return nil, err
		}
		dto, err := s.offsiteDTO(ctx)
		if err != nil {
			return nil, err
		}
		return &struct{ Body *OffsiteDTO }{Body: dto}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "setOffsite", Method: http.MethodPut, Path: "/api/offsite", Tags: []string{tagOffsite},
		Summary:     "Configurer le dépôt hors site",
		Description: "Le dépôt est vérifié (et créé s'il n'existe pas) avant d'être enregistré. Mot de passe et variables sont chiffrés en base.",
		Metadata:    sessionOnly,
	}, func(ctx context.Context, in *struct{ Body OffsiteBody }) (*struct {
		Body struct {
			Created bool        `json:"created" doc:"Le dépôt distant vient d'être créé"`
			Offsite *OffsiteDTO `json:"offsite"`
		}
	}, error) {
		if err := need(ctx); err != nil {
			return nil, err
		}
		cur, ok, _ := s.backups.Offsite(ctx)
		b := in.Body
		c := backup.OffsiteConfig{Enabled: b.Enabled, Repository: b.Repository, Password: b.Password, Env: cur.Env, EveryHours: b.EveryHours,
			KeepDaily: b.KeepDaily, KeepWeekly: b.KeepWeekly, KeepMonthly: b.KeepMonthly}
		if c.Password == "" {
			if !ok {
				return nil, huma.Error422UnprocessableEntity("Mot de passe du dépôt manquant.")
			}
			// même dépôt : le mot de passe enregistré reste valable ; autre dépôt : il doit être redonné
			if c.Repository != cur.Repository {
				return nil, huma.Error422UnprocessableEntity("Nouveau dépôt : indiquez son mot de passe.")
			}
			c.Password = cur.Password
		}
		if b.Env != nil {
			env, err := backup.ParseEnv(*b.Env)
			if err != nil {
				return nil, offsiteErr(err)
			}
			c.Env = env
		}
		if c.Env == nil {
			c.Env = map[string]string{}
		}
		if err := backup.ValidateOffsite(&c); err != nil {
			return nil, offsiteErr(err)
		}
		created, err := s.backups.TestOffsite(ctx, c)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity("Dépôt inaccessible : " + err.Error())
		}
		if err := s.backups.SetOffsite(ctx, c); err != nil {
			return nil, offsiteErr(err)
		}
		s.audit(ctx, "offsite.update", maskRepo(c.Repository))
		dto, err := s.offsiteDTO(ctx)
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Created bool        `json:"created" doc:"Le dépôt distant vient d'être créé"`
				Offsite *OffsiteDTO `json:"offsite"`
			}
		}{}
		out.Body.Created, out.Body.Offsite = created, dto
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "deleteOffsite", Method: http.MethodDelete, Path: "/api/offsite", Tags: []string{tagOffsite},
		Summary: "Oublier le dépôt hors site", Description: "Le dépôt distant n'est pas touché.", DefaultStatus: http.StatusNoContent,
		Metadata: sessionOnly,
	}, func(ctx context.Context, _ *struct{}) (*struct{}, error) {
		if err := need(ctx); err != nil {
			return nil, err
		}
		if err := s.backups.ClearOffsite(ctx); err != nil {
			return nil, err
		}
		s.audit(ctx, "offsite.delete", "")
		return nil, nil
	})

	type serverOffsite struct {
		Configured bool                    `json:"configured"`
		Snapshots  []backup.RemoteSnapshot `json:"snapshots"`
		Error      string                  `json:"error,omitempty" doc:"Dépôt injoignable : message de restic"`
		Runs       []OffsiteRunDTO         `json:"runs"`
	}
	huma.Register(s.API, huma.Operation{
		OperationID: "serverOffsite", Method: http.MethodGet, Path: "/api/servers/{id}/offsite", Tags: []string{tagOffsite},
		Summary: "Sauvegardes du serveur dans le dépôt hors site",
	}, func(ctx context.Context, in *ServerID) (*struct{ Body serverOffsite }, error) {
		sv, err := s.backupAccess(ctx, in.ID, auth.PermView)
		if err != nil {
			return nil, err
		}
		out := &struct{ Body serverOffsite }{}
		out.Body.Snapshots = []backup.RemoteSnapshot{}
		_, ok, _ := s.backups.Offsite(ctx)
		out.Body.Configured = ok
		if ok {
			if list, err := s.backups.OffsiteSnapshots(ctx, sv.ID); err != nil {
				out.Body.Error = err.Error()
			} else {
				out.Body.Snapshots = list
			}
		}
		runs, err := s.store.OffsiteRuns(ctx, sv.ID, 10)
		if err != nil {
			return nil, err
		}
		out.Body.Runs = runDTOs(runs)
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "sendOffsite", Method: http.MethodPost, Path: "/api/servers/{id}/offsite", Tags: []string{tagOffsite},
		Summary: "Envoyer hors site maintenant", Description: "Recopie les sauvegardes du serveur absentes du dépôt distant, puis y applique la rétention.",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *ServerID) (*taskOutput, error) {
		sv, err := s.backupAccess(ctx, in.ID, auth.PermBackup)
		if err != nil {
			return nil, err
		}
		ti, err := s.backups.SendOffsite(sv.ID, principal(ctx).User.ID)
		if err != nil {
			return nil, offsiteErr(err)
		}
		s.audit(ctx, "offsite.send", sv.Slug)
		return &taskOutput{Body: ti}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "fetchOffsite", Method: http.MethodPost, Path: "/api/servers/{id}/offsite/{snapshot}/fetch", Tags: []string{tagOffsite},
		Summary:       "Rapatrier une sauvegarde hors site",
		Description:   "Copie l'instantané dans le dépôt local : il apparaît parmi les sauvegardes du serveur et se restaure comme les autres.",
		DefaultStatus: http.StatusAccepted,
	}, func(ctx context.Context, in *struct {
		ServerID
		Snapshot string `path:"snapshot" minLength:"64" maxLength:"64" pattern:"^[0-9a-f]+$"`
	}) (*taskOutput, error) {
		sv, err := s.backupAccess(ctx, in.ID, auth.PermRestore)
		if err != nil {
			return nil, err
		}
		ti, err := s.backups.FetchOffsite(sv.ID, in.Snapshot, principal(ctx).User.ID)
		if err != nil {
			return nil, offsiteErr(err)
		}
		s.audit(ctx, "offsite.fetch", sv.Slug+" "+in.Snapshot[:8])
		return &taskOutput{Body: ti}, nil
	})
}

// ---- stockage ----

type StorageServer struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	Server   int64  `json:"server" doc:"Installation active (monde compris)"`
	Profiles int64  `json:"profiles" doc:"Profils rangés"`
	Other    int64  `json:"other" doc:"Historique des fichiers, retour arrière des mises à jour, restes d'opérations"`
	Backups  int    `json:"backups"`
}

type DeletedServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type StorageDTO struct {
	DiskTotal   int64           `json:"diskTotal" doc:"0 si inconnu"`
	DiskFree    int64           `json:"diskFree"`
	LastCheck   *backup.Check   `json:"lastCheck,omitempty" doc:"Dernière vérification du dépôt"`
	Repo        int64           `json:"repo" doc:"Dépôt de sauvegarde local (après déduplication et compression)"`
	Cache       int64           `json:"cache" doc:"Cache des mods et modpacks"`
	CacheFiles  int             `json:"cacheFiles"`
	CacheSaved  int64           `json:"cacheSaved" doc:"Espace économisé par le partage des fichiers du cache"`
	Servers     []StorageServer `json:"servers"`
	Deleted     []DeletedServer `json:"deleted" doc:"Fichiers de serveurs supprimés, gardés sur le disque"`
	Leftovers   int64           `json:"leftovers" doc:"Restes d'opérations interrompues et envois abandonnés, supprimables"`
	LeftoverN   int             `json:"leftoverCount"`
	DataDirPath string          `json:"dataDir"`
}

// deletedServers : serveurs supprimés dont les fichiers sont encore sur le disque (id → nom).
func (s *Server) deletedServers(ctx context.Context) map[string]string {
	out := map[string]string{}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT id, name FROM servers WHERE deleted_at IS NOT NULL`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			if _, err := os.Stat(filepath.Join(s.cfg.DataDir, "servers", id)); err == nil {
				out[id] = name
			}
		}
	}
	return out
}

// leftovers : restes d'opérations interrompues (jamais ceux d'un serveur occupé par une tâche).
func (s *Server) leftovers() []string {
	data := s.cfg.DataDir
	busy := map[string]bool{}
	if s.tasks != nil {
		for _, a := range s.tasks.Active() {
			busy[a.ServerID] = true
		}
	}
	var out []string
	// archives reçues et copies temporaires : seulement les anciennes (une opération peut être en cours)
	for _, d := range []string{"uploads", "world-download", "v1-backups"} {
		ents, _ := os.ReadDir(filepath.Join(data, "cache", d))
		for _, e := range ents {
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 6*time.Hour {
				out = append(out, filepath.Join(data, "cache", d, e.Name()))
			}
		}
	}
	srvs, _ := os.ReadDir(filepath.Join(data, "servers"))
	for _, e := range srvs {
		if !e.IsDir() || busy[e.Name()] {
			continue
		}
		root := filepath.Join(data, "servers", e.Name())
		for _, n := range []string{"restore.tmp", "server.old", "world-import.tmp"} {
			if _, err := os.Lstat(filepath.Join(root, n)); err == nil {
				out = append(out, filepath.Join(root, n))
			}
		}
		if ps, err := os.ReadDir(filepath.Join(root, "profiles")); err == nil {
			for _, p := range ps {
				if strings.HasSuffix(p.Name(), ".deleting") {
					out = append(out, filepath.Join(root, "profiles", p.Name()))
				}
			}
		}
	}
	return out
}

func (s *Server) registerStorage() {
	huma.Register(s.API, huma.Operation{
		OperationID: "getStorage", Method: http.MethodGet, Path: "/api/storage", Tags: []string{tagOffsite},
		Summary: "Occupation du disque : serveurs, profils, sauvegardes, cache",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body StorageDTO }, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if s.world == nil {
			return nil, huma.Error503ServiceUnavailable("Indisponible.")
		}
		data := s.cfg.DataDir
		out := &struct{ Body StorageDTO }{}
		b := &out.Body
		b.DataDirPath = data
		b.DiskTotal, b.DiskFree = servers.DiskUsage(data)
		if s.backups != nil {
			b.Repo, _ = s.backups.Stats(ctx)
			b.LastCheck = s.backups.LastCheck(ctx)
		}
		if s.inst != nil {
			b.CacheFiles, b.Cache, b.CacheSaved, _ = s.inst.CacheStats(ctx)
		}
		list, err := s.store.ListServers(ctx)
		if err != nil {
			return nil, err
		}
		b.Servers = []StorageServer{}
		for _, sv := range list {
			root := filepath.Join(data, "servers", sv.ID)
			ss := StorageServer{ID: sv.ID, Name: sv.Name, Slug: sv.Slug, Server: s.world.DirSize(filepath.Join(root, "server")),
				Profiles: s.world.DirSize(filepath.Join(root, "profiles"))}
			ss.Other = max(0, s.world.DirSize(root)-ss.Server-ss.Profiles)
			if bs, err := s.store.Backups(ctx, sv.ID); err == nil {
				ss.Backups = len(bs)
			}
			b.Servers = append(b.Servers, ss)
		}
		b.Deleted = []DeletedServer{}
		for id, name := range s.deletedServers(ctx) {
			b.Deleted = append(b.Deleted, DeletedServer{ID: id, Name: name, Size: s.world.DirSize(filepath.Join(data, "servers", id))})
		}
		slices.SortFunc(b.Deleted, func(a, c DeletedServer) int { return strings.Compare(a.Name, c.Name) })
		for _, p := range s.leftovers() {
			b.LeftoverN++
			b.Leftovers += s.world.DirSize(p)
		}
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID: "cleanStorage", Method: http.MethodPost, Path: "/api/storage/cleanup", Tags: []string{tagOffsite},
		Summary: "Supprimer les restes d'opérations interrompues",
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
			Removed int   `json:"removed"`
			Freed   int64 `json:"freed"`
		}
	}, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if s.world == nil {
			return nil, huma.Error503ServiceUnavailable("Indisponible.")
		}
		out := &struct {
			Body struct {
				Removed int   `json:"removed"`
				Freed   int64 `json:"freed"`
			}
		}{}
		for _, p := range s.leftovers() {
			n := s.world.DirSize(p)
			if err := os.RemoveAll(p); err == nil {
				out.Body.Removed++
				out.Body.Freed += n
			}
		}
		s.audit(ctx, "storage.cleanup", "")
		return out, nil
	})
}

func (s *Server) registerPurge() {
	huma.Register(s.API, huma.Operation{
		OperationID: "purgeDeletedServer", Method: http.MethodDelete, Path: "/api/storage/servers/{id}", Tags: []string{tagOffsite},
		Summary:     "Effacer les fichiers d'un serveur supprimé (définitif)",
		Description: "Ses sauvegardes restent dans le dépôt.", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *ServerID) (*struct{}, error) {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		name, ok := s.deletedServers(ctx)[in.ID]
		if !ok {
			return nil, huma.Error404NotFound("Aucun serveur supprimé avec des fichiers sous cet identifiant.")
		}
		if err := os.RemoveAll(filepath.Join(s.cfg.DataDir, "servers", in.ID)); err != nil {
			return nil, err
		}
		s.audit(ctx, "storage.purge", name)
		return nil, nil
	})
}
