package content

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Recherche tolérante : un lien collé mène au projet, et un projet portant exactement le nom cherché passe devant
// les plus populaires (les catalogues le noient parfois au-delà de la première page).

var linkRe = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?(modrinth|curseforge)\.com/(?:minecraft/)?[a-z-]+/([A-Za-z0-9_!@$().+,"'-]+)`)

// bySlug : catalogue qui sait retrouver un projet par son nom d'adresse.
type bySlug interface {
	Slug(ctx context.Context, typ, slug string) (*Hit, error)
}

func plain(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else if r != '\'' && r != '’' {
			dash = true
		}
	}
	return b.String()
}

// Find cherche dans src. Un lien vers un autre catalogue ne donne aucun résultat.
func Find(ctx context.Context, src Source, q Query) ([]Hit, int, error) {
	typ := q.Type
	if typ == "" {
		typ = "modpack"
	}
	sl, _ := src.(bySlug)
	if m := linkRe.FindStringSubmatch(strings.TrimSpace(q.Text)); m != nil {
		if sl == nil || !strings.EqualFold(m[1], src.Name()) || q.Offset > 0 {
			return []Hit{}, 0, nil
		}
		h, err := sl.Slug(ctx, typ, m[2])
		var he *HTTPError
		if errors.As(err, &he) && he.Status == http.StatusNotFound || err == nil && h == nil {
			return []Hit{}, 0, nil
		}
		if err != nil {
			return nil, 0, err
		}
		return []Hit{*h}, 1, nil
	}
	want := plain(q.Text)
	if want == "" || q.Offset > 0 {
		return src.Search(ctx, q)
	}
	// l'adresse d'un projet est presque toujours son nom : demandée en même temps que la recherche
	exact := make(chan *Hit, 1)
	if sl != nil && q.MC == "" && q.Loader == "" {
		go func() {
			h, err := sl.Slug(ctx, typ, want)
			if err != nil {
				h = nil
			}
			exact <- h
		}()
	} else {
		exact <- nil
	}
	hits, total, err := src.Search(ctx, q)
	if err != nil {
		return nil, 0, err
	}
	if h := <-exact; h != nil && !slices.ContainsFunc(hits, func(x Hit) bool { return x.ID == h.ID }) {
		hits = append([]Hit{*h}, hits...)
		total = max(total, len(hits))
	}
	rank := func(h Hit) int {
		switch t := plain(h.Title); {
		case t == want || h.Slug == want:
			return 0
		case strings.HasPrefix(t, want):
			return 1
		}
		return 2
	}
	slices.SortStableFunc(hits, func(a, b Hit) int { return rank(a) - rank(b) })
	return hits, total, nil
}

// Slug : projet Modrinth jouable sur un serveur ; nil s'il ne l'est pas, ou si son genre n'est pas celui demandé.
func (m *Modrinth) Slug(ctx context.Context, typ, slug string) (*Hit, error) {
	p, err := m.Project(ctx, slug)
	if err != nil {
		return nil, err
	}
	if p.ClientOnly || !strings.Contains(p.URL, "/"+typ+"/") && !(typ == "plugin" && strings.Contains(p.URL, "/mod/")) {
		return nil, nil
	}
	p.MC = p.MC[:min(3, len(p.MC))]
	return &p.Hit, nil
}

func (c *CurseForge) Slug(ctx context.Context, typ, slug string) (*Hit, error) {
	var r struct {
		Data []cfMod `json:"data"`
	}
	v := url.Values{"gameId": {strconv.Itoa(cfMinecraft)}, "classId": {strconv.Itoa(cfClass[typ])}, "slug": {strings.ToLower(slug)}}
	if err := c.call(ctx, http.MethodGet, "/v1/mods/search", v, nil, &r); err != nil || len(r.Data) == 0 {
		return nil, err
	}
	h := r.Data[0].hit()
	return &h, nil
}
