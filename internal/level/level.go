// Package level : nom du dossier du monde d'un serveur.
package level

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Default : dossier du monde quand level-name n'est pas défini.
const Default = "world"

var (
	line   = regexp.MustCompile(`(?m)^level-name\s*=\s*(.*?)\s*$`)
	simple = regexp.MustCompile(`^[\w .-]+$`)
)

// Name : dossier du monde principal (level-name de server.properties, « world » par défaut). Un chemin
// (../, sous-dossier) est ignoré : le monde par défaut est pris.
func Name(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "server.properties"))
	if err == nil {
		if m := line.FindSubmatch(b); m != nil {
			n := string(m[1])
			if simple.MatchString(n) && !strings.Contains(n, "..") {
				return n
			}
		}
	}
	return Default
}

// Suffix : si le dossier name appartient au monde level, ce qui suit le nom du monde (« », « _nether »…).
func Suffix(level, name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, level)
	// « world2 » ou « world-créatif » sont repris avec le monde par défaut, comme les dossiers world* d'avant
	if !ok || (rest != "" && rest[0] != '_' && level != Default) {
		return "", false
	}
	return rest, true
}
