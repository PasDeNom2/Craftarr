package content

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Un mod que CurseForge ne donne pas (choix de l'auteur) est souvent publié par le même auteur sur Modrinth, dans
// un fichier compilé ou nommé autrement. On accepte le même projet, à la même version, pour le même Minecraft et le
// même loader ; dans le doute, rien.

var (
	reNumber  = regexp.MustCompile(`\d+(?:\.\d+)+`)
	rePre     = regexp.MustCompile(`(?i)(alpha|beta|pre|rc)[-_.]?(\d*)`)
	reBracket = regexp.MustCompile(`\([^)]*\)|\[[^\]]*\]`)
)

// versionKey : numéros de version d'un nom de fichier, sans ceux de Minecraft (« 1.0.3 », « 2.1.0 beta4 »).
func versionKey(s, mc string) string {
	var out []string
	for _, n := range reNumber.FindAllString(s, -1) {
		// « 26.1 » et « 1.21.x » désignent aussi la version de Minecraft « 26.1.2 », « 1.21.1 »
		if n == mc || strings.HasPrefix(mc, n+".") || slices.Contains(out, n) {
			continue
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return ""
	}
	slices.Sort(out)
	if m := rePre.FindStringSubmatch(s); m != nil {
		out = append(out, strings.ToLower(m[1]+m[2]))
	}
	return strings.Join(out, " ")
}

func plainTitle(s string) string {
	s = reBracket.ReplaceAllString(strings.ToLower(s), "")
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, s)
}

// sameMod : même nom, à une précision près (« Entity Culling » et « EntityCulling Fabric/Forge »).
func sameMod(a, b string) bool {
	a, b = plainTitle(a), plainTitle(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	for _, w := range []string{"neoforge", "forge", "fabric", "quilt"} {
		a, b = strings.ReplaceAll(a, w, ""), strings.ReplaceAll(b, w, "")
	}
	return a != "" && a == b
}

// Twin cherche sur Modrinth le mod « name » (slug sur CurseForge) dans la version du fichier « file ». Des mods
// différents portent le même nom : il faut aussi le même slug, ou le même auteur. clientOnly : le
// projet est bien le même, et son auteur le déclare inutile sur un serveur.
func (m *Modrinth) Twin(ctx context.Context, name, slug string, authors []string, file, mc, loader string) (f *TargetFile, clientOnly bool) {
	type project struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Server string `json:"server_side"`
	}
	var p project
	if slug == "" || m.get(ctx, "/project/"+url.PathEscape(slug), nil, &p) != nil || !sameMod(p.Title, name) {
		var r struct {
			Hits []struct {
				ID     string `json:"project_id"`
				Title  string `json:"title"`
				Author string `json:"author"`
				Server string `json:"server_side"`
			} `json:"hits"`
		}
		p = project{}
		if m.get(ctx, "/search", url.Values{"query": {reBracket.ReplaceAllString(name, "")}, "limit": {"10"}, "facets": {`[["project_type:mod"]]`}}, &r) != nil {
			return nil, false
		}
		for _, h := range r.Hits {
			if sameMod(h.Title, name) && slices.ContainsFunc(authors, func(a string) bool { return plainTitle(a) != "" && plainTitle(a) == plainTitle(h.Author) }) {
				p = project{h.ID, h.Title, h.Server}
				break
			}
		}
	}
	if p.ID == "" {
		return nil, false
	}
	clientOnly = p.Server == "unsupported"
	want := versionKey(file, mc)
	list, err := m.versions(ctx, p.ID, mc, loader)
	if err != nil {
		return nil, clientOnly
	}
	for i := range list {
		v := &list[i]
		pf := v.primary()
		if pf == nil || !allowedHost(pf.URL) || !strings.HasSuffix(strings.ToLower(pf.Filename), ".jar") {
			continue
		}
		if !strings.EqualFold(pf.Filename, file) && (want == "" || (versionKey(v.VersionNumber, mc) != want && versionKey(pf.Filename, mc) != want)) {
			continue
		}
		rel, err := SafeRel(pf.Filename)
		if err != nil || strings.Contains(rel, "/") {
			continue
		}
		return &TargetFile{Path: "mods/" + rel, Want: Want{URL: pf.URL, SHA1: pf.Hashes["sha1"], SHA512: pf.Hashes["sha512"], Size: pf.Size}, Size: pf.Size,
			Meta: Meta{Source: "modrinth", ProjectID: p.ID, VersionID: v.ID, Name: p.Title, Version: v.VersionNumber}}, clientOnly
	}
	return nil, clientOnly
}
