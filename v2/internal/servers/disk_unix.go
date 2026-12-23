//go:build !windows

package servers

import "syscall"

// DiskUsage : taille et espace libre du système de fichiers qui contient dir (0, 0 si inconnu).
func DiskUsage(dir string) (total, free int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0
	}
	return int64(st.Blocks) * int64(st.Bsize), int64(st.Bavail) * int64(st.Bsize)
}
