// Package web embarque l'interface compilée (web/dist, produite par `npm run build`) dans le binaire.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// ServerEnglish : traductions anglaises des messages du serveur (voir internal/i18n).
//
//go:embed src/i18n/server.en.json
var ServerEnglish []byte

// Dist renvoie le contenu de web/dist.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
