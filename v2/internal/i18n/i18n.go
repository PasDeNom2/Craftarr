// Package i18n traduit en anglais les textes que Craftarr envoie lui-même hors de l'interface : annonces dans le jeu,
// Discord, message du routeur (CRAFTARR_LANG=en). L'interface traduit de son côté ce que renvoie l'API, avec le même
// dictionnaire (web/src/i18n/server.en.json). « {0=} » : valeur reprise telle quelle (nom de serveur, de joueur…).
package i18n

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/craftarr/craftarr/v2/web"
)

type rule struct {
	re    *regexp.Regexp
	order []string // trou capturé par chaque groupe
	to    string
}

var (
	english bool
	hole    = regexp.MustCompile(`\{\d+=?\}`)
	load    = sync.OnceValues(func() (map[string]string, []rule) {
		all := map[string]string{}
		if err := json.Unmarshal(web.ServerEnglish, &all); err != nil {
			panic("server.en.json : " + err.Error())
		}
		var rules []rule
		for k, v := range all {
			order := hole.FindAllString(k, -1)
			if order == nil {
				continue
			}
			delete(all, k)
			parts := hole.Split(k, -1)
			for i := range parts {
				parts[i] = regexp.QuoteMeta(parts[i])
			}
			rules = append(rules, rule{regexp.MustCompile(`(?s)^` + strings.Join(parts, `(.*?)`) + `$`), order, v})
		}
		// le motif le plus précis d'abord ; à longueur égale, un ordre stable
		slices.SortFunc(rules, func(a, b rule) int {
			if d := len(b.re.String()) - len(a.re.String()); d != 0 {
				return d
			}
			return strings.Compare(a.re.String(), b.re.String())
		})
		return all, rules
	})
)

// SetLang choisit la langue des textes envoyés : "en", sinon français.
func SetLang(l string) { english = strings.HasPrefix(strings.ToLower(l), "en") }

// T rend s dans la langue choisie ; un texte inconnu reste tel quel.
func T(s string) string {
	if !english {
		return s
	}
	return translate(s, 0)
}

func translate(s string, depth int) string {
	exact, rules := load()
	if v, ok := exact[s]; ok {
		return v
	}
	if depth > 3 {
		return s
	}
	for _, r := range rules {
		m := r.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		return hole.ReplaceAllStringFunc(r.to, func(h string) string {
			i := slices.Index(r.order, strings.Replace(h, "=", "", 1))
			if i < 0 || strings.Contains(h, "=") {
				return m[max(i, 0)+1]
			}
			return translate(m[i+1], depth+1)
		})
	}
	return s
}
