//go:build windows

package servers

// DiskUsage : non mesuré sous Windows (Craftarr y tourne seulement pour le développement).
func DiskUsage(string) (total, free int64) { return 0, 0 }
