package install

import (
	"archive/zip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

// ModUpdate : une version plus récente d'un mod présent sur le serveur.
type ModUpdate struct {
	File      string `json:"file"`
	Name      string `json:"name"`
	From      string `json:"from"`
	To        string `json:"to"`
	Source    string `json:"source"`
	ProjectID string `json:"projectId"`
	VersionID string `json:"versionId"`
}

// ModUpdates cherche les mises à jour des mods ajoutés par l'utilisateur, y compris ceux déposés à la main que
// Modrinth reconnaît à leur empreinte. Les mods du modpack suivent ses propres mises à jour.
func (s *Service) ModUpdates(ctx context.Context, srvID string) ([]ModUpdate, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return nil, err
	}
	loader := Loader(&srv)
	if loader == "" {
		return nil, ErrNoLoader
	}
	dir, mods, err := s.Mods(ctx, srvID)
	if err != nil {
		return nil, err
	}
	inst, err := s.st.InstalledFiles(ctx, srvID)
	if err != nil {
		return nil, err
	}
	version := map[string]string{}
	for _, f := range inst {
		version[strings.TrimSuffix(f.Path, ".disabled")] = f.VersionID
	}
	out := []ModUpdate{}
	hashes := []string{}
	byHash := map[string]Mod{}
	for _, m := range mods {
		if m.Origin == "pack" {
			continue
		}
		if m.Source == "curseforge" {
			vs, err := s.CurseForge.Versions(ctx, m.ProjectID, "mod", srv.MCVersion, loader)
			if err != nil {
				return nil, err
			}
			if len(vs) > 0 && vs[0].ID != version[dir+"/"+m.File] {
				out = append(out, ModUpdate{File: m.File, Name: m.Name, From: m.Version, To: vs[0].Name, Source: m.Source, ProjectID: m.ProjectID, VersionID: vs[0].ID})
			}
			continue
		}
		p := filepath.Join(s.mgr.ServerDir(srvID), dir, m.File)
		if !m.Enabled {
			p += ".disabled"
		}
		h, err := sha512File(p)
		if err != nil {
			continue
		}
		hashes = append(hashes, h)
		byHash[h] = m
	}
	found, err := s.Modrinth.Updates(ctx, hashes, srv.MCVersion, loader)
	if err != nil {
		return nil, err
	}
	for h, v := range found {
		m := byHash[h]
		out = append(out, ModUpdate{File: m.File, Name: m.Name, From: m.Version, To: v.Version, Source: v.Source, ProjectID: v.ProjectID, VersionID: v.VersionID})
	}
	slices.SortFunc(out, func(a, b ModUpdate) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// UpdateMods met à jour les mods désignés (tous ceux qui ont une mise à jour si files est vide). Un mod
// désactivé le reste.
func (s *Service) UpdateMods(srvID string, files []string, by string) (tasks.Info, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return tasks.Info{}, err
	}
	loader := Loader(&srv)
	if loader == "" {
		return tasks.Info{}, ErrNoLoader
	}
	return s.run.Submit(srvID, "mod.update", "Mise à jour des mods", by, func(ctx context.Context, t *tasks.T) error {
		t.Phase("Recherche des mises à jour")
		ups, err := s.ModUpdates(ctx, srvID)
		if err != nil {
			return err
		}
		done := []string{}
		for _, u := range ups {
			if len(files) > 0 && !slices.Contains(files, u.File) {
				continue
			}
			src, err := s.Source(u.Source)
			if err != nil {
				return err
			}
			t.Phase("Téléchargement de " + u.Name)
			list, err := src.ResolveMod(ctx, u.ProjectID, u.VersionID, srv.MCVersion, loader)
			if err != nil {
				return fmt.Errorf("%s : %w", u.Name, err)
			}
			tg := &content.Target{Files: list}
			if err := s.cas.Prefetch(ctx, tg, t.Progress); err != nil {
				return fmt.Errorf("%s : %w", u.Name, err)
			}
			dir, rel, err := s.modPath(srvID, u.File)
			if err != nil {
				return err
			}
			_, err = os.Stat(filepath.Join(dir, filepath.FromSlash(rel+".disabled")))
			off := err == nil
			if _, err := s.place(ctx, srvID, tg, u.ProjectID); err != nil {
				return err
			}
			for _, f := range tg.Files {
				if f.Meta.ProjectID != u.ProjectID {
					continue
				}
				if f.Path != rel { // jar déposé à la main (inconnu de la base) : l'ancien fichier ne doit pas rester à côté
					os.Remove(filepath.Join(dir, filepath.FromSlash(rel)))
				}
				if off {
					os.Remove(filepath.Join(dir, filepath.FromSlash(rel+".disabled")))
					if err := s.SetEnabled(ctx, srvID, filepath.Base(f.Path), false); err != nil {
						return err
					}
				}
			}
			done = append(done, u.Name)
		}
		t.SetResult(map[string]any{"updated": done})
		return nil
	})
}

func sha512File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// UploadMod dépose un jar envoyé par le navigateur dans le dossier des mods.
func (s *Service) UploadMod(ctx context.Context, srvID, name string, r io.Reader) error {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return err
	}
	if Loader(&srv) == "" {
		return ErrNoLoader
	}
	if strings.HasSuffix(name, ".disabled") {
		return ErrBadFile
	}
	dir, rel, err := s.modPath(srvID, name)
	if err != nil {
		return err
	}
	dst := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".craftarr-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, r)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	z, err := zip.OpenReader(tmp.Name())
	if err != nil {
		return fmt.Errorf("%w : ce n'est pas une archive JAR", ErrBadFile)
	}
	z.Close()
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	os.Remove(dst + ".disabled")
	return s.st.ReplaceInstalled(ctx, srvID, []string{rel, rel + ".disabled"}, nil) // remplacé : ce n'est plus le fichier de Craftarr
}

// MissingMod : dépendance absente, avec le projet Modrinth qui la fournit quand il est trouvé.
type MissingMod struct {
	content.Missing
	Project string `json:"project,omitempty"`
	Title   string `json:"title,omitempty"`
}

type ModCheck struct {
	Missing    []MissingMod `json:"missing"`
	ClientOnly []string     `json:"clientOnly" doc:"Fichiers faits pour le jeu seulement, inutiles sur un serveur"`
}

// CheckMods lit les jars activés et cherche les dépendances obligatoires absentes.
func (s *Service) CheckMods(ctx context.Context, srvID string) (*ModCheck, error) {
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return nil, err
	}
	out := &ModCheck{Missing: []MissingMod{}, ClientOnly: []string{}}
	loader := Loader(&srv)
	dir, mods, err := s.Mods(ctx, srvID)
	if err != nil || dir != "mods" { // les plugins Paper déclarent autrement leurs dépendances
		return out, err
	}
	jars := map[string]*content.JarInfo{}
	for _, m := range mods {
		if !m.Enabled {
			continue
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if j := content.ReadJar(filepath.Join(s.mgr.ServerDir(srvID), dir, m.File), loader); j != nil {
			jars[m.File] = j
			if j.ClientOnly {
				out.ClientOnly = append(out.ClientOnly, m.File)
			}
		}
	}
	missing := content.MissingDeps(jars)
	if len(missing) == 0 {
		return out, nil
	}
	inst, err := s.st.InstalledFiles(ctx, srvID)
	if err != nil {
		return nil, err
	}
	version := map[string]string{}
	for _, f := range inst {
		if f.Source == "modrinth" && f.VersionID != "" {
			version[path.Base(f.Path)] = f.VersionID
		}
	}
	out.Missing = make([]MissingMod, len(missing))
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i, d := range missing {
		out.Missing[i].Missing = d
		if i >= 20 {
			continue
		}
		var by []string
		for _, f := range d.Files {
			if v := version[f]; v != "" && len(by) < 10 {
				by = append(by, v)
			}
		}
		wg.Add(1)
		go func(mm *MissingMod) {
			defer wg.Done()
			if p := s.Modrinth.Provider(ctx, s.cas, mm.ID, by, srv.MCVersion, loader); p != nil {
				mm.Project, mm.Title = p.ProjectID, p.Name
			}
		}(&out.Missing[i])
	}
	wg.Wait()
	return out, nil
}

// ---- mises à jour automatiques du modpack ----

// AutoUpdate met à jour, quand personne ne joue, les modpacks des serveurs où c'est demandé. La version de
// Minecraft ne change jamais ainsi : ce choix reste à l'utilisateur.
func (s *Service) AutoUpdate(ctx context.Context) {
	next := map[string]time.Time{}
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		list, err := s.st.ListServers(ctx)
		if err != nil {
			continue
		}
		for _, sv := range list {
			if !sv.Extras.AutoUpdate || sv.Pack.VersionID == "" || time.Now().Before(next[sv.ID]) {
				continue
			}
			v, err := s.newerPack(ctx, sv)
			if err != nil {
				s.log.Warn("recherche d'une mise à jour du modpack", "serveur", sv.Name, "err", err)
				next[sv.ID] = time.Now().Add(time.Hour)
				continue
			}
			if v == "" {
				next[sv.ID] = time.Now().Add(6 * time.Hour)
				continue
			}
			st, err := s.mgr.Status(sv.ID)
			if err != nil || !idle(st) {
				continue // quelqu'un joue, ou le serveur est occupé : nouvel essai dans dix minutes
			}
			if _, err := s.InstallPack(sv.ID, sv.Pack.Source, sv.Pack.ProjectID, v, "", false); err != nil {
				s.log.Warn("mise à jour automatique du modpack", "serveur", sv.Name, "err", err)
			}
			next[sv.ID] = time.Now().Add(6 * time.Hour) // en cas d'échec, pas d'arrêt du serveur toutes les dix minutes
		}
	}
}

func idle(st servers.Status) bool {
	switch st.State {
	case servers.Stopped:
		return true
	case servers.Running:
		return st.Asleep || (st.Players != nil && st.Players.Online == 0)
	}
	return false
}

// newerPack : version stable plus récente du modpack, pour la même version de Minecraft (vide s'il n'y en a pas).
func (s *Service) newerPack(ctx context.Context, sv *store.Server) (string, error) {
	vs, err := s.Versions(ctx, sv.Pack.Source, sv.Pack.ProjectID, "modpack", "", sv.Pack.Loader)
	if err != nil {
		return "", err
	}
	for _, v := range vs { // de la plus récente à la plus ancienne
		if v.ID == sv.Pack.VersionID {
			return "", nil
		}
		if (v.Channel == "" || v.Channel == "release") && (len(v.MC) == 0 || slices.Contains(v.MC, sv.MCVersion)) {
			return v.ID, nil
		}
	}
	return "", errors.New("version installée introuvable dans la liste publiée")
}
