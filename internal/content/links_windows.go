//go:build windows

package content

import "os"

// links : inconnu sous Windows (Craftarr y tourne seulement pour le développement) : les fichiers sont copiés.
func links(os.FileInfo) uint64 { return 0 }
