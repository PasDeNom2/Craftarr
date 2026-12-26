// Package content : cache adressé par contenu (CAS), téléchargements vérifiés, extraction sûre, sources
// (Modrinth, CurseForge), plans de différences et application des modpacks.
package content

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/store"
)

// CAS : chaque fichier n'est téléchargé qu'une fois pour toute l'instance, sous blobs/sha256/ab/cd/<sha256>.
// Un serveur en reçoit un lien physique, les suivants une copie (Link).
type CAS struct {
	dir  string
	st   *store.Store
	pool *Pool

	linking sync.Mutex // deux serveurs ne prennent pas le même fichier en même temps

	mu     sync.Mutex
	flight map[string]chan struct{} // téléchargements en cours, fermés à la fin
}

func NewCAS(dir string, st *store.Store, pool *Pool) (*CAS, error) {
	for _, d := range []string{"blobs/sha256", "partial", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return nil, err
		}
	}
	c := &CAS{dir: dir, st: st, pool: pool, flight: map[string]chan struct{}{}}
	c.unlock()
	return c, nil
}

func (c *CAS) Path(sha string) string {
	return filepath.Join(c.dir, "blobs", "sha256", sha[:2], sha[2:4], sha)
}

// IconDir : dossier des icônes des projets, à côté des fichiers du cache.
func (c *CAS) IconDir() string { return filepath.Join(c.dir, "icons") }

// Want : un fichier à obtenir. SHA1/SHA512 sont les empreintes publiées par l'éditeur (au moins une est
// exigée pour un téléchargement : un fichier invérifiable n'entre pas dans le cache).
type Want struct {
	URL          string
	SHA1, SHA512 string
	Size         int64
}

// Lookup : le fichier est-il déjà dans le cache ? Renvoie son sha256.
func (c *CAS) Lookup(ctx context.Context, w Want) (string, bool) {
	b, err := c.st.BlobByHash(ctx, strings.ToLower(w.SHA512), strings.ToLower(w.SHA1), "")
	if err != nil {
		return "", false
	}
	if !c.intact(b.SHA256) {
		return "", false // index présent mais fichier disparu ou abîmé : on le retélécharge
	}
	c.st.TouchBlobs(ctx, []string{b.SHA256})
	return b.SHA256, true
}

// GC efface du cache les fichiers qu'aucun serveur ni profil n'utilise, et que personne n'a demandés depuis
// maxAge. Un fichier effacé est retéléchargé au besoin.
func (c *CAS) GC(ctx context.Context, maxAge time.Duration) (n int, size int64, err error) {
	list, err := c.st.UnusedBlobs(ctx, time.Now().Add(-maxAge).UnixMilli())
	if err != nil {
		return 0, 0, err
	}
	for _, b := range list {
		if ctx.Err() != nil {
			return n, size, ctx.Err()
		}
		if err := c.st.DeleteBlob(ctx, b.SHA256); err != nil {
			return n, size, err
		}
		if err := os.Remove(c.Path(b.SHA256)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return n, size, err
		}
		n++
		size += b.Size
	}
	// téléchargements abandonnés
	parts, _ := os.ReadDir(filepath.Join(c.dir, "partial"))
	for _, e := range parts {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 7*24*time.Hour {
			os.Remove(filepath.Join(c.dir, "partial", e.Name()))
		}
	}
	return n, size, nil
}

// ErrHash : le contenu téléchargé ne correspond pas à l'empreinte publiée.
var ErrHash = errors.New("empreinte du fichier incorrecte")

// Fetch obtient le fichier : depuis le cache, sinon par téléchargement (reprise d'un .part existant),
// vérifié pendant le flux. progress reçoit les octets reçus (deltas).
func (c *CAS) Fetch(ctx context.Context, w Want, progress func(int64)) (string, error) {
	if sha, ok := c.Lookup(ctx, w); ok {
		return sha, nil
	}
	if w.SHA1 == "" && w.SHA512 == "" {
		return "", fmt.Errorf("%s : aucune empreinte publiée, téléchargement refusé", w.URL)
	}
	key := w.SHA512
	if key == "" {
		key = w.SHA1
	}
	// un même fichier n'est téléchargé qu'une fois à la fois : les autres demandes attendent puis le
	// prennent dans le cache (ou le téléchargent à leur tour si la première a échoué)
	key = strings.ToLower(key)[:40]
	for {
		c.mu.Lock()
		busy := c.flight[key]
		if busy == nil {
			done := make(chan struct{})
			c.flight[key] = done
			c.mu.Unlock()
			defer func() {
				c.mu.Lock()
				delete(c.flight, key)
				c.mu.Unlock()
				close(done)
			}()
			break
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-busy:
		}
	}
	if sha, ok := c.Lookup(ctx, w); ok { // obtenu entre-temps par une autre demande
		if progress != nil {
			progress(w.Size)
		}
		return sha, nil
	}
	part := filepath.Join(c.dir, "partial", key+".part")
	h := newHashes()
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return "", err
	}
	// reprise : on relit la partie déjà reçue dans les empreintes
	have, err := io.Copy(h, f)
	if err != nil {
		f.Close()
		return "", err
	}
	if w.Size > 0 && have > w.Size {
		have = 0
		h = newHashes()
		f.Truncate(0)
		f.Seek(0, io.SeekStart)
	}
	n, err := c.pool.Get(ctx, w.URL, have, io.MultiWriter(f, h), progress)
	if errors.Is(err, errRangeIgnored) { // le serveur renvoie tout le fichier : on repart de zéro
		h = newHashes()
		f.Truncate(0)
		f.Seek(0, io.SeekStart)
		n, err = c.pool.Get(ctx, w.URL, 0, io.MultiWriter(f, h), progress)
		have = 0
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err // le .part reste : reprise au prochain essai
	}
	size := have + n
	s1, s256, s512 := h.sums()
	if (w.SHA1 != "" && !strings.EqualFold(w.SHA1, s1)) || (w.SHA512 != "" && !strings.EqualFold(w.SHA512, s512)) || (w.Size > 0 && size != w.Size) {
		os.Remove(part)
		return "", fmt.Errorf("%s : %w", w.URL, ErrHash)
	}
	if err := c.commit(ctx, part, &store.Blob{SHA256: s256, SHA1: s1, SHA512: s512, URL: w.URL, Size: size}); err != nil {
		return "", err
	}
	return s256, nil
}

// Put ajoute un contenu lu en flux (entrée d'archive…) et renvoie son sha256.
func (c *CAS) Put(ctx context.Context, r io.Reader) (string, int64, error) {
	tmp, err := os.CreateTemp(filepath.Join(c.dir, "tmp"), "put-*")
	if err != nil {
		return "", 0, err
	}
	h := newHashes()
	n, err := io.Copy(io.MultiWriter(tmp, h), r)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", 0, err
	}
	s1, s256, s512 := h.sums()
	if c.intact(s256) {
		os.Remove(tmp.Name())
		return s256, n, c.st.PutBlob(ctx, &store.Blob{SHA256: s256, SHA1: s1, SHA512: s512, Size: n})
	}
	return s256, n, c.commit(ctx, tmp.Name(), &store.Blob{SHA256: s256, SHA1: s1, SHA512: s512, Size: n})
}

func (c *CAS) commit(ctx context.Context, from string, b *store.Blob) error {
	dst := c.Path(b.SHA256)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	seal(from, b.SHA256)
	if err := os.Rename(from, dst); err != nil {
		return err
	}
	return c.st.PutBlob(ctx, b)
}

// Des mods réécrivent leur propre jar au démarrage : les fichiers liés dans un serveur doivent rester modifiables.
// Java les remplace alors par un nouveau fichier, sans toucher au cache. Pour repérer un programme qui écrirait
// directement dedans, chaque fichier du cache porte une date convenue, que la moindre écriture change.

// stamp : date d'un fichier intact, propre à son contenu (deux versions d'un mod n'ont pas la même).
func stamp(sha string) time.Time {
	n, _ := strconv.ParseInt(sha[:min(6, len(sha))], 16, 64)
	return time.Unix(1577836800+n, 0) // 2020-01-01, plus 194 jours au plus
}

func seal(p, sha string) {
	os.Chmod(p, 0o644)
	os.Chtimes(p, stamp(sha), stamp(sha))
}

// intact : le fichier est dans le cache, avec son contenu d'origine. Un fichier abîmé est effacé.
func (c *CAS) intact(sha string) bool {
	p := c.Path(sha)
	fi, err := os.Stat(p)
	if err != nil {
		return false
	}
	if fi.ModTime().Equal(stamp(sha)) {
		return true
	}
	if h, err := HashFile(p); err != nil || h != sha {
		if err == nil {
			os.Remove(p)
		}
		return false
	}
	seal(p, sha)
	return true
}

// unlock rend modifiables les fichiers posés en lecture seule par les versions précédentes, dans le cache et, à
// travers leurs liens, dans les serveurs.
func (c *CAS) unlock() {
	filepath.WalkDir(filepath.Join(c.dir, "blobs"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil && fi.Mode().Perm()&0o200 == 0 {
				os.Chmod(p, 0o644)
			}
		}
		return nil
	})
}

func (c *CAS) Open(sha string) (*os.File, error) { return os.Open(c.Path(sha)) }

// Link pose le fichier sha à dst, atomiquement (fichier temporaire puis renommage). Seuls les fichiers que Minecraft ne
// réécrit pas sont liés au cache, et à un seul serveur : un mod qui écrit dans son propre jar n'abîme que le sien. Sinon
// c'est une copie, qui partage quand même les données sur btrfs et xfs.
func (c *CAS) Link(sha, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".craftarr-" + rnd()
	ext := strings.ToLower(filepath.Ext(dst))
	if (ext != ".jar" && ext != ".zip") || !c.linkOnce(c.Path(sha), tmp) {
		if err := copyFile(c.Path(sha), tmp); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// linkOnce lie un fichier du cache qui ne sert encore à aucun serveur ; faux s'il faut le copier (déjà pris, autre
// système de fichiers, partage qui refuse les liens…).
func (c *CAS) linkOnce(src, dst string) bool {
	c.linking.Lock()
	defer c.linking.Unlock()
	fi, err := os.Stat(src)
	return err == nil && links(fi) == 1 && os.Link(src, dst) == nil
}

// Saved : place que ces liens évitent d'occuper deux fois.
func (c *CAS) Saved(ctx context.Context) (saved int64, err error) {
	list, err := c.st.BigBlobs(ctx, 32<<10) // les jars : les petits fichiers sont des réglages, copiés
	for _, b := range list {
		if fi, err := os.Stat(c.Path(b.SHA256)); err == nil {
			if n := links(fi); n > 1 {
				saved += int64(n-1) * b.Size
			}
		}
	}
	return saved, err
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// HashFile : sha256 d'un fichier du serveur (détection des fichiers modifiés par l'utilisateur).
func HashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type hashes struct{ s1, s256, s512 hash.Hash }

func newHashes() *hashes { return &hashes{sha1.New(), sha256.New(), sha512.New()} }

func (h *hashes) Write(p []byte) (int, error) {
	h.s1.Write(p)
	h.s256.Write(p)
	h.s512.Write(p)
	return len(p), nil
}

func (h *hashes) sums() (string, string, string) {
	return hex.EncodeToString(h.s1.Sum(nil)), hex.EncodeToString(h.s256.Sum(nil)), hex.EncodeToString(h.s512.Sum(nil))
}

func rnd() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}
