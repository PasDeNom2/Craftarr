//go:build !windows

package content

import (
	"os"
	"syscall"
)

// links : nombre de noms (liens physiques) d'un fichier ; 0 si inconnu.
func links(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 0
}
