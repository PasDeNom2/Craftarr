// Package install orchestre le contenu d'un serveur : installation d'un modpack, mise à jour en deux temps
// (plan préparé pendant que le serveur tourne, puis application), ajout et gestion des mods.
package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/secret"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

var (
	ErrNoPack      = errors.New("ce serveur n'a pas de modpack")
	ErrNoPlan      = errors.New("aucune mise à jour préparée : préparez-la d'abord")
	ErrNoModList   = errors.New("ce catalogue ne donne pas la liste des mods de ses modpacks")
	ErrNoLoader    = errors.New("un serveur Vanilla n'accepte pas de mods : choisissez Fabric, Forge, NeoForge, Paper ou un modpack")
	ErrBadSource   = errors.New("source inconnue")
	ErrBadFile     = errors.New("fichier invalide")
	ErrNotExpected = errors.New("ce n'est pas un des fichiers attendus (vérifiez la version téléchargée)")
)

type Service struct {
	listMu   sync.Mutex
	lists    map[string][]content.PackMod // contenu des modpacks consultés
	customMu sync.Mutex
	custom   map[string]*content.Custom // catalogues de l'administrateur actifs
	st       *store.Store
	cas      *content.CAS
	mgr      *servers.Manager
	run      *tasks.Runner
	box      *secret.Box
	envKey   string
	log      *slog.Logger

	Modrinth   *content.Modrinth
	CurseForge *content.CurseForge
	Icons      *content.Icons

	nameMu   sync.Mutex
	jarNames map[string][2]string // nom et version lus dans les jars (jarName)
	titles   map[string]string    // « source:projet » → nom, appris des recherches (Title)

	// BeforeApply : sauvegarde de sécurité, serveur arrêté, avant de modifier une installation existante.
	BeforeApply func(ctx context.Context, t *tasks.T, srvID string) error

	mu       sync.Mutex
	prepared map[string]*content.Plan // plan préparé, par serveur
}

func New(st *store.Store, cas *content.CAS, pool *content.Pool, mgr *servers.Manager, run *tasks.Runner, key []byte, envKey string, log *slog.Logger) *Service {
	s := &Service{st: st, cas: cas, mgr: mgr, run: run, box: secret.NewBox(key), envKey: envKey, log: log, prepared: map[string]*content.Plan{}}
	s.Modrinth = content.NewModrinth(pool)
	s.CurseForge = content.NewCurseForge(pool, s.cfKey)
	s.CurseForge.Mirror, s.CurseForge.Twin = s.Modrinth.Mirror, s.Modrinth.Twin
	s.CurseForge.Official = content.NewFTB(pool).Files
	s.Icons = content.NewIcons(cas.IconDir(), map[string]content.IconSource{"modrinth": s.Modrinth, "curseforge": s.CurseForge})
	return s
}

// ---- clé CurseForge : réglage chiffré en base, sinon variable d'environnement ----

const secretOwner, secretName = "instance", "curseforge_api_key"

func (s *Service) cfKey(ctx context.Context) string {
	if n, ct, err := s.st.Secret(ctx, secretOwner, secretName); err == nil {
		if k, err := s.box.Open(secretOwner, secretName, n, ct); err == nil {
			return string(k)
		}
	}
	return s.envKey
}

// CFKeyState : la clé est-elle configurée, et d'où vient-elle ? (jamais la clé elle-même)
func (s *Service) CFKeyState(ctx context.Context) (configured bool, from string) {
	if _, _, err := s.st.Secret(ctx, secretOwner, secretName); err == nil {
		return true, "settings"
	}
	if s.envKey != "" {
		return true, "env"
	}
	return false, ""
}

func (s *Service) SetCFKey(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return s.st.DeleteSecret(ctx, secretOwner, secretName)
	}
	n, ct := s.box.Seal(secretOwner, secretName, []byte(key))
	return s.st.PutSecret(ctx, secretOwner, secretName, n, ct)
}

func (s *Service) Source(name string) (content.Source, error) {
	switch name {
	case "modrinth":
		return s.Modrinth, nil
	case "curseforge":
		return s.CurseForge, nil
	}
	s.customMu.Lock()
	defer s.customMu.Unlock()
	if c, ok := s.custom[name]; ok {
		return c, nil
	}
	return nil, ErrBadSource
}

// Loader : loader à utiliser pour les mods d'un serveur (vide = pas de mods possibles).
func Loader(srv *store.Server) string {
	if srv.Pack.Loader != "" {
		return srv.Pack.Loader
	}
	switch srv.Kind {
	case "fabric", "forge", "neoforge", "paper", "purpur":
		return srv.Kind
	}
	return ""
}

// PackVersion : version demandée, ou la plus récente version stable du projet si elle est vide.
func (s *Service) PackVersion(ctx context.Context, source, project, version string) (string, error) {
	if version != "" {
		return version, nil
	}
	src, err := s.Source(source)
	if err != nil {
		return "", err
	}
	list, err := src.Versions(ctx, project, "modpack", "", "")
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", errors.New("ce modpack n'a aucune version publiée")
	}
	for _, v := range list { // la plus récente version stable ; à défaut, la plus récente
		if v.Channel == "" || v.Channel == "release" {
			return v.ID, nil
		}
	}
	return list[0].ID, nil
}

func rollbackDir(serverDir string) string { return filepath.Join(filepath.Dir(serverDir), "rollback") }

// ---- installation d'un modpack ----

// InstallPack installe (ou remplace) le modpack d'un serveur. start : démarrer le serveur ensuite
// (il est de toute façon relancé s'il tournait).
func (s *Service) InstallPack(srvID, source, project, version, by string, start bool) (tasks.Info, error) {
	src, err := s.Source(source)
	if err != nil {
		return tasks.Info{}, err
	}
	return s.run.Submit(srvID, "pack.install", "Installation du modpack", by, func(ctx context.Context, t *tasks.T) (err error) {
		if srv, e := s.mgr.Server(srvID); e == nil && srv.Pack.VersionID == "" {
			s.mgr.Reserve(srvID)
		}
		defer func() {
			if err != nil { // serveur sans modpack (création) : il passe en erreur au lieu de rester « en préparation »
				if srv, e := s.mgr.Server(srvID); e == nil && srv.Pack.VersionID == "" {
					why := "Installation du modpack impossible : " + Describe(err)
					if ctx.Err() != nil {
						why = "Installation annulée : relancez-la depuis l'onglet Contenu, ou supprimez ce serveur."
					}
					s.mgr.Abandon(srvID, why)
				}
			}
		}()
		t.Phase("Lecture du modpack")
		version, err := s.PackVersion(ctx, source, project, version)
		if err != nil {
			return err
		}
		tg, err := src.ResolvePack(ctx, s.cas, project, version)
		s.setMissing(ctx, srvID, version, err)
		if err != nil {
			return err
		}
		t.Phase("Téléchargement des fichiers")
		if err := s.cas.Prefetch(ctx, tg, t.Progress); err != nil {
			return err
		}
		if err := s.cas.Complete(ctx, tg); err != nil {
			return err
		}
		return s.apply(ctx, t, srvID, tg, start, "Installation du modpack")
	})
}

// apply : arrêt, application du plan recalculé sur l'état réel du disque, enregistrement, redémarrage.
func (s *Service) apply(ctx context.Context, t *tasks.T, srvID string, tg *content.Target, start bool, detail string) (err error) {
	t.Phase("Arrêt du serveur")
	wasUp, release, err := s.mgr.Hold(ctx, srvID, detail)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil { // installation précédente intacte (ou restaurée) : relancée telle quelle si elle tournait
			release(wasUp)
		} else {
			release(start || wasUp)
		}
	}()
	t.Phase("Application des changements")
	dir := s.mgr.ServerDir(srvID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	inst, err := s.installed(ctx, srvID, tg)
	if err != nil {
		return err
	}
	if len(inst) > 0 && s.BeforeApply != nil {
		if err := s.BeforeApply(ctx, t, srvID); err != nil {
			return fmt.Errorf("sauvegarde avant mise à jour impossible, rien n'a été modifié : %w", err)
		}
		t.Phase("Application des changements")
	}
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return err
	}
	want := *tg
	if srv.Pack.ProjectID == tg.ProjectID { // autre modpack : les retraits de l'ancien ne le concernent pas
		want = tg.Without(srv.Extras.RemovedMods)
	}
	plan := content.Diff(dir, inst, &want)
	if err := plan.Begin(dir, rollbackDir(dir), inst, srv); err != nil {
		return fmt.Errorf("préparation du retour arrière : %w", err)
	}
	defer func() {
		if err != nil {
			if e := s.recover(context.WithoutCancel(ctx), srvID); e != nil {
				s.log.Error("retour arrière de l'installation", "serveur", srvID, "err", e)
				err = fmt.Errorf("%w (retour arrière incomplet : %v)", err, e)
			}
		}
	}()
	put, err := s.cas.Apply(ctx, dir, rollbackDir(dir), plan)
	if err != nil {
		return err
	}
	// fichiers en place : une annulation ne doit plus laisser la base en retard sur le disque
	ctx = context.WithoutCancel(ctx)
	if err := s.st.ReplaceInstalled(ctx, srvID, plan.Untrack, put); err != nil {
		return err
	}
	if err := s.mgr.Reconfigure(ctx, srvID, func(sv *store.Server) {
		sv.Kind, sv.MCVersion, sv.Pack = "modpack", tg.MC, tg.Pack()
	}); err != nil {
		return err
	}
	if err := content.Commit(rollbackDir(dir)); err != nil {
		return err
	}
	if srv.Pack.ProjectID != tg.ProjectID && len(srv.Extras.RemovedMods) > 0 {
		s.setRemoved(ctx, srvID, func([]string) []string { return nil })
	}
	t.SetResult(view(plan))
	return nil
}

// recover annule une installation qui n'est pas allée au bout : fichiers, fichiers suivis et configuration.
func (s *Service) recover(ctx context.Context, srvID string) error {
	rb := rollbackDir(s.mgr.ServerDir(srvID))
	j, err := content.Recover(rb)
	if j == nil || err != nil {
		return err
	}
	now, err := s.st.InstalledFiles(ctx, srvID)
	if err != nil {
		return err
	}
	var paths []string
	for _, f := range now {
		paths = append(paths, f.Path)
	}
	if err := s.st.ReplaceInstalled(ctx, srvID, paths, j.Installed); err != nil {
		return err
	}
	err = s.mgr.Reconfigure(ctx, srvID, func(sv *store.Server) {
		sv.Kind, sv.MCVersion, sv.Pack, sv.ProfileName = j.Server.Kind, j.Server.MCVersion, j.Server.Pack, j.Server.ProfileName
	})
	if errors.Is(err, servers.ErrNotFound) { // au démarrage de Craftarr, avant le superviseur
		j.Server.ID = srvID
		err = s.st.SetInstall(ctx, &j.Server)
	}
	if err != nil {
		return err
	}
	return content.Commit(rb)
}

// Recover annule les installations interrompues par un arrêt de Craftarr (à appeler avant le superviseur).
func (s *Service) Recover(ctx context.Context) {
	list, err := s.st.ListServers(ctx)
	if err != nil {
		s.log.Error("installations interrompues", "err", err)
		return
	}
	for _, sv := range list {
		if _, err := os.Stat(rollbackDir(s.mgr.ServerDir(sv.ID)) + ".json"); err != nil {
			continue
		}
		if err := s.recover(ctx, sv.ID); err != nil {
			s.log.Error("retour arrière d'une installation interrompue", "serveur", sv.Name, "err", err)
		} else {
			s.log.Info("installation interrompue annulée : le serveur est revenu à sa version précédente", "serveur", sv.Name)
		}
	}
}

// setRemoved modifie la liste des mods du pack que l'utilisateur a retirés.
func (s *Service) setRemoved(ctx context.Context, srvID string, fn func([]string) []string) {
	if _, err := s.mgr.Update(ctx, srvID, func(sv *store.Server) error {
		sv.Extras.RemovedMods = fn(slices.Clone(sv.Extras.RemovedMods))
		return nil
	}); err != nil {
		s.log.Warn("mods retirés du modpack", "serveur", srvID, "err", err)
	}
}

// setMissing retient les fichiers à demander à l'utilisateur (aucun si le modpack a pu être lu en entier).
func (s *Service) setMissing(ctx context.Context, srvID, version string, err error) {
	var me *content.ErrManual
	var want *store.MissingFiles
	if errors.As(err, &me) && len(me.Items) > 0 {
		want = &store.MissingFiles{Version: version, Files: []store.MissingFile{}}
		for _, i := range me.Items {
			want.Files = append(want.Files, store.MissingFile{Name: i.Name, File: i.File, URL: i.URL, SHA1: i.SHA1})
		}
	} else if err != nil {
		return // panne passagère : la liste précédente reste valable
	}
	if srv, e := s.mgr.Server(srvID); e != nil || (want == nil && srv.Extras.Missing == nil) {
		return
	}
	if _, e := s.mgr.Update(context.WithoutCancel(ctx), srvID, func(sv *store.Server) error {
		sv.Extras.Missing = want
		return nil
	}); e != nil {
		s.log.Warn("fichiers manquants du modpack", "serveur", srvID, "err", e)
	}
}

// Deposit reçoit un fichier manquant du modpack : il n'est accepté que si son empreinte est celle attendue.
func (s *Service) Deposit(ctx context.Context, srvID string, r io.Reader) (store.Server, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return srv, err
	}
	if srv.Extras.Missing == nil {
		return srv, ErrNotExpected
	}
	if _, _, err := s.cas.Put(ctx, r); err != nil {
		return srv, err
	}
	found := false
	out, err := s.mgr.Update(ctx, srvID, func(sv *store.Server) error {
		if sv.Extras.Missing == nil {
			return ErrNotExpected
		}
		left := []store.MissingFile{}
		for _, f := range sv.Extras.Missing.Files {
			if _, ok := s.cas.Lookup(ctx, content.Want{SHA1: f.SHA1}); ok && f.SHA1 != "" {
				found = true
			} else {
				left = append(left, f)
			}
		}
		if !found {
			return ErrNotExpected
		}
		sv.Extras.Missing = &store.MissingFiles{Version: sv.Extras.Missing.Version, Files: left}
		return nil
	})
	return out, err
}

// Repair remet le modpack dans l'état de sa version installée : fichiers manquants ou abîmés, mods retirés. Le
// monde, les mods ajoutés et les configurations modifiées restent en place.
func (s *Service) Repair(srvID, by string) (tasks.Info, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return tasks.Info{}, err
	}
	if srv.Pack.ProjectID == "" || srv.Pack.VersionID == "" {
		return tasks.Info{}, ErrNoPack
	}
	src, err := s.Source(srv.Pack.Source)
	if err != nil {
		return tasks.Info{}, err
	}
	return s.run.Submit(srvID, "pack.repair", "Réparation de l'installation", by, func(ctx context.Context, t *tasks.T) error {
		t.Phase("Lecture du modpack")
		tg, err := src.ResolvePack(ctx, s.cas, srv.Pack.ProjectID, srv.Pack.VersionID)
		if err != nil {
			return err
		}
		t.Phase("Téléchargement des fichiers")
		if err := s.cas.Prefetch(ctx, tg, t.Progress); err != nil {
			return err
		}
		if err := s.cas.Complete(ctx, tg); err != nil {
			return err
		}
		before := srv.Extras.RemovedMods
		s.setRemoved(ctx, srvID, func([]string) []string { return nil })
		if err := s.apply(ctx, t, srvID, tg, false, "Réparation"); err != nil {
			s.setRemoved(context.WithoutCancel(ctx), srvID, func([]string) []string { return before })
			return err
		}
		return nil
	})
}

// ---- mise à jour en deux temps ----

// PlanView : plan présenté à l'utilisateur (sans la liste complète des fichiers).
type PlanView struct {
	Name        string           `json:"name"`
	FromVersion string           `json:"fromVersion"`
	ToVersion   string           `json:"toVersion"`
	VersionID   string           `json:"versionId"`
	FromMC      string           `json:"fromMc"`
	ToMC        string           `json:"toMc"`
	FromLoader  string           `json:"fromLoader"`
	ToLoader    string           `json:"toLoader"`
	Add         int              `json:"add"`
	Replace     int              `json:"replace"`
	Remove      int              `json:"remove"`
	Keep        int              `json:"keep"`
	Kept        []string         `json:"kept"`
	Changes     []content.Change `json:"changes"`
}

func view(p *content.Plan) PlanView {
	return PlanView{Name: p.Target.Name, ToVersion: p.Target.VersionName, VersionID: p.Target.VersionID, ToMC: p.Target.MC,
		ToLoader: strings.TrimSpace(p.Target.Loader + " " + p.Target.LoaderVersion),
		Add:      p.Add, Replace: p.Replace, Remove: p.Remove, Keep: p.Keep, Kept: p.Kept, Changes: p.Changes}
}

// PrepareUpdate résout la version visée, télécharge tout dans le cache et calcule le plan, sans toucher au
// serveur (il peut tourner). Le plan est ensuite appliqué par ApplyUpdate.
func (s *Service) PrepareUpdate(srvID, version, by string) (tasks.Info, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return tasks.Info{}, err
	}
	if srv.Pack.ProjectID == "" {
		return tasks.Info{}, ErrNoPack
	}
	src, err := s.Source(srv.Pack.Source)
	if err != nil {
		return tasks.Info{}, err
	}
	return s.run.Submit(srvID, "pack.prepare", "Préparation de la mise à jour", by, func(ctx context.Context, t *tasks.T) error {
		t.Phase("Lecture de la nouvelle version")
		tg, err := src.ResolvePack(ctx, s.cas, srv.Pack.ProjectID, version)
		s.setMissing(ctx, srvID, version, err)
		if err != nil {
			return err
		}
		t.Phase("Téléchargement des fichiers")
		if err := s.cas.Prefetch(ctx, tg, t.Progress); err != nil {
			return err
		}
		if err := s.cas.Complete(ctx, tg); err != nil {
			return err
		}
		t.Phase("Comparaison")
		inst, err := s.installed(ctx, srvID, tg)
		if err != nil {
			return err
		}
		if cur, err := s.mgr.Server(srvID); err == nil {
			w := tg.Without(cur.Extras.RemovedMods)
			tg = &w
		}
		plan := content.Diff(s.mgr.ServerDir(srvID), inst, tg)
		s.mu.Lock()
		s.prepared[srvID] = plan
		s.mu.Unlock()
		v := view(plan)
		v.FromVersion, v.FromMC = srv.Pack.VersionName, srv.MCVersion
		v.FromLoader = strings.TrimSpace(srv.Pack.Loader + " " + srv.Pack.LoaderVersion)
		t.SetResult(v)
		return nil
	})
}

// Prepared : plan prêt à appliquer (nil sinon).
func (s *Service) Prepared(srvID string) *PlanView {
	s.mu.Lock()
	p := s.prepared[srvID]
	s.mu.Unlock()
	if p == nil {
		return nil
	}
	v := view(p)
	if srv, err := s.mgr.Server(srvID); err == nil {
		v.FromVersion, v.FromMC = srv.Pack.VersionName, srv.MCVersion
		v.FromLoader = strings.TrimSpace(srv.Pack.Loader + " " + srv.Pack.LoaderVersion)
	}
	return &v
}

func (s *Service) DiscardPlan(srvID string) {
	s.mu.Lock()
	delete(s.prepared, srvID)
	s.mu.Unlock()
}

// ApplyUpdate applique le plan préparé : arrêt, remplacement fichier par fichier (retour arrière complet en
// cas d'échec), redémarrage si le serveur tournait.
func (s *Service) ApplyUpdate(srvID, by string) (tasks.Info, error) {
	s.mu.Lock()
	plan := s.prepared[srvID]
	s.mu.Unlock()
	if plan == nil {
		return tasks.Info{}, ErrNoPlan
	}
	return s.run.Submit(srvID, "pack.update", "Mise à jour vers "+plan.Target.VersionName, by, func(ctx context.Context, t *tasks.T) error {
		tg := plan.Target
		// le cache a pu être nettoyé entre-temps : on revérifie (sans rien télécharger s'il est complet)
		if err := s.cas.Prefetch(ctx, &tg, t.Progress); err != nil {
			return err
		}
		if err := s.apply(ctx, t, srvID, &tg, false, "Mise à jour du modpack"); err != nil {
			return err
		}
		s.DiscardPlan(srvID)
		return nil
	})
}

// ---- mods ----

// Mod : un fichier du dossier des mods (ou des plugins).
type Mod struct {
	File      string `json:"file"` // nom du fichier, sans « .disabled »
	Name      string `json:"name"`
	Version   string `json:"version"`
	Enabled   bool   `json:"enabled"`
	Origin    string `json:"origin"` // pack, mod (ajouté par Craftarr), manual (déposé à la main)
	Source    string `json:"source,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	Size      int64  `json:"size"`
}

// Mods liste le dossier des mods tel qu'il est sur le disque, complété par ce que Craftarr y a posé.
func (s *Service) Mods(ctx context.Context, srvID string) (dir string, mods []Mod, err error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return "", nil, err
	}
	dir = content.ModDir(Loader(&srv))
	inst, err := s.st.InstalledFiles(ctx, srvID)
	if err != nil {
		return dir, nil, err
	}
	known := map[string]store.InstalledFile{}
	for _, f := range inst {
		known[f.Path] = f
	}
	ents, err := os.ReadDir(filepath.Join(s.mgr.ServerDir(srvID), dir))
	if errors.Is(err, os.ErrNotExist) {
		return dir, []Mod{}, nil
	}
	if err != nil {
		return dir, nil, err
	}
	mods = []Mod{}
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !(strings.HasSuffix(n, ".jar") || strings.HasSuffix(n, ".jar.disabled")) {
			continue
		}
		file := strings.TrimSuffix(n, ".disabled")
		m := Mod{File: file, Enabled: !strings.HasSuffix(n, ".disabled"), Origin: "manual", Name: strings.TrimSuffix(file, ".jar")}
		f, ok := known[dir+"/"+n]
		if ok {
			m.Origin, m.Source, m.ProjectID, m.Version = f.Origin, f.Source, f.ProjectID, f.Version
		}
		if fi, err := e.Info(); err == nil {
			m.Size = fi.Size()
			if f.Name == "" { // déposé à la main, ou livré avec les réglages du modpack : son jar dit ce que c'est
				var v string
				f.Name, v = s.jarName(filepath.Join(s.mgr.ServerDir(srvID), dir, n), Loader(&srv), fi)
				m.Version = firstNonEmpty(m.Version, v)
			}
		}
		m.Name = firstNonEmpty(f.Name, m.Name)
		mods = append(mods, m)
	}
	sort.Slice(mods, func(i, j int) bool { return strings.ToLower(mods[i].Name) < strings.ToLower(mods[j].Name) })
	return dir, mods, nil
}

// jarName : nom et version écrits dans un jar, retenus tant qu'il ne change pas.
func (s *Service) jarName(p, loader string, fi os.FileInfo) (name, version string) {
	key := fmt.Sprint(strings.TrimSuffix(p, ".disabled"), fi.Size(), fi.ModTime().UnixNano())
	s.nameMu.Lock()
	v, ok := s.jarNames[key]
	s.nameMu.Unlock()
	if !ok {
		v[0], v[1] = content.JarName(p, loader)
		s.nameMu.Lock()
		if len(s.jarNames) > 5000 {
			s.jarNames = nil
		}
		if s.jarNames == nil {
			s.jarNames = map[string][2]string{}
		}
		s.jarNames[key] = v
		s.nameMu.Unlock()
	}
	return v[0], v[1]
}

func (s *Service) modPath(srvID, file string) (dir, rel string, err error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return "", "", err
	}
	file = strings.TrimSuffix(file, ".disabled")
	if c, err := content.SafeRel(file); err != nil || c != file || strings.Contains(file, "/") || !strings.HasSuffix(file, ".jar") {
		return "", "", ErrBadFile
	}
	return s.mgr.ServerDir(srvID), content.ModDir(Loader(&srv)) + "/" + file, nil
}

// ModIcon : icône contenue dans le jar d'un mod du serveur.
func (s *Service) ModIcon(srvID, file string) ([]byte, string, error) {
	dir, rel, err := s.modPath(srvID, file)
	if err != nil {
		return nil, "", err
	}
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if _, err := os.Lstat(p); err != nil {
		p += ".disabled"
	}
	return content.JarIcon(p)
}

// SetEnabled active ou désactive un mod (renommage en .jar.disabled) ; effectif au prochain démarrage.
func (s *Service) SetEnabled(ctx context.Context, srvID, file string, on bool) error {
	dir, rel, err := s.modPath(srvID, file)
	if err != nil {
		return err
	}
	from, to := rel+".disabled", rel
	if !on {
		from, to = rel, rel+".disabled"
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(to))); err == nil {
		return nil // déjà dans l'état voulu
	}
	if err := os.Rename(filepath.Join(dir, filepath.FromSlash(from)), filepath.Join(dir, filepath.FromSlash(to))); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrBadFile
		}
		return err
	}
	return s.st.RenameInstalled(ctx, srvID, from, to)
}

// RemoveMod supprime un mod du serveur (le cache le garde : le remettre ne retélécharge rien).
func (s *Service) RemoveMod(ctx context.Context, srvID, file string) error {
	dir, rel, err := s.modPath(srvID, file)
	if err != nil {
		return err
	}
	removed := false
	for _, p := range []string{rel, rel + ".disabled"} {
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(p))); err == nil {
			removed = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if !removed {
		return ErrBadFile
	}
	inst, err := s.st.InstalledFiles(ctx, srvID)
	if err != nil {
		return err
	}
	for _, f := range inst {
		if f.Origin == "pack" && (f.Path == rel || f.Path == rel+".disabled") { // la prochaine mise à jour ne le remet pas
			k := content.ModKey(f.Source, f.ProjectID, f.Path)
			s.setRemoved(ctx, srvID, func(l []string) []string {
				if slices.Contains(l, k) {
					return l
				}
				return append(l, k)
			})
		}
	}
	return s.st.ReplaceInstalled(ctx, srvID, []string{rel, rel + ".disabled"}, nil)
}

// AddMod installe un mod (et ses dépendances requises) compatible avec le serveur. Le serveur n'est pas
// arrêté : le mod sera chargé au prochain démarrage. Une version déjà présente du même projet est remplacée.
func (s *Service) AddMod(srvID, source, project, version, by string) (tasks.Info, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return tasks.Info{}, err
	}
	loader := Loader(&srv)
	if loader == "" {
		return tasks.Info{}, ErrNoLoader
	}
	src, err := s.Source(source)
	if err != nil {
		return tasks.Info{}, err
	}
	return s.run.Submit(srvID, "mod.add", "Ajout d'un mod", by, func(ctx context.Context, t *tasks.T) error {
		t.Phase("Recherche de la version compatible")
		files, err := src.ResolveMod(ctx, project, version, srv.MCVersion, loader)
		if err != nil {
			return err
		}
		tg := &content.Target{Files: files}
		t.Phase("Téléchargement")
		if err := s.cas.Prefetch(ctx, tg, t.Progress); err != nil {
			return err
		}
		t.Phase("Installation")
		added, err := s.place(ctx, srvID, tg, project)
		if err != nil {
			return err
		}
		t.SetResult(map[string]any{"added": added})
		return nil
	})
}

// place pose des mods téléchargés. asked : projet demandé ; les autres sont ses dépendances, qui ne remplacent
// pas la version fournie par le modpack.
func (s *Service) place(ctx context.Context, srvID string, tg *content.Target, asked string) (added []string, err error) {
	dir := s.mgr.ServerDir(srvID)
	inst, err := s.st.InstalledFiles(ctx, srvID)
	if err != nil {
		return nil, err
	}
	byProject := map[string]store.InstalledFile{}
	for _, f := range inst {
		if f.ProjectID != "" {
			byProject[f.Source+"/"+f.ProjectID] = f
		}
	}
	var put []store.InstalledFile
	var remove, back []string
	for _, f := range tg.Files {
		old, had := byProject[f.Meta.Source+"/"+f.Meta.ProjectID]
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(old.Path))); had && err == nil { // sinon effacé à la main : reposé
			if old.Path != f.Path && old.Origin == "pack" && f.Meta.ProjectID != asked {
				continue
			}
			if old.SHA256 == f.SHA256 && strings.TrimSuffix(old.Path, ".disabled") == f.Path {
				continue
			}
		}
		if err := s.cas.Link(f.SHA256, filepath.Join(dir, filepath.FromSlash(f.Path))); err != nil {
			return nil, err
		}
		if had && old.Path != f.Path {
			os.Remove(filepath.Join(dir, filepath.FromSlash(old.Path)))
			remove = append(remove, old.Path)
		}
		origin := "mod"
		if had && old.Origin == "pack" {
			origin = "pack"
		}
		put = append(put, store.InstalledFile{Path: f.Path, SHA256: f.SHA256, Origin: origin, Source: f.Meta.Source, ProjectID: f.Meta.ProjectID,
			VersionID: f.Meta.VersionID, Name: f.Meta.Name, Version: f.Meta.Version})
		added = append(added, firstNonEmpty(f.Meta.Name, path.Base(f.Path)))
		back = append(back, content.ModKey(f.Meta.Source, f.Meta.ProjectID, f.Path))
	}
	if err := s.st.ReplaceInstalled(ctx, srvID, remove, put); err != nil {
		return nil, err
	}
	if srv, err := s.mgr.Server(srvID); err == nil && len(srv.Extras.RemovedMods) > 0 {
		// un mod du pack remis à la main n'est plus « retiré »
		s.setRemoved(ctx, srvID, func(l []string) []string {
			return slices.DeleteFunc(l, func(k string) bool { return slices.Contains(back, k) })
		})
	}
	return added, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// CacheStats : taille du cache, et place économisée par le partage de ses fichiers avec les serveurs.
func (s *Service) CacheStats(ctx context.Context) (files int, size, saved int64, err error) {
	if files, size, err = s.st.CacheStats(ctx); err != nil {
		return
	}
	saved, err = s.cas.Saved(ctx)
	return
}

// CleanCache efface du cache ce qui ne sert plus depuis trente jours.
func (s *Service) CleanCache(ctx context.Context) (int, int64, error) {
	s.Icons.Clean()
	return s.cas.GC(ctx, 30*24*time.Hour)
}

// PackMods : mods d'une version de modpack, sans l'installer. Les listes déjà lues sont gardées en mémoire.
func (s *Service) PackMods(ctx context.Context, source, project, version string) ([]content.PackMod, error) {
	src, err := s.Source(source)
	if err != nil {
		return nil, err
	}
	l, ok := src.(content.ModLister)
	if !ok {
		return nil, ErrNoModList
	}
	key := source + "/" + project + "/" + version
	s.listMu.Lock()
	mods, ok := s.lists[key]
	s.listMu.Unlock()
	if ok {
		return mods, nil
	}
	if mods, err = l.PackMods(ctx, project, version); err != nil {
		return nil, err
	}
	s.listMu.Lock()
	if s.lists == nil || len(s.lists) >= 40 {
		s.lists = map[string][]content.PackMod{}
	}
	s.lists[key] = mods
	s.listMu.Unlock()
	return mods, nil
}

// Versions : versions d'un projet compatibles avec le serveur (pour un mod) ou toutes (pour un pack).
func (s *Service) Versions(ctx context.Context, source, project, typ, mc, loader string) ([]content.ProjectVersion, error) {
	src, err := s.Source(source)
	if err != nil {
		return nil, err
	}
	vs, err := src.Versions(ctx, project, typ, mc, loader)
	if err != nil || loader == "" || typ != "modpack" {
		return vs, err
	}
	// Modrinth ignore le filtre de loader pour les modpacks : on ne garde que les versions du même loader
	out := vs[:0]
	for _, v := range vs {
		if len(v.Loaders) == 0 || slices.Contains(v.Loaders, loader) {
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *Service) Search(ctx context.Context, source string, q content.Query) ([]content.Hit, int, error) {
	src, err := s.Source(source)
	if err != nil {
		return nil, 0, err
	}
	hits, total, err := content.Find(ctx, src, q)
	s.Icons.Learn(hits)
	s.nameMu.Lock()
	if s.titles == nil || len(s.titles) > 5000 {
		s.titles = map[string]string{}
	}
	for _, h := range hits {
		s.titles[h.Source+":"+h.ID] = h.Title
	}
	s.nameMu.Unlock()
	return hits, total, err
}

// Title : nom d'un projet vu dans une recherche ou installé sur un serveur ; « source:projet » s'il n'est pas connu.
func (s *Service) Title(ctx context.Context, source, project string) string {
	key := source + ":" + project
	s.nameMu.Lock()
	t := s.titles[key]
	s.nameMu.Unlock()
	if t == "" {
		names, _ := s.st.ProjectNames(ctx)
		t = names[key]
	}
	return firstNonEmpty(t, key)
}

// Describe : message lisible pour une erreur de contenu.
func Describe(err error) string {
	var me *content.ErrManual
	switch {
	case errors.As(err, &me):
		return me.Error()
	case errors.Is(err, content.ErrNoKey):
		return content.ErrNoKey.Error()
	}
	return fmt.Sprint(err)
}
