// Package files : fichiers d'un serveur, confinés à son dossier par os.Root (aucun chemin ni lien
// symbolique ne peut en sortir). Chaque écriture d'un fichier texte en garde une copie (historique).
package files

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrBadPath  = errors.New("chemin invalide")
	ErrNotText  = errors.New("fichier binaire ou trop grand pour l'éditeur")
	ErrConflict = errors.New("le fichier a changé depuis son ouverture : rechargez-le")
	ErrExists   = errors.New("un fichier porte déjà ce nom")
	ErrIsDir    = errors.New("c'est un dossier")
	ErrNotFound = errors.New("fichier introuvable")
	ErrBadNBT   = errors.New("SNBT invalide")
)

const (
	MaxText     = 2 << 20 // taille maximale éditable
	keepHistory = 20
)

type Entry struct {
	Name     string `json:"name"`
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

type Text struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

type FileVersion struct {
	ID   string `json:"id"`
	At   int64  `json:"at"`
	Size int64  `json:"size"`
}

// FS : dossier d'un serveur (dir) et son historique (hist), hors du dossier servi.
type FS struct{ dir, hist string }

func New(dir, hist string) *FS { return &FS{dir: dir, hist: hist} }

// Clean normalise un chemin relatif (« / » = racine) ; refuse « .. », les chemins absolus et les octets nuls.
func Clean(p string) (string, error) {
	p = strings.ReplaceAll(p, `\`, "/")
	if strings.ContainsRune(p, 0) || len(p) > 1024 {
		return "", ErrBadPath
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", ErrBadPath
		}
	}
	c := strings.TrimPrefix(path.Clean("/"+p), "/")
	if c == "" {
		c = "."
	}
	return c, nil
}

// Fichiers qui contiennent le mot de passe RCON (écrits par l'image itzg) ou propres à Craftarr :
// invisibles et intouchables depuis l'API. Le mot de passe RCON donne toutes les commandes du serveur.
var hiddenNames = []string{".rcon-cli.env", ".rcon-cli.yaml"}

func hidden(c string) bool {
	return (!strings.Contains(c, "/") && slices.Contains(hiddenNames, c)) || strings.HasSuffix(c, ".craftarr-tmp")
}

// clean : Clean, plus refus des fichiers cachés et de la racine.
func clean(p string) (string, error) {
	c, err := Clean(p)
	if err != nil || c == "." {
		return "", ErrBadPath
	}
	if hidden(c) {
		return "", ErrNotFound
	}
	return c, nil
}

const propsFile, mask = "server.properties", "********"

var rconLine = regexp.MustCompile(`(?m)^(\s*rcon\.password\s*[=:]).*$`)

// masked : server.properties sans le mot de passe RCON.
func masked(c string, b []byte) []byte {
	if c != propsFile {
		return b
	}
	return rconLine.ReplaceAll(b, []byte("${1}"+mask))
}

// unmasked remet le mot de passe d'origine à la place du masque (enregistrement depuis l'éditeur).
func unmasked(c string, content, old []byte) []byte {
	if c != propsFile {
		return content
	}
	orig := rconLine.Find(old)
	return rconLine.ReplaceAllFunc(content, func(line []byte) []byte {
		if strings.HasSuffix(strings.TrimSpace(string(line)), mask) && orig != nil {
			return orig
		}
		return line
	})
}

func (f *FS) root() (*os.Root, error) {
	if err := os.MkdirAll(f.dir, 0o755); err != nil {
		return nil, err
	}
	return os.OpenRoot(f.dir)
}

func notFound(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	if strings.Contains(err.Error(), "path escapes") {
		return ErrBadPath
	}
	return err
}

// List : contenu d'un dossier, dossiers d'abord.
func (f *FS) List(p string) ([]Entry, error) {
	c, err := Clean(p)
	if err != nil {
		return nil, err
	}
	r, err := f.root()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	d, err := r.Open(c)
	if err != nil {
		return nil, notFound(err)
	}
	defer d.Close()
	des, err := d.ReadDir(-1)
	if err != nil {
		return nil, ErrNotFound
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		if hidden(path.Join(c, de.Name())) {
			continue
		}
		e := Entry{Name: de.Name(), Dir: de.IsDir()}
		if fi, err := de.Info(); err == nil {
			e.Size, e.Modified = fi.Size(), fi.ModTime().UnixMilli()
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// Read : fichier texte (UTF-8, sans octet nul, 2 Mio au plus).
func (f *FS) Read(p string) (*Text, error) {
	c, err := clean(p)
	if err != nil {
		return nil, err
	}
	r, err := f.root()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	fi, err := r.Stat(c)
	if err != nil {
		return nil, notFound(err)
	}
	if fi.IsDir() {
		return nil, ErrIsDir
	}
	if fi.Size() > MaxText {
		return nil, ErrNotText
	}
	b, err := r.ReadFile(c)
	if err != nil {
		return nil, notFound(err)
	}
	if !IsNBT(c) && (!utf8.Valid(b) || slices.Contains(b, 0)) {
		return nil, ErrNotText
	}
	if b, err = textOf(c, b); err != nil {
		return nil, err
	}
	return &Text{Path: c, Content: string(b), SHA256: sum(b), Size: int64(len(b))}, nil
}

// Write enregistre un fichier texte. base : empreinte lue à l'ouverture (vide = nouveau fichier) ; si le
// fichier a changé entre-temps, rien n'est écrit. L'ancienne version rejoint l'historique.
func (f *FS) Write(p, content, base string) (*Text, error) {
	c, err := clean(p)
	if err != nil {
		return nil, err
	}
	if len(content) > MaxText {
		return nil, ErrNotText
	}
	r, err := f.root()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	old, err := r.ReadFile(c)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if base != "" {
			return nil, ErrConflict
		}
	case err != nil:
		return nil, notFound(err)
	default:
		shown, err := textOf(c, old)
		if err != nil {
			return nil, err
		}
		if sum(shown) != base { // l'empreinte lue par l'éditeur est celle du texte affiché (secrets masqués)
			return nil, ErrConflict
		}
	}
	raw, err := bytesOf(c, content, old)
	if err != nil {
		return nil, err
	}
	if old != nil {
		if err := f.keep(c, old); err != nil {
			return nil, err
		}
	}
	if IsNBT(c) { // forme relue : l'empreinte rendue doit être celle de la prochaine lecture
		t, err := textOf(c, raw)
		if err != nil {
			return nil, err
		}
		content = string(t)
	}
	if dir := path.Dir(c); dir != "." {
		if err := r.MkdirAll(dir, 0o755); err != nil {
			return nil, notFound(err)
		}
	}
	tmp := c + ".craftarr-tmp"
	if err := r.WriteFile(tmp, raw, 0o644); err != nil {
		return nil, notFound(err)
	}
	if err := r.Rename(tmp, c); err != nil {
		r.Remove(tmp)
		return nil, err
	}
	return &Text{Path: c, Content: content, SHA256: sum([]byte(content)), Size: int64(len(content))}, nil
}

// ---- historique : hist/<chemin encodé>/<horodatage> ----

func histKey(c string) string { return strings.ReplaceAll(c, "/", "~") }

func (f *FS) keep(c string, b []byte) error {
	d := filepath.Join(f.hist, histKey(c))
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(d, fmt.Sprint(time.Now().UnixNano())), b, 0o644); err != nil { // nanosecondes : deux écritures rapprochées ne s'écrasent pas
		return err
	}
	des, _ := os.ReadDir(d)
	for len(des) > keepHistory { // noms = horodatages de même longueur : l'ordre alphabétique est chronologique
		os.Remove(filepath.Join(d, des[0].Name()))
		des = des[1:]
	}
	return nil
}

func (f *FS) History(p string) ([]FileVersion, error) {
	c, err := Clean(p)
	if err != nil || c == "." {
		return nil, ErrBadPath
	}
	des, _ := os.ReadDir(filepath.Join(f.hist, histKey(c)))
	out := []FileVersion{}
	for i := len(des) - 1; i >= 0; i-- {
		var ns int64
		fmt.Sscan(des[i].Name(), &ns)
		v := FileVersion{ID: des[i].Name(), At: ns / 1e6}
		if fi, err := des[i].Info(); err == nil {
			v.Size = fi.Size()
		}
		out = append(out, v)
	}
	return out, nil
}

func (f *FS) ReadVersion(p, id string) (string, error) {
	c, err := Clean(p)
	if err != nil || c == "." || strings.ContainsAny(id, `/\.`) || id == "" {
		return "", ErrBadPath
	}
	b, err := os.ReadFile(filepath.Join(f.hist, histKey(c), id))
	if err != nil {
		return "", ErrNotFound
	}
	t, err := textOf(c, b)
	return string(t), err
}

// ---- autres opérations ----

// Open : fichier à télécharger (l'appelant ferme le flux). server.properties est servi sans le mot de
// passe RCON.
func (f *FS) Open(p string) (rc io.ReadCloser, size int64, name string, err error) {
	c, err := clean(p)
	if err != nil {
		return nil, 0, "", err
	}
	r, err := f.root()
	if err != nil {
		return nil, 0, "", err
	}
	defer r.Close()
	fh, err := r.Open(c)
	if err != nil {
		return nil, 0, "", notFound(err)
	}
	fi, err := fh.Stat()
	if err != nil || fi.IsDir() {
		fh.Close()
		return nil, 0, "", ErrIsDir
	}
	if c == propsFile {
		defer fh.Close()
		b, err := io.ReadAll(io.LimitReader(fh, MaxText))
		if err != nil {
			return nil, 0, "", err
		}
		b = masked(c, b)
		return io.NopCloser(bytes.NewReader(b)), int64(len(b)), fi.Name(), nil
	}
	return fh, fi.Size(), fi.Name(), nil
}

// Upload écrit un fichier depuis un flux (remplace un fichier existant, jamais un dossier).
func (f *FS) Upload(p string, src io.Reader, max int64) (int64, error) {
	c, err := clean(p)
	if err != nil {
		return 0, err
	}
	r, err := f.root()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	if fi, err := r.Stat(c); err == nil && fi.IsDir() {
		return 0, ErrIsDir
	}
	if dir := path.Dir(c); dir != "." {
		if err := r.MkdirAll(dir, 0o755); err != nil {
			return 0, notFound(err)
		}
	}
	tmp := c + ".craftarr-tmp"
	dst, err := r.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, notFound(err)
	}
	n, err := io.Copy(dst, io.LimitReader(src, max+1))
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = fmt.Errorf("fichier trop grand (%d Mio au plus)", max>>20)
	}
	if err != nil {
		r.Remove(tmp)
		return 0, err
	}
	return n, r.Rename(tmp, c)
}

func (f *FS) Mkdir(p string) error {
	c, err := clean(p)
	if err != nil {
		return err
	}
	r, err := f.root()
	if err != nil {
		return err
	}
	defer r.Close()
	if _, err := r.Stat(c); err == nil {
		return ErrExists
	}
	return notFound(r.MkdirAll(c, 0o755))
}

func (f *FS) Rename(from, to string) error {
	a, err := clean(from)
	if err != nil {
		return err
	}
	b, err := clean(to)
	if err != nil || strings.HasPrefix(b+"/", a+"/") {
		return ErrBadPath
	}
	r, err := f.root()
	if err != nil {
		return err
	}
	defer r.Close()
	if _, err := r.Stat(b); err == nil {
		return ErrExists
	}
	if _, err := r.Stat(a); err != nil {
		return notFound(err)
	}
	return notFound(r.Rename(a, b))
}

// Delete supprime un fichier ou un dossier et son contenu.
func (f *FS) Delete(p string) error {
	c, err := clean(p)
	if err != nil {
		return err
	}
	r, err := f.root()
	if err != nil {
		return err
	}
	defer r.Close()
	if _, err := r.Lstat(c); err != nil {
		return notFound(err)
	}
	return notFound(r.RemoveAll(c))
}
