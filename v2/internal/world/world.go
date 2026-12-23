// Package world : le monde d'un serveur (import d'un ZIP, téléchargement), ses profils d'installation (plusieurs
// modpacks ou mondes sur un même serveur, un seul actif) et sa prégénération avec Chunky.
package world

import (
	"archive/zip"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/backup"
	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/install"
	"github.com/craftarr/craftarr/v2/internal/level"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

var (
	ErrNoWorld   = errors.New("aucun monde Minecraft dans cette archive (level.dat introuvable)")
	ErrNotFound  = errors.New("profil introuvable")
	ErrBusy      = errors.New("une tâche est en cours sur ce serveur : réessayez quand elle sera finie")
	ErrBadName   = errors.New("nom de profil : 1 à 48 caractères, sur une ligne")
	ErrNoWorldOn = errors.New("ce serveur n'a pas encore de monde")
)

// MaxWorldBytes : taille décompressée maximale d'un monde importé.
const MaxWorldBytes = 64 << 30

// Commander : ce que la prégénération attend du gestionnaire de serveurs (remplacé dans les tests).
type Commander interface {
	Server(id string) (store.Server, error)
	ServerDir(id string) string
	Status(id string) (servers.Status, error)
	Command(id, actor, cmd string) (string, error)
	Query(id, cmd string) (string, error)
}

type Service struct {
	st   *store.Store
	mgr  *servers.Manager
	run  *tasks.Runner
	bk   *backup.Service
	inst *install.Service
	log  *slog.Logger
	data string

	// prégénération
	cmd       Commander
	addChunky func(srvID string) error
	pgMu      sync.Mutex
	pgBusy    map[string]bool
	pgTried   map[string]time.Time
	pgLive    map[string]PregenLive
	pgRun     map[string]int64   // dernier démarrage du serveur où une tâche a été vue en cours
	OnPregen  func(srvID string) // état de la prégénération modifié (affichage en direct) ; ne doit pas bloquer
	pgProps   map[string]int64   // démarrage (ms) en cours quand server.properties a été modifié

	sizeMu sync.Mutex
	sizes  map[string]sized
}

type sized struct {
	n  int64
	at time.Time
}

func New(st *store.Store, mgr *servers.Manager, run *tasks.Runner, bk *backup.Service, inst *install.Service, dataDir string, log *slog.Logger) *Service {
	s := &Service{st: st, mgr: mgr, run: run, bk: bk, inst: inst, data: dataDir, log: log, cmd: mgr,
		pgBusy: map[string]bool{}, pgTried: map[string]time.Time{}, pgProps: map[string]int64{}, sizes: map[string]sized{}}
	s.addChunky = func(srvID string) error {
		_, err := inst.AddMod(srvID, "modrinth", "chunky", "", "")
		return err
	}
	return s
}

// UploadDir : dossier des archives reçues avant traitement (sur le disque des données, pas en mémoire).
func (s *Service) UploadDir() string { return filepath.Join(s.data, "cache", "uploads") }

// ---- monde ----

// LevelName : dossier du monde principal.
func LevelName(dir string) string { return level.Name(dir) }

// worldDirs : le monde principal et ses dimensions séparées (format Bukkit/Paper).
func worldDirs(dir string) []string {
	l := LevelName(dir)
	return []string{l, l + "_nether", l + "_the_end"}
}

// worldRoot : dossier de l'archive qui contient le level.dat le moins profond (« » : à la racine).
func worldRoot(names []string) (string, bool) {
	best, found := "", false
	for _, n := range names {
		if path.Base(n) != "level.dat" || strings.HasPrefix(n, "__MACOSX/") {
			continue
		}
		d := path.Dir(n)
		if d == "." {
			d = ""
		}
		if !found || strings.Count(d, "/") < strings.Count(best, "/") || (d == "" && best != "") {
			best, found = d, true
		}
	}
	return best, found
}

// placeWorld : destination, dans le dossier d'import, d'un fichier de l'archive (world/, world_nether/,
// world_the_end/), ou ok = false s'il ne fait pas partie du monde.
func placeWorld(root string) func(rel string) (string, bool) {
	if root == "" {
		return func(rel string) (string, bool) {
			if strings.HasPrefix(rel, "__MACOSX/") {
				return "", false
			}
			return "world/" + rel, true
		}
	}
	parent, base := path.Dir(root), path.Base(root)
	prefix := ""
	if parent != "." {
		prefix = parent + "/"
	}
	return func(rel string) (string, bool) {
		for _, d := range []struct{ from, to string }{{base + "/", "world/"}, {base + "_nether/", "world_nether/"}, {base + "_the_end/", "world_the_end/"}} {
			if rest, ok := strings.CutPrefix(rel, prefix+d.from); ok {
				return d.to + rest, true
			}
		}
		return "", false
	}
}

// ImportWorld remplace le monde du serveur par celui de l'archive (ZIP du dossier du monde ou de son contenu ;
// les dimensions séparées _nether et _the_end voisines sont reprises). Une sauvegarde est faite avant.
// L'archive est supprimée à la fin, dans tous les cas.
func (s *Service) ImportWorld(srvID, zipPath, by string) (tasks.Info, error) {
	names, err := content.ZipNames(zipPath)
	if err != nil {
		os.Remove(zipPath)
		return tasks.Info{}, err
	}
	root, ok := worldRoot(names)
	if !ok {
		os.Remove(zipPath)
		return tasks.Info{}, ErrNoWorld
	}
	ti, err := s.run.Submit(srvID, "world.import", "Import d'un monde", by, func(ctx context.Context, t *tasks.T) error {
		defer os.Remove(zipPath)
		dir := s.mgr.ServerDir(srvID)
		stage := filepath.Join(filepath.Dir(dir), "world-import.tmp")
		os.RemoveAll(stage)
		if err := os.MkdirAll(stage, 0o755); err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		t.Phase("Extraction de l'archive")
		files, _, err := content.ExtractDir(ctx, zipPath, stage, MaxWorldBytes, placeWorld(root), t.Progress)
		if err != nil {
			return err
		}
		if files == 0 {
			return ErrNoWorld
		}
		t.Phase("Arrêt du serveur")
		wasUp, release, err := s.mgr.Hold(ctx, srvID, "Import d'un monde")
		if err != nil {
			return err
		}
		defer func() { release(wasUp) }()
		if s.bk != nil && s.bk.Available() {
			if _, err := os.Stat(filepath.Join(dir, LevelName(dir))); err == nil {
				if _, err := s.bk.Backup(ctx, t, srvID, backup.BeforeImport, "", by); err != nil {
					return fmt.Errorf("sauvegarde de sécurité impossible, le monde n'a pas été remplacé : %w", err)
				}
			}
		}
		t.Phase("Remplacement du monde")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := swapWorld(dir, stage); err != nil {
			return err
		}
		s.resetPregen(context.WithoutCancel(ctx), srvID)
		t.SetResult(map[string]any{"files": files})
		return nil
	})
	if err != nil {
		os.Remove(zipPath)
	}
	return ti, err
}

// swapWorld remplace les dossiers du monde (et ses dimensions séparées) par ceux du dossier d'import ;
// en cas d'échec, l'ancien monde est remis en place.
func swapWorld(dir, stage string) error {
	names := worldDirs(dir)
	staged := []string{"world", "world_nether", "world_the_end"}
	var moved []string
	undo := func() {
		for i := range names {
			os.RemoveAll(filepath.Join(dir, names[i]))
		}
		for _, n := range moved {
			os.Rename(filepath.Join(dir, n+".old"), filepath.Join(dir, n))
		}
	}
	for _, n := range names {
		p := filepath.Join(dir, n)
		os.RemoveAll(p + ".old")
		if _, err := os.Lstat(p); err == nil {
			if err := os.Rename(p, p+".old"); err != nil {
				undo()
				return err
			}
			moved = append(moved, n)
		}
	}
	for i, n := range staged {
		src := filepath.Join(stage, n)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := os.Rename(src, filepath.Join(dir, names[i])); err != nil {
			undo()
			return err
		}
	}
	for _, n := range moved {
		os.RemoveAll(filepath.Join(dir, n+".old"))
	}
	return nil
}

// WorldDirs : dossiers du monde présents sur le disque.
func (s *Service) WorldDirs(srvID string) []string {
	dir := s.mgr.ServerDir(srvID)
	var out []string
	for _, n := range worldDirs(dir) {
		if fi, err := os.Stat(filepath.Join(dir, n)); err == nil && fi.IsDir() {
			out = append(out, n)
		}
	}
	return out
}

// DownloadWorld écrit le monde en ZIP. Un serveur en marche suspend ses écritures le temps d'une copie
// locale (rapide) ; l'archive est produite ensuite depuis cette copie, à la vitesse du client.
func (s *Service) DownloadWorld(ctx context.Context, srvID string, w io.Writer) error {
	dir := s.mgr.ServerDir(srvID)
	dirs := s.WorldDirs(srvID)
	if len(dirs) == 0 {
		return ErrNoWorldOn
	}
	src := dir
	if st, err := s.mgr.Status(srvID); err == nil && st.State == servers.Running {
		tmp := filepath.Join(s.data, "cache", "world-download", store.NewID())
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		resume, err := s.mgr.PauseSaves(srvID, "téléchargement du monde")
		if err != nil {
			resume = func() {}
		} else {
			s.mgr.Command(srvID, "téléchargement du monde", "save-all flush")
		}
		defer resume()
		err = nil
		for _, d := range dirs {
			if _, _, err = copyTree(ctx, filepath.Join(dir, d), filepath.Join(tmp, d), nil); err != nil {
				break
			}
		}
		resume()
		if err != nil {
			return err
		}
		src = tmp
	}
	zw := zip.NewWriter(w)
	for _, d := range dirs {
		root := filepath.Join(src, d)
		err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !e.Type().IsRegular() {
				return nil
			}
			rel, _ := filepath.Rel(src, p)
			name := filepath.ToSlash(rel)
			if strings.HasSuffix(name, "session.lock") {
				return nil
			}
			info, err := e.Info()
			if err != nil {
				return err
			}
			h, _ := zip.FileInfoHeader(info)
			h.Name = name
			h.Method = zip.Deflate
			switch path.Ext(name) { // déjà compressés : stockés tels quels
			case ".mca", ".mcc", ".png", ".gz", ".zip", ".jar":
				h.Method = zip.Store
			}
			out, err := zw.CreateHeader(h)
			if err != nil {
				return err
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(out, bufio.NewReaderSize(f, 256<<10))
			return err
		})
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

// ---- copie et tailles ----

// copyTree copie src dans dst (créé). Les liens symboliques ne sont pas suivis ; les fichiers spéciaux sont
// ignorés.
func copyTree(ctx context.Context, src, dst string, progress func(done int64)) (files int, size int64, err error) {
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm()|0o200)
		if err != nil {
			return err
		}
		n, err := io.Copy(out, in)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		os.Chtimes(target, info.ModTime(), info.ModTime())
		files++
		size += n
		if progress != nil {
			progress(size)
		}
		return nil
	})
	return files, size, err
}

// DirSize : taille d'un dossier (liens non suivis), mise en cache une minute.
func (s *Service) DirSize(dir string) int64 {
	s.sizeMu.Lock()
	if c, ok := s.sizes[dir]; ok && time.Since(c.at) < time.Minute {
		s.sizeMu.Unlock()
		return c.n
	}
	s.sizeMu.Unlock()
	n := dirSize(dir)
	s.sizeMu.Lock()
	s.sizes[dir] = sized{n: n, at: time.Now()}
	s.sizeMu.Unlock()
	return n
}

// forgetSizes oublie les tailles mises en cache d'un serveur (après un changement de profil…).
func (s *Service) forgetSizes(srvID string) {
	s.sizeMu.Lock()
	defer s.sizeMu.Unlock()
	for k := range s.sizes {
		if strings.Contains(k, srvID) {
			delete(s.sizes, k)
		}
	}
}

func dirSize(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}
