package install

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/diag"
	"github.com/craftarr/craftarr/v2/internal/level"
)

// Le service d'installation est le « docteur » du superviseur (servers.Doctor) : il sait à quel fichier correspond un
// mod désigné par la console, et s'il peut être désactivé.

// enabledJars lit les mods activés d'un serveur, par nom de fichier.
func (s *Service) enabledJars(srvID string) (dir string, jars map[string]*content.JarInfo) {
	jars = map[string]*content.JarInfo{}
	srv, err := s.mgr.Server(srvID)
	if err != nil {
		return "", jars
	}
	loader := Loader(&srv)
	dir = filepath.Join(s.mgr.ServerDir(srvID), content.ModDir(loader))
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jar") {
			continue
		}
		if j := content.ReadJar(filepath.Join(dir, e.Name()), loader); j != nil {
			jars[e.Name()] = j
		} else {
			jars[e.Name()] = &content.JarInfo{}
		}
	}
	return dir, jars
}

// Identify complète nom et fichier des mods désignés par la console ; inchangés s'ils ne se trouvent pas.
func (s *Service) Identify(srvID string, mods []diag.ModRef) []diag.ModRef {
	out := slices.Clone(mods)
	if !slices.ContainsFunc(out, func(m diag.ModRef) bool { return m.Name == "" || m.File == "" }) {
		return out
	}
	dir, jars := s.enabledJars(srvID)
	for i := range out {
		identify(&out[i], dir, jars)
	}
	return out
}

func identify(m *diag.ModRef, dir string, jars map[string]*content.JarInfo) {
	if diag.Platform(m.ID) != "" { // le jeu ou le loader, pas un mod
		return
	}
	if jars[m.File] == nil {
		m.File = ""
		best := 0
		for f, j := range jars {
			score := 0
			switch {
			case m.ID != "" && len(j.IDs) > 0 && content.SameID(j.IDs[0], m.ID):
				score = 2
			case m.ID != "" && j.Provides(m.ID): // mod contenu dans un autre
				score = 1
			case m.ID == "" && m.Class != "" && hasClass(filepath.Join(dir, f), m.Class):
				score = 1
			}
			if score > best || (score == best && score > 0 && f < m.File) {
				m.File, best = f, score
			}
		}
	}
	if j := jars[m.File]; j != nil && (m.Name == "" || m.ID == "") {
		if m.Name == "" && !strings.HasPrefix(j.Name, "${") {
			m.Name = j.Name
		}
		if m.ID == "" && len(j.IDs) > 0 {
			m.ID = j.IDs[0]
		}
	}
}

func hasClass(file, class string) bool {
	z, err := zip.OpenReader(file)
	if err != nil {
		return false
	}
	defer z.Close()
	return slices.ContainsFunc(z.File, func(f *zip.File) bool { return f.Name == class+".class" })
}

// Removable : parmi ces mods, ceux qui peuvent être désactivés : aucun autre mod n'en a besoin, et le monde n'en
// contient ni blocs ni objets.
func (s *Service) Removable(srvID string, mods []diag.ModRef) []diag.ModRef {
	dir, jars := s.enabledJars(srvID)
	root := s.mgr.ServerDir(srvID)
	_, err := os.Stat(filepath.Join(root, level.Name(root), "level.dat"))
	return removable(mods, jars, func(f string) bool { return err == nil && addsContent(filepath.Join(dir, f)) })
}

func removable(mods []diag.ModRef, jars map[string]*content.JarInfo, inWorld func(file string) bool) []diag.ModRef {
	var out []diag.ModRef
	for _, m := range mods {
		if jars[m.File] != nil && !inWorld(m.File) && !slices.ContainsFunc(out, func(x diag.ModRef) bool { return x.File == m.File }) {
			out = append(out, m)
		}
	}
	before := map[string]bool{}
	for _, d := range content.MissingDeps(jars) {
		before[d.ID] = true
	}
	for len(out) > 0 {
		left := map[string]*content.JarInfo{}
		for f, j := range jars {
			if !slices.ContainsFunc(out, func(m diag.ModRef) bool { return m.File == f }) {
				left[f] = j
			}
		}
		n := len(out)
		for _, d := range content.MissingDeps(left) {
			if !before[d.ID] {
				out = slices.DeleteFunc(out, func(m diag.ModRef) bool { return jars[m.File].Provides(d.ID) })
			}
		}
		if len(out) == n {
			break
		}
	}
	return out
}

var contentRe = regexp.MustCompile(`^assets/[^/]+/(blockstates|models/item|items)/.+\.json$`)

// addsContent : le mod ajoute des blocs ou des objets. Sans lui, ils disparaîtraient du monde.
func addsContent(file string) bool {
	z, err := zip.OpenReader(file)
	if err != nil {
		return true
	}
	defer z.Close()
	return slices.ContainsFunc(z.File, func(f *zip.File) bool { return contentRe.MatchString(f.Name) })
}

// KnowsClass : la version de Minecraft du serveur a-t-elle cette classe (« net/minecraft/class_310 ») ? La table des noms
// que Fabric installe avec le serveur couvre tout le jeu, client compris ; ok est faux si elle n'est pas là.
func (s *Service) KnowsClass(srvID, class string) (known, ok bool) {
	srv, err := s.mgr.Server(srvID)
	if err != nil || srv.MCVersion == "" {
		return false, false
	}
	return knowsClass(s.mgr.ServerDir(srvID), srv.MCVersion, class)
}

func knowsClass(dir, mc, class string) (known, ok bool) {
	b, err := content.ReadZipFile(filepath.Join(dir, "libraries", "net", "fabricmc", "intermediary", mc, "intermediary-"+mc+".jar"), "mappings/mappings.tiny")
	return bytes.Contains(b, []byte("\t"+class+"\n")), err == nil
}

// Disable désactive des mods d'un serveur réservé par le superviseur ; renvoie ceux qui l'ont été.
func (s *Service) Disable(ctx context.Context, srvID string, mods []diag.ModRef) (done []diag.ModRef) {
	for _, m := range mods {
		if err := s.SetEnabled(ctx, srvID, m.File, false); err != nil {
			s.log.Warn("désactivation d'un mod", "serveur", srvID, "mod", m.File, "err", err)
			continue
		}
		done = append(done, m)
	}
	return done
}
