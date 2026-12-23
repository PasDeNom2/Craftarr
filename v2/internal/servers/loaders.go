package servers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	forgeURL    = "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json"
	neoforgeURL = "https://maven.neoforged.net/api/maven/versions/releases/net/neoforged/neoforge"
)

// ErrNoLoaderVersion : ce loader n'existe pas pour la version de Minecraft demandée.
var ErrNoLoaderVersion = errors.New("ce type de serveur n'existe pas pour cette version de Minecraft")

type loaderList struct {
	mc      map[string]bool
	fetched time.Time
}

// ForKind : versions de Minecraft proposées pour ce type. Forge et NeoForge suivent les sorties de Minecraft
// avec du retard et n'en couvrent pas toutes les versions ; les autres types les proposent toutes.
func (v *Versions) ForKind(ctx context.Context, kind string) ([]Version, error) {
	all, err := v.Releases(ctx)
	if err != nil || (kind != "forge" && kind != "neoforge") {
		return all, err
	}
	have, err := v.loaderVersions(ctx, kind)
	if err != nil {
		return nil, err
	}
	out := make([]Version, 0, len(have))
	for _, x := range all { // de la plus récente à la plus ancienne
		if have[x.ID] {
			out = append(out, x)
		}
		if x.ID == "1.7.10" { // avant, l'installateur de Forge ne sait pas préparer un serveur
			break
		}
	}
	return out, nil
}

// Resolve : version à installer. Un serveur Forge ou NeoForge reste sur une version précise de Minecraft (ses
// mods en dépendent) : « dernière version » devient la plus récente qu'il prend en charge.
func (v *Versions) Resolve(ctx context.Context, kind, mc string) (string, error) {
	if kind != "forge" && kind != "neoforge" {
		return mc, nil
	}
	list, err := v.ForKind(ctx, kind)
	if err != nil {
		if mc != "" {
			return mc, nil // liste injoignable : l'installation dira si la version existe
		}
		return "", err
	}
	for _, x := range list {
		if mc == "" || x.ID == mc {
			return x.ID, nil
		}
	}
	return "", ErrNoLoaderVersion
}

func (v *Versions) loaderVersions(ctx context.Context, kind string) (map[string]bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	old, ok := v.loaders[kind]
	if ok && time.Since(old.fetched) < time.Hour {
		return old.mc, nil
	}
	mc, err := v.fetchLoader(ctx, kind)
	if err != nil {
		if ok {
			return old.mc, nil
		}
		return nil, fmt.Errorf("versions de %s : %w", KindLabel(kind), err)
	}
	if v.loaders == nil {
		v.loaders = map[string]loaderList{}
	}
	v.loaders[kind] = loaderList{mc, time.Now()}
	return mc, nil
}

func (v *Versions) fetchLoader(ctx context.Context, kind string) (map[string]bool, error) {
	url := forgeURL
	if kind == "neoforge" {
		url = neoforgeURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Craftarr/2")
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var b struct {
		Promos   map[string]string `json:"promos"`
		Versions []string          `json:"versions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&b); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for k := range b.Promos {
		if mc, _, ok := strings.Cut(k, "-"); ok {
			out[mc] = true
		}
	}
	for _, n := range b.Versions {
		if mc := neoforgeMC(n); mc != "" {
			out[mc] = true
		}
	}
	if len(out) == 0 {
		return nil, errors.New("liste vide")
	}
	return out, nil
}

// neoforgeMC : version de Minecraft d'une version stable de NeoForge (21.1.77 → 1.21.1 ; 26.3.0.41 → 26.3).
// L'installateur de l'image refuse les bêtas : une version de Minecraft qui n'a que cela n'est pas proposée.
func neoforgeMC(n string) string {
	if strings.ContainsAny(n, "-+") {
		return ""
	}
	p := strings.Split(n, ".")
	major, err := strconv.Atoi(p[0])
	if err != nil || len(p) < 3 || major < 20 {
		return ""
	}
	mc := "1." + p[0] + "." + p[1]
	if major >= 26 {
		if len(p) < 4 {
			return ""
		}
		mc = strings.Join(p[:3], ".")
	}
	return strings.TrimSuffix(mc, ".0")
}

// KindLabel : nom d'un type de serveur, tel qu'affiché.
func KindLabel(kind string) string {
	if kind == "neoforge" {
		return "NeoForge"
	}
	if kind == "" {
		return ""
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}
