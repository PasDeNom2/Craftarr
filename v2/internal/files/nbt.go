package files

import (
	"fmt"
	"regexp"

	"github.com/craftarr/craftarr/v2/internal/nbt"
)

// Les fichiers binaires de Minecraft s'ouvrent dans l'éditeur sous leur forme texte (SNBT), convertie dans les
// deux sens ici ; l'historique garde les octets d'origine.

var nbtFile = regexp.MustCompile(`(?i)\.(dat|dat_old|nbt|schem|schematic|litematic)$`)

// IsNBT : le fichier est-il au format binaire de Minecraft (d'après son nom) ?
func IsNBT(p string) bool { return nbtFile.MatchString(p) }

// textOf : contenu à montrer dans l'éditeur.
func textOf(c string, b []byte) ([]byte, error) {
	if !IsNBT(c) {
		return masked(c, b), nil
	}
	f, err := nbt.Decode(b)
	if err != nil {
		return nil, ErrNotText
	}
	t := f.Text()
	if len(t) > MaxText {
		return nil, ErrNotText
	}
	return []byte(t), nil
}

// bytesOf : octets à écrire pour un texte enregistré ; old : contenu actuel, ou nil.
func bytesOf(c, content string, old []byte) ([]byte, error) {
	if !IsNBT(c) {
		return unmasked(c, []byte(content), old), nil
	}
	root, err := nbt.ParseText(content)
	if err != nil {
		return nil, fmt.Errorf("%w : %v", ErrBadNBT, err)
	}
	f := &nbt.File{Compression: "gzip"}
	if old != nil {
		if f, err = nbt.Decode(old); err != nil {
			return nil, ErrNotText
		}
	}
	f.Root = root
	b, err := f.Encode()
	if err != nil {
		return nil, fmt.Errorf("%w : %v", ErrBadNBT, err)
	}
	return b, nil
}
