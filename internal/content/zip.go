package content

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Plafonds d'extraction (anti « zip bomb ») : taille réelle lue, pas celle annoncée par l'en-tête.
const (
	maxEntry = 1 << 30 // 1 Gio par fichier
	maxTotal = 16 << 30
	maxRatio = 200 // au-delà de 1 Mio, un taux de compression supérieur est refusé
)

var ErrUnsafeArchive = errors.New("archive refusée")

// SafeRel valide un chemin relatif venu d'une archive ou d'un manifeste : ni absolu, ni « .. », ni octet nul,
// ni lecteur Windows. Renvoie le chemin nettoyé (séparateur « / »).
func SafeRel(p string) (string, error) {
	p = strings.ReplaceAll(p, `\`, "/")
	if p == "" || strings.ContainsRune(p, 0) || strings.HasPrefix(p, "/") || (len(p) > 1 && p[1] == ':') {
		return "", fmt.Errorf("%w : chemin %q", ErrUnsafeArchive, p)
	}
	c := path.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("%w : chemin %q", ErrUnsafeArchive, p)
	}
	return c, nil
}

// Entry : un fichier extrait d'une archive dans le cache.
type Entry struct {
	Path   string // relatif, préfixe retiré
	SHA256 string
	Size   int64
}

// ExtractToCAS met dans le cache les fichiers de l'archive placés sous l'un des préfixes (ex. « overrides/ »),
// en flux : l'archive n'est jamais chargée en mémoire. Liens symboliques et chemins dangereux refusés.
func ExtractToCAS(ctx context.Context, c *CAS, zipPath string, prefixes []string, keep func(rel string) bool) ([]Entry, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var out []Entry
	var total int64
	for _, f := range zr.File {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ReplaceAll(f.Name, `\`, "/")
		var rel string
		for _, pf := range prefixes {
			if strings.HasPrefix(name, pf) {
				rel = strings.TrimPrefix(name, pf)
				break
			}
		}
		if rel == "" {
			continue
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w : lien symbolique %q", ErrUnsafeArchive, f.Name)
		}
		rel, err := SafeRel(rel)
		if err != nil {
			return nil, err
		}
		if keep != nil && !keep(rel) {
			continue
		}
		if f.UncompressedSize64 > 1<<20 && f.CompressedSize64 > 0 && f.UncompressedSize64/f.CompressedSize64 > maxRatio {
			return nil, fmt.Errorf("%w : taux de compression suspect pour %q", ErrUnsafeArchive, f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		lr := &io.LimitedReader{R: rc, N: maxEntry + 1}
		sha, n, err := c.Put(ctx, lr)
		rc.Close()
		if err != nil {
			return nil, err
		}
		if n > maxEntry {
			return nil, fmt.Errorf("%w : %q dépasse 1 Gio", ErrUnsafeArchive, f.Name)
		}
		if total += n; total > maxTotal {
			return nil, fmt.Errorf("%w : plus de 16 Gio une fois décompressée", ErrUnsafeArchive)
		}
		out = append(out, Entry{Path: rel, SHA256: sha, Size: n})
	}
	return out, nil
}

// ExtractDir extrait l'archive dans dst (qui doit exister), en flux. place choisit la destination relative de
// chaque fichier (ok = false : ignoré). Liens symboliques, chemins dangereux et « zip bombs » refusés ;
// maxBytes borne le total réellement décompressé.
func ExtractDir(ctx context.Context, zipPath, dst string, maxBytes int64, place func(rel string) (string, bool), progress func(done, total int64)) (files int, total int64, err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, 0, fmt.Errorf("%w : ce fichier n'est pas une archive ZIP lisible", ErrUnsafeArchive)
	}
	defer zr.Close()
	var announced int64
	for _, f := range zr.File {
		announced += int64(f.UncompressedSize64)
	}
	for _, f := range zr.File {
		if ctx.Err() != nil {
			return files, total, ctx.Err()
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			return files, total, fmt.Errorf("%w : lien symbolique %q", ErrUnsafeArchive, f.Name)
		}
		rel, err := SafeRel(f.Name)
		if err != nil {
			return files, total, err
		}
		to, ok := place(rel)
		if !ok {
			continue
		}
		if to, err = SafeRel(to); err != nil {
			return files, total, err
		}
		if f.UncompressedSize64 > 1<<20 && f.CompressedSize64 > 0 && f.UncompressedSize64/f.CompressedSize64 > maxRatio {
			return files, total, fmt.Errorf("%w : taux de compression suspect pour %q", ErrUnsafeArchive, f.Name)
		}
		target := filepath.Join(dst, filepath.FromSlash(to))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return files, total, err
		}
		rc, err := f.Open()
		if err != nil {
			return files, total, err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			rc.Close()
			return files, total, err
		}
		n, err := io.Copy(out, &io.LimitedReader{R: rc, N: maxBytes - total + 1})
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return files, total, fmt.Errorf("%s : %w", f.Name, err)
		}
		if total += n; total > maxBytes {
			return files, total, fmt.Errorf("%w : plus de %d Gio une fois décompressée", ErrUnsafeArchive, maxBytes>>30)
		}
		if !f.Modified.IsZero() {
			os.Chtimes(target, f.Modified, f.Modified)
		}
		files++
		if progress != nil {
			progress(total, max(announced, total))
		}
	}
	return files, total, nil
}

// ZipNames : chemins (nettoyés) des fichiers d'une archive, sans rien extraire.
func ZipNames(zipPath string) ([]string, error) {
	var names []string
	if err := zipNames(zipPath, &names); err != nil {
		return nil, fmt.Errorf("%w : ce fichier n'est pas une archive ZIP lisible", ErrUnsafeArchive)
	}
	for i, n := range names {
		names[i] = strings.ReplaceAll(n, `\`, "/")
	}
	return names, nil
}

// ReadZipJSON décode un fichier JSON de l'archive (manifeste), sans extraire le reste.
func ReadZipJSON(zipPath, name string, out any) error {
	return readZip(zipPath, name, func(r io.Reader) error { return decodeJSON(r, out) })
}

// ReadZipFile lit un seul fichier de l'archive.
func ReadZipFile(zipPath, name string) (b []byte, err error) {
	err = readZip(zipPath, name, func(r io.Reader) (err error) { b, err = io.ReadAll(r); return err })
	return b, err
}

func readZip(zipPath, name string, use func(io.Reader) error) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()
			return use(io.LimitReader(rc, 64<<20))
		}
	}
	return fmt.Errorf("%s absent de l'archive", name)
}

func zipNames(zipPath string, out *[]string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if !f.FileInfo().IsDir() {
			*out = append(*out, f.Name)
		}
	}
	return nil
}

func decodeJSON(r io.Reader, out any) error { return json.NewDecoder(r).Decode(out) }
