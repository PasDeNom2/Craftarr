package content

import (
	"encoding/hex"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/craftarr/craftarr/v2/internal/store"
)

// Adopt reconnaît, dans un serveur que Craftarr n'a pas installé lui-même (repris de la v1), les fichiers du
// modpack : ceux de t présents sur le disque avec le même contenu. Les autres (ajoutés ou modifiés) restent à
// l'utilisateur. Les fichiers de t n'ont pas besoin d'avoir été téléchargés.
func Adopt(dir string, t *Target) []store.InstalledFile {
	var out []store.InstalledFile
	files := append(append([]TargetFile{}, t.Files...), t.Skipped...)
	for _, f := range placed(dir, nil, files) {
		h, ok := sameContent(filepath.Join(dir, filepath.FromSlash(f.Path)), f)
		if !ok {
			continue
		}
		f.SHA256 = h
		out = append(out, installed(f))
	}
	return out
}

// AdoptMods : à défaut de pouvoir relire la version installée, tous les mods présents sont ceux du modpack. Sans
// cela, une mise à jour poserait les nouveaux à côté des anciens et le serveur refuserait de démarrer.
func AdoptMods(dir string) []store.InstalledFile {
	entries, _ := os.ReadDir(filepath.Join(dir, "mods"))
	var out []store.InstalledFile
	for _, e := range entries {
		if n := e.Name(); e.Type().IsRegular() && strings.HasSuffix(strings.TrimSuffix(n, disabledExt), ".jar") {
			if h, err := HashFile(filepath.Join(dir, "mods", n)); err == nil {
				out = append(out, store.InstalledFile{Path: path.Join("mods", n), SHA256: h, Origin: "pack"})
			}
		}
	}
	return out
}

func sameContent(file string, f TargetFile) (sha256 string, ok bool) {
	if fi, err := os.Lstat(file); err != nil || !fi.Mode().IsRegular() || (f.Size > 0 && fi.Size() != f.Size) {
		return "", false
	}
	in, err := os.Open(file)
	if err != nil {
		return "", false
	}
	defer in.Close()
	h := newHashes()
	if _, err := io.Copy(io.MultiWriter(h.s1, h.s256, h.s512), in); err != nil {
		return "", false
	}
	sum := hex.EncodeToString(h.s256.Sum(nil))
	switch {
	case f.SHA256 != "":
		return sum, strings.EqualFold(f.SHA256, sum)
	case f.Want.SHA512 != "":
		return sum, strings.EqualFold(f.Want.SHA512, hex.EncodeToString(h.s512.Sum(nil)))
	case f.Want.SHA1 != "":
		return sum, strings.EqualFold(f.Want.SHA1, hex.EncodeToString(h.s1.Sum(nil)))
	}
	return sum, false
}
