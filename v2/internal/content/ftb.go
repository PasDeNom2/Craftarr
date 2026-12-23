package content

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// FTB distribue lui-même ses modpacks : son API publique (celle de son installateur de serveur) donne, pour
// chaque version, l'empreinte de tous les fichiers, une copie hébergée par ses soins et les mods réservés au client.
type FTB struct {
	Pool    *Pool
	Base    string
	allowed func(string) bool
}

func NewFTB(p *Pool) *FTB {
	return &FTB{Pool: p, Base: "https://api.feed-the-beast.com/v1/modpacks/public/modpack", allowed: ftbHost}
}

func ftbHost(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && (u.Host == "files.feed-the-beast.com" || u.Host == "cdn.feed-the-beast.com")
}

// OfficialFile : ce que l'éditeur du modpack dit d'un de ses fichiers.
type OfficialFile struct {
	URL        string // copie hébergée par l'éditeur (vide : aucune)
	ClientOnly bool
}

// Files : fichiers d'une version, par empreinte SHA-1. Vide si le modpack n'est pas trouvé : ce n'est qu'une aide,
// et l'empreinte garantit de toute façon qu'il s'agit du même fichier.
func (f *FTB) Files(ctx context.Context, pack, version string) map[string]OfficialFile {
	out := map[string]OfficialFile{}
	get := func(p string, v any) bool {
		return f.Pool.JSON(ctx, http.MethodGet, f.Base+p, nil, nil, v) == nil
	}
	var found struct {
		Packs []int `json:"packs"`
	}
	if !get("/search/20?"+url.Values{"term": {pack}}.Encode(), &found) {
		return out
	}
	for _, id := range found.Packs {
		var p struct {
			Name     string `json:"name"`
			Versions []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"versions"`
		}
		if !get("/"+strconv.Itoa(id), &p) || !strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(pack)) {
			continue
		}
		for _, v := range p.Versions {
			// « FTB Evolution 2 1.13.2 » : le numéro termine le nom de la version sur CurseForge
			if v.Name == "" || (version != v.Name && !strings.HasSuffix(version, " "+v.Name) && !strings.HasSuffix(version, "-"+v.Name)) {
				continue
			}
			var m struct {
				Files []struct {
					SHA1       string   `json:"sha1"`
					URL        string   `json:"url"`
					Mirrors    []string `json:"mirrors"`
					ClientOnly bool     `json:"clientonly"`
				} `json:"files"`
			}
			if !get("/"+strconv.Itoa(id)+"/"+strconv.Itoa(v.ID), &m) {
				return out
			}
			for _, x := range m.Files {
				o := OfficialFile{ClientOnly: x.ClientOnly}
				for _, u := range append(x.Mirrors, x.URL) {
					if f.allowed(u) {
						o.URL = u
						break
					}
				}
				if x.SHA1 != "" {
					out[strings.ToLower(x.SHA1)] = o
				}
			}
			return out
		}
	}
	return out
}
