package content

import (
	"context"
	"path"
	"slices"
	"strings"
	"sync"
)

// Des modpacks déclarent « client seulement » des mods que d'autres, présents sur le serveur, exigent : le loader
// refuse alors de démarrer.

func depID(id string) string { return strings.ReplaceAll(strings.ToLower(id), "-", "_") }

// Complete remet dans l'installation les mods écartés dont un mod du serveur a besoin. À appeler après Prefetch.
// Les mods écartés ne sont téléchargés que s'il manque quelque chose.
func (c *CAS) Complete(ctx context.Context, t *Target) error {
	if len(t.Skipped) == 0 || ModDir(t.Loader) != "mods" {
		return nil
	}
	jars := map[string]*JarInfo{}
	read := func(f TargetFile) *JarInfo {
		if f.SHA256 == "" || path.Dir(f.Path) != "mods" || !strings.HasSuffix(strings.ToLower(f.Path), ".jar") {
			return nil
		}
		return ReadJar(c.Path(f.SHA256), t.Loader)
	}
	for _, f := range t.Files {
		if j := read(f); j != nil {
			jars[f.Path] = j
		}
	}
	missing := MissingDeps(jars)
	if len(missing) == 0 {
		return nil
	}
	var wg sync.WaitGroup
	for i := range t.Skipped { // un mod écarté introuvable n'empêche pas l'installation
		if f := &t.Skipped[i]; f.SHA256 == "" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				f.SHA256, _ = c.Fetch(ctx, f.Want, nil)
			}()
		}
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	infos := make([]*JarInfo, len(t.Skipped))
	for i, f := range t.Skipped {
		if j := read(f); j != nil && !j.ClientOnly { // fait pour le jeu seulement : le loader l'ignorerait
			infos[i] = j
		}
	}
	for len(missing) > 0 { // un mod remis peut en demander d'autres
		added := false
		for i, j := range infos {
			if j == nil || !slices.ContainsFunc(missing, func(m Missing) bool { return j.Provides(m.ID) }) {
				continue
			}
			t.Files = append(t.Files, t.Skipped[i])
			jars[t.Skipped[i].Path], infos[i], added = j, nil, true
		}
		if !added {
			break
		}
		missing = MissingDeps(jars)
	}
	return nil
}

// SameID : même identifiant, aux tirets et à la casse près.
func SameID(a, b string) bool { return depID(a) == depID(b) }

// Provides : le jar contient ce mod, directement ou dans un jar imbriqué.
func (j *JarInfo) Provides(id string) bool {
	return slices.ContainsFunc(j.IDs, func(x string) bool { return SameID(x, id) })
}

// Provider cherche sur Modrinth le mod qui fournit l'identifiant id : d'abord parmi les dépendances que déclarent
// les versions installées des mods qui le demandent, puis par son nom. Des mods différents portent le même nom :
// le fichier est ouvert pour vérifier l'identifiant.
func (m *Modrinth) Provider(ctx context.Context, c *CAS, id string, versions []string, mc, loader string) *Meta {
	type project struct {
		ID    string `json:"id"`
		Slug  string `json:"slug"`
		Title string `json:"title"`
		Type  string `json:"project_type"`
	}
	tried := map[string]bool{}
	check := func(p project) *Meta {
		if p.ID == "" || p.Type != "mod" || tried[p.ID] {
			return nil
		}
		tried[p.ID] = true
		list, err := m.versions(ctx, p.ID, mc, loader)
		if err != nil || len(list) == 0 {
			return nil
		}
		f := latest(list).primary()
		if f == nil || !allowedHost(f.URL) || f.Size > maxInnerMB<<20 {
			return nil
		}
		sha, err := c.Fetch(ctx, Want{URL: f.URL, SHA1: f.Hashes["sha1"], SHA512: f.Hashes["sha512"], Size: f.Size}, nil)
		if err != nil {
			return nil
		}
		if j := ReadJar(c.Path(sha), loader); j == nil || !j.Provides(id) {
			return nil
		}
		return &Meta{Source: "modrinth", ProjectID: p.ID, Name: p.Title}
	}

	if len(versions) > 0 {
		var vs []mrVersion
		m.get(ctx, "/versions", map[string][]string{"ids": {jsonArr(versions...)}}, &vs)
		var ids []string
		for _, v := range vs {
			for _, d := range v.Dependencies {
				if d.ProjectID != "" && !slices.Contains(ids, d.ProjectID) {
					ids = append(ids, d.ProjectID)
				}
			}
		}
		if len(ids) > 0 {
			var ps []project
			m.get(ctx, "/projects", map[string][]string{"ids": {jsonArr(ids...)}}, &ps)
			want := plainTitle(id)
			for _, p := range ps {
				if want != "" && (strings.Contains(plainTitle(p.Slug), want) || strings.Contains(plainTitle(p.Title), want)) {
					if r := check(p); r != nil {
						return r
					}
				}
			}
		}
	}
	for _, slug := range []string{id, strings.ReplaceAll(id, "_", "-")} { // l'identifiant est souvent l'adresse courte du projet
		var p project
		if m.get(ctx, "/project/"+slug, nil, &p) == nil {
			if r := check(p); r != nil {
				return r
			}
		}
	}
	return nil
}

// latest : la version la plus récente, stable de préférence. list n'est pas vide.
func latest(list []mrVersion) *mrVersion {
	for i := range list {
		if list[i].VersionType == "release" {
			return &list[i]
		}
	}
	return &list[0]
}
