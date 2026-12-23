package world

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

// Un profil est une installation complète mise de côté (fichiers du serveur, mods, monde) avec l'état de
// Craftarr qui la décrit (type, version de Minecraft, modpack, fichiers suivis). Changer de profil échange
// deux dossiers par renommage : rapide quelle que soit la taille, et réversible.

const ActiveID = "active"

// unnamed : nom donné à une installation sans nom quand elle est rangée.
const unnamed = "Installation précédente"

// ProfileView : un profil tel que présenté (l'installation active a l'identifiant « active »).
type ProfileView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	MCVersion  string `json:"mcVersion"`
	PackName   string `json:"packName,omitempty"`
	PackVer    string `json:"packVersion,omitempty"`
	Loader     string `json:"loader,omitempty"`
	Size       int64  `json:"size" doc:"Taille sur le disque (mise à jour toutes les minutes)"`
	Mods       int    `json:"mods" doc:"Fichiers suivis par Craftarr (mods du modpack, mods ajoutés)"`
	Active     bool   `json:"active"`
	CreatedAt  int64  `json:"createdAt,omitempty"`
	LastUsedAt int64  `json:"lastUsedAt,omitempty"`
}

func (s *Service) profilesDir(srvID string) string {
	return filepath.Join(filepath.Dir(s.mgr.ServerDir(srvID)), "profiles")
}

func (s *Service) profileDir(srvID, id string) string { return filepath.Join(s.profilesDir(srvID), id) }

func cleanName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || utf8.RuneCountInString(n) > 48 || strings.ContainsAny(n, "\r\n\x00") {
		return "", ErrBadName
	}
	return n, nil
}

func (s *Service) busy(srvID string) bool {
	for _, a := range s.run.Active() {
		if a.ServerID == srvID {
			return true
		}
	}
	return false
}

// Profiles : l'installation active puis les profils rangés, du plus récemment utilisé au plus ancien.
func (s *Service) Profiles(ctx context.Context, srvID string) ([]ProfileView, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return nil, err
	}
	inst, err := s.st.InstalledFiles(ctx, srvID)
	if err != nil {
		return nil, err
	}
	out := []ProfileView{{ID: ActiveID, Name: srv.ProfileName, Kind: srv.Kind, MCVersion: srv.MCVersion, PackName: srv.Pack.Name,
		PackVer: srv.Pack.VersionName, Loader: srv.Pack.Loader, Size: s.DirSize(s.mgr.ServerDir(srvID)), Mods: len(inst), Active: true}}
	list, err := s.st.Profiles(ctx, srvID)
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		out = append(out, ProfileView{ID: p.ID, Name: p.Name, Kind: p.Kind, MCVersion: p.MCVersion, PackName: p.Pack.Name, PackVer: p.Pack.VersionName,
			Loader: p.Pack.Loader, Size: s.DirSize(s.profileDir(srvID, p.ID)), Mods: len(p.Installed), CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt})
	}
	return out, nil
}

// SaveProfile range une copie de l'installation active sous un nom ; l'installation active ne change pas.
// Le serveur est arrêté le temps de la copie (monde cohérent), puis relancé s'il tournait.
func (s *Service) SaveProfile(srvID, name, by string) (tasks.Info, error) {
	name, err := cleanName(name)
	if err != nil {
		return tasks.Info{}, err
	}
	return s.run.Submit(srvID, "profile.save", "Copie de l'installation en profil", by, func(ctx context.Context, t *tasks.T) error {
		dir := s.mgr.ServerDir(srvID)
		if _, err := os.Stat(dir); err != nil {
			return errors.New("ce serveur n'a encore aucun fichier")
		}
		t.Phase("Arrêt du serveur")
		wasUp, release, err := s.mgr.Hold(ctx, srvID, "Copie de l'installation")
		if err != nil {
			return err
		}
		defer func() { release(wasUp) }()
		srv, err := s.mgr.Server(srvID)
		if err != nil {
			return err
		}
		inst, err := s.st.InstalledFiles(ctx, srvID)
		if err != nil {
			return err
		}
		t.Phase("Copie des fichiers")
		total := s.DirSize(dir)
		id := store.NewID()
		dst := s.profileDir(srvID, id)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if _, _, err := copyTree(ctx, dir, dst, func(done int64) { t.Progress(done, max(total, done)) }); err != nil {
			os.RemoveAll(dst)
			return err
		}
		now := store.Now()
		p := &store.Profile{ID: id, ServerID: srvID, Name: name, Kind: srv.Kind, MCVersion: srv.MCVersion, Pack: srv.Pack, Installed: inst,
			CreatedAt: now, LastUsedAt: now}
		if err := s.st.InsertProfile(ctx, p); err != nil {
			os.RemoveAll(dst)
			return err
		}
		t.SetResult(map[string]string{"profile": id})
		return nil
	})
}

// archive : profil décrivant l'installation active, avant qu'elle soit rangée.
func (s *Service) archive(ctx context.Context, srv store.Server) (*store.Profile, error) {
	inst, err := s.st.InstalledFiles(ctx, srv.ID)
	if err != nil {
		return nil, err
	}
	name := srv.ProfileName
	if name == "" {
		name = unnamed
		if srv.Pack.Name != "" {
			name = srv.Pack.Name
			if srv.Pack.VersionName != "" {
				name += " " + srv.Pack.VersionName
			}
		} else if srv.MCVersion != "" {
			name = servers.KindLabel(srv.Kind) + " " + srv.MCVersion
		}
		if utf8.RuneCountInString(name) > 48 {
			name = string([]rune(name)[:48])
		}
	}
	now := store.Now()
	return &store.Profile{ID: store.NewID(), ServerID: srv.ID, Name: name, Kind: srv.Kind, MCVersion: srv.MCVersion, Pack: srv.Pack,
		Installed: inst, CreatedAt: now, LastUsedAt: now}, nil
}

// SwitchProfile active un profil rangé ; l'installation active devient un profil. Le serveur est relancé
// s'il tournait.
func (s *Service) SwitchProfile(srvID, profileID, by string) (tasks.Info, error) {
	p, err := s.st.Profile(context.Background(), srvID, profileID)
	if err != nil {
		return tasks.Info{}, ErrNotFound
	}
	return s.run.Submit(srvID, "profile.switch", "Changement de profil : "+p.Name, by, func(ctx context.Context, t *tasks.T) error {
		src := s.profileDir(srvID, p.ID)
		if _, err := os.Stat(src); err != nil {
			return fmt.Errorf("dossier du profil introuvable : %w", err)
		}
		t.Phase("Arrêt du serveur")
		wasUp, release, err := s.mgr.Hold(ctx, srvID, "Changement de profil")
		if err != nil {
			return err
		}
		defer func() { release(wasUp) }()
		srv, err := s.mgr.Server(srvID)
		if err != nil {
			return err
		}
		arch, err := s.archive(ctx, srv)
		if err != nil {
			return err
		}
		t.Phase("Échange des installations")
		done, err := s.markSwap(srvID, arch.ID, p.ID)
		if err != nil {
			return err
		}
		defer done()
		dir := s.mgr.ServerDir(srvID)
		adir := s.profileDir(srvID, arch.ID)
		hadDir := false
		if _, err := os.Stat(dir); err == nil {
			if err := os.Rename(dir, adir); err != nil {
				return err
			}
			hadDir = true
		}
		if err := os.Rename(src, dir); err != nil {
			if hadDir {
				os.Rename(adir, dir)
			}
			return err
		}
		next := srv
		next.Kind, next.MCVersion, next.Pack, next.ProfileName = p.Kind, p.MCVersion, p.Pack, p.Name
		if p.Name == unnamed {
			next.ProfileName = "" // nom donné au rangement : l'installation redevient « actuelle »
		}
		var archived *store.Profile
		if hadDir {
			archived = arch
		}
		if err := s.st.SwapProfile(ctx, &next, p.ID, archived, p.Installed); err != nil {
			os.Rename(dir, src)
			if hadDir {
				os.Rename(adir, dir)
			}
			return err
		}
		if err := s.mgr.Reconfigure(ctx, srvID, func(sv *store.Server) {
			sv.Kind, sv.MCVersion, sv.Pack, sv.ProfileName = next.Kind, next.MCVersion, next.Pack, next.ProfileName
		}); err != nil {
			return err
		}
		s.forgetSizes(srvID)
		s.resetPregen(context.WithoutCancel(ctx), srvID)
		return nil
	})
}

// NewSpec : installation à créer dans un nouveau profil (serveur sans modpack, ou modpack à installer).
type NewSpec struct {
	Kind      string // vanilla, paper, purpur, fabric, forge, neoforge, modpack
	MCVersion string
	Source    string // modpack : modrinth ou curseforge
	Project   string
	Version   string
}

// NewProfile range l'installation active et en commence une nouvelle, vide (monde neuf compris). Un modpack
// est ensuite installé par une seconde tâche ; s'il échoue, le profil précédent peut être réactivé.
func (s *Service) NewProfile(srvID, name string, spec NewSpec, by string) (tasks.Info, error) {
	name, err := cleanName(name)
	if err != nil {
		return tasks.Info{}, err
	}
	switch spec.Kind {
	case "vanilla", "paper", "purpur", "fabric", "forge", "neoforge":
	case "modpack":
		if spec.Source == "" || spec.Project == "" {
			return tasks.Info{}, errors.New("modpack à installer manquant")
		}
		if _, err := s.inst.Source(spec.Source); err != nil {
			return tasks.Info{}, err
		}
	default:
		return tasks.Info{}, errors.New("type d'installation inconnu")
	}
	return s.run.Submit(srvID, "profile.new", "Nouveau profil : "+name, by, func(ctx context.Context, t *tasks.T) error {
		if spec.Kind == "modpack" { // vérifié avant de ranger l'installation active
			t.Phase("Recherche de la version")
			v, err := s.inst.PackVersion(ctx, spec.Source, spec.Project, spec.Version)
			if err != nil {
				return err
			}
			spec.Version = v
		}
		t.Phase("Arrêt du serveur")
		wasUp, release, err := s.mgr.Hold(ctx, srvID, "Nouveau profil")
		if err != nil {
			return err
		}
		restart := wasUp
		defer func() { release(restart) }()
		srv, err := s.mgr.Server(srvID)
		if err != nil {
			return err
		}
		arch, err := s.archive(ctx, srv)
		if err != nil {
			return err
		}
		t.Phase("Rangement de l'installation actuelle")
		dir := s.mgr.ServerDir(srvID)
		adir := s.profileDir(srvID, arch.ID)
		if err := os.MkdirAll(filepath.Dir(adir), 0o755); err != nil {
			return err
		}
		done, err := s.markSwap(srvID, arch.ID, "")
		if err != nil {
			return err
		}
		defer done()
		hadDir := false
		if _, err := os.Stat(dir); err == nil {
			if err := os.Rename(dir, adir); err != nil {
				return err
			}
			hadDir = true
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			if hadDir {
				os.Rename(adir, dir)
			}
			return err
		}
		next := srv
		next.Kind, next.MCVersion, next.Pack, next.ProfileName = spec.Kind, spec.MCVersion, store.Pack{}, name
		var archived *store.Profile
		if hadDir {
			archived = arch
		}
		if err := s.st.SwapProfile(ctx, &next, "", archived, nil); err != nil {
			os.RemoveAll(dir)
			if hadDir {
				os.Rename(adir, dir)
			}
			return err
		}
		if err := s.mgr.Reconfigure(ctx, srvID, func(sv *store.Server) {
			sv.Kind, sv.MCVersion, sv.Pack, sv.ProfileName = next.Kind, next.MCVersion, next.Pack, next.ProfileName
		}); err != nil {
			return err
		}
		s.forgetSizes(srvID)
		s.resetPregen(context.WithoutCancel(ctx), srvID)
		if spec.Kind == "modpack" {
			// installé par sa propre tâche, qui suit celle-ci ; il relance le serveur s'il tournait
			restart = false
			if _, err := s.inst.InstallPack(srvID, spec.Source, spec.Project, spec.Version, by, wasUp); err != nil {
				return fmt.Errorf("profil créé, mais l'installation du modpack n'a pas pu commencer : %w", err)
			}
		}
		return nil
	})
}

// RenameProfile renomme un profil rangé, ou l'installation active (id « active »).
func (s *Service) RenameProfile(ctx context.Context, srvID, id, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	if id == ActiveID {
		if err := s.st.SetProfileName(ctx, srvID, name); err != nil {
			return err
		}
		s.mgr.Touch(srvID, func(sv *store.Server) { sv.ProfileName = name })
		return nil
	}
	if err := s.st.RenameProfile(ctx, srvID, id, name); err != nil {
		return ErrNotFound
	}
	return nil
}

// DeleteProfile supprime un profil rangé et ses fichiers (définitif).
func (s *Service) DeleteProfile(ctx context.Context, srvID, id string) error {
	if id == ActiveID {
		return errors.New("l'installation active ne peut pas être supprimée")
	}
	if _, err := s.st.Profile(ctx, srvID, id); err != nil {
		return ErrNotFound
	}
	if s.busy(srvID) {
		return ErrBusy
	}
	// le dossier est d'abord renommé : une suppression interrompue ne laisse pas de profil à moitié vidé
	dir := s.profileDir(srvID, id)
	trash := dir + ".deleting"
	if err := os.Rename(dir, trash); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := s.st.DeleteProfile(ctx, srvID, id); err != nil {
		os.Rename(trash, dir)
		return err
	}
	s.forgetSizes(srvID)
	go os.RemoveAll(trash)
	return nil
}
