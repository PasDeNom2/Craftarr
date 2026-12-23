package content

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/craftarr/craftarr/v2/internal/store"
)

// Journal d'une installation : écrit sur le disque avant le premier changement de fichier, effacé quand tout
// est enregistré en base. S'il est encore là (échec, coupure de courant), Recover remet les fichiers comme
// avant et rend l'état à remettre en base.

type Journal struct {
	Dir       string                `json:"dir"`       // dossier du serveur
	Moved     []string              `json:"moved"`     // fichiers qui existaient et sont remplacés ou retirés
	Created   []string              `json:"created"`   // fichiers qui n'existaient pas
	Installed []store.InstalledFile `json:"installed"` // fichiers suivis avant l'installation
	Server    store.Server          `json:"server"`    // configuration avant l'installation
}

func journalPath(rollbackDir string) string { return rollbackDir + ".json" }

// Begin écrit le journal du plan.
func (p *Plan) Begin(dir, rollbackDir string, installed []store.InstalledFile, srv store.Server) error {
	j := Journal{Dir: dir, Installed: installed, Server: srv}
	seen := map[string]bool{}
	for _, rel := range append(append([]string{}, p.Del...), p.Write...) {
		if seen[rel] {
			continue
		}
		seen[rel] = true
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel))); err == nil {
			j.Moved = append(j.Moved, rel)
		} else {
			j.Created = append(j.Created, rel)
		}
	}
	// ce qui reste d'une installation précédente ne doit pas être pris pour une sauvegarde de celle-ci
	if err := os.RemoveAll(rollbackDir); err != nil {
		return err
	}
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	tmp := journalPath(rollbackDir) + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, journalPath(rollbackDir))
}

// Commit : l'installation est enregistrée, le journal n'a plus d'utilité (les anciens fichiers restent dans
// rollbackDir jusqu'à la prochaine).
func Commit(rollbackDir string) error { return os.Remove(journalPath(rollbackDir)) }

// Recover annule l'installation interrompue, s'il y en a une. Le journal n'est pas effacé : c'est à l'appelant
// de le faire (Commit) une fois la base remise en accord.
func Recover(rollbackDir string) (*Journal, error) {
	b, err := os.ReadFile(journalPath(rollbackDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j Journal
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, err
	}
	var first error
	for _, rel := range j.Created {
		if err := os.Remove(filepath.Join(j.Dir, filepath.FromSlash(rel))); err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = err
		}
	}
	for _, rel := range j.Moved {
		saved := filepath.Join(rollbackDir, filepath.FromSlash(rel))
		if _, err := os.Lstat(saved); err != nil {
			continue // pas encore déplacé au moment de l'interruption : toujours en place
		}
		dst := filepath.Join(j.Dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(dst), 0o755)
		if err := os.Rename(saved, dst); err != nil && first == nil {
			first = err
		}
	}
	return &j, first
}
