package content

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Modrinth : API publique v2, sans clé.
type Modrinth struct {
	Pool *Pool
	Base string // https://api.modrinth.com/v2
}

func NewModrinth(p *Pool) *Modrinth { return &Modrinth{Pool: p, Base: "https://api.modrinth.com/v2"} }

func (m *Modrinth) Name() string { return "modrinth" }

func (m *Modrinth) get(ctx context.Context, p string, q url.Values, out any) error {
	u := m.Base + p
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return m.Pool.JSON(ctx, http.MethodGet, u, nil, nil, out)
}

func jsonArr(v ...string) string { b, _ := json.Marshal(v); return string(b) }

func (m *Modrinth) Search(ctx context.Context, q Query) ([]Hit, int, error) {
	typ := q.Type
	if typ == "" {
		typ = "modpack"
	}
	facets := [][]string{{"project_type:" + typ}, {"server_side:required", "server_side:optional"}}
	if q.MC != "" {
		facets = append(facets, []string{"versions:" + q.MC})
	}
	if q.Loader != "" {
		facets = append(facets, []string{"categories:" + q.Loader})
	}
	fb, _ := json.Marshal(facets)
	v := url.Values{"query": {q.Text}, "facets": {string(fb)}, "limit": {"24"}, "offset": {fmt.Sprint(q.Offset)}}
	if q.Text == "" {
		v.Set("index", "downloads")
	}
	var r struct {
		Hits []struct {
			ProjectID   string   `json:"project_id"`
			Slug        string   `json:"slug"`
			Title       string   `json:"title"`
			Author      string   `json:"author"`
			Description string   `json:"description"`
			Icon        string   `json:"icon_url"`
			Downloads   int64    `json:"downloads"`
			Versions    []string `json:"versions"`
			Categories  []string `json:"categories"`
			Server      string   `json:"server_side"`
		} `json:"hits"`
		Total int `json:"total_hits"`
	}
	if err := m.get(ctx, "/search", v, &r); err != nil {
		return nil, 0, err
	}
	out := make([]Hit, 0, len(r.Hits))
	for _, h := range r.Hits {
		if h.Server == "unsupported" { // la recherche en laisse passer malgré le filtre
			continue
		}
		out = append(out, Hit{Source: "modrinth", ID: h.ProjectID, Slug: h.Slug, Title: h.Title, Author: h.Author, Summary: h.Description,
			Downloads: h.Downloads, MC: lastN(releases(h.Versions), 3), Loaders: loadersOf(h.Categories), Icon: h.Icon})
	}
	return out, r.Total, nil
}

var mcRelease = regexp.MustCompile(`^\d+(\.\d+)+$`)

// releases range les versions de Minecraft (Modrinth les donne parfois dans le désordre) et écarte celles d'essai
// (« 26w14a », « 26.4-rc-3 »), sauf s'il n'y a qu'elles.
func releases(v []string) []string {
	out := []string{}
	for _, x := range v {
		if mcRelease.MatchString(x) {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		return v
	}
	slices.SortStableFunc(out, func(a, b string) int { return slices.Compare(numbers(a), numbers(b)) })
	return out
}

func numbers(v string) []int {
	var out []int
	for _, x := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(x)
		out = append(out, n)
	}
	return out
}

func lastN(v []string, n int) []string {
	if len(v) > n {
		v = v[len(v)-n:]
	}
	out := make([]string, len(v))
	for i := range v { // plus récente d'abord
		out[i] = v[len(v)-1-i]
	}
	return out
}

func loadersOf(cats []string) []string {
	out := []string{}
	for _, c := range cats {
		switch c {
		case "fabric", "forge", "neoforge", "quilt", "paper", "purpur", "spigot", "bukkit":
			out = append(out, c)
		}
	}
	return out
}

type mrFile struct {
	Hashes   map[string]string `json:"hashes"`
	URL      string            `json:"url"`
	Filename string            `json:"filename"`
	Primary  bool              `json:"primary"`
	Size     int64             `json:"size"`
}

type mrVersion struct {
	ID            string   `json:"id"`
	ProjectID     string   `json:"project_id"`
	Name          string   `json:"name"`
	VersionNumber string   `json:"version_number"`
	GameVersions  []string `json:"game_versions"`
	Loaders       []string `json:"loaders"`
	VersionType   string   `json:"version_type"`
	DatePublished string   `json:"date_published"`
	Files         []mrFile `json:"files"`
	Dependencies  []struct {
		VersionID      string `json:"version_id"`
		ProjectID      string `json:"project_id"`
		DependencyType string `json:"dependency_type"`
	} `json:"dependencies"`
}

func (v *mrVersion) primary() *mrFile {
	for i := range v.Files {
		if v.Files[i].Primary {
			return &v.Files[i]
		}
	}
	if len(v.Files) > 0 {
		return &v.Files[0]
	}
	return nil
}

func (m *Modrinth) versions(ctx context.Context, project, mc, loader string) ([]mrVersion, error) {
	v := url.Values{}
	if mc != "" {
		v.Set("game_versions", jsonArr(mc))
	}
	if loader != "" {
		ls := []string{loader}
		if ModDir(loader) == "plugins" {
			ls = []string{"paper", "purpur", "spigot", "bukkit"}
		}
		v.Set("loaders", jsonArr(ls...))
	}
	var out []mrVersion
	return out, m.get(ctx, "/project/"+url.PathEscape(project)+"/version", v, &out)
}

func (m *Modrinth) Versions(ctx context.Context, project, typ, mc, loader string) ([]ProjectVersion, error) {
	list, err := m.versions(ctx, project, mc, loader)
	if err != nil {
		return nil, err
	}
	out := make([]ProjectVersion, 0, len(list))
	for _, v := range list {
		t, _ := time.Parse(time.RFC3339, v.DatePublished)
		var size int64
		if f := v.primary(); f != nil {
			size = f.Size
		}
		out = append(out, ProjectVersion{ID: v.ID, Name: v.Name, Number: v.VersionNumber, MC: v.GameVersions, Loaders: v.Loaders,
			Date: t.UnixMilli(), Channel: v.VersionType, FileSize: size})
	}
	return out, nil
}

type mrIndex struct {
	Name      string `json:"name"`
	VersionID string `json:"versionId"`
	Files     []struct {
		Path      string            `json:"path"`
		Hashes    map[string]string `json:"hashes"`
		Env       map[string]string `json:"env"`
		Downloads []string          `json:"downloads"`
		FileSize  int64             `json:"fileSize"`
	} `json:"files"`
	Dependencies map[string]string `json:"dependencies"`
}

// loaderOf : loader et version d'après les dépendances d'un index .mrpack.
func loaderOf(deps map[string]string) (string, string) {
	for _, k := range []string{"neoforge", "forge", "fabric-loader", "quilt-loader"} {
		if v, ok := deps[k]; ok {
			return strings.TrimSuffix(k, "-loader"), v
		}
	}
	return "", ""
}

func (m *Modrinth) ResolvePack(ctx context.Context, c *CAS, project, version string) (*Target, error) {
	var v mrVersion
	if err := m.get(ctx, "/version/"+url.PathEscape(version), nil, &v); err != nil {
		return nil, err
	}
	var proj struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := m.get(ctx, "/project/"+url.PathEscape(v.ProjectID), nil, &proj); err != nil {
		return nil, err
	}
	f := v.primary()
	if f == nil {
		return nil, fmt.Errorf("version %s sans fichier", version)
	}
	sha, err := c.Fetch(ctx, Want{URL: f.URL, SHA1: f.Hashes["sha1"], SHA512: f.Hashes["sha512"], Size: f.Size}, nil)
	if err != nil {
		return nil, err
	}
	t := &Target{Source: "modrinth", ProjectID: proj.ID, VersionID: v.ID, Name: proj.Title, VersionName: v.VersionNumber}
	return t, m.readPack(ctx, c, sha, t)
}

// readPack complète t avec le contenu d'une archive .mrpack.
func (m *Modrinth) readPack(ctx context.Context, c *CAS, sha string, t *Target) error {
	var idx mrIndex
	if err := ReadZipJSON(c.Path(sha), "modrinth.index.json", &idx); err != nil {
		return fmt.Errorf("modpack illisible : %w", err)
	}
	t.MC = idx.Dependencies["minecraft"]
	t.Loader, t.LoaderVersion = loaderOf(idx.Dependencies)
	byPath := map[string]int{}
	add := func(tf TargetFile) {
		if i, ok := byPath[tf.Path]; ok {
			t.Files[i] = tf
			return
		}
		byPath[tf.Path] = len(t.Files)
		t.Files = append(t.Files, tf)
	}
	var sha1s []string
	for _, f := range idx.Files {
		if len(f.Downloads) == 0 {
			continue
		}
		clientOnly := f.Env["server"] == "unsupported"
		rel, err := SafeRel(f.Path)
		if err != nil {
			return err
		}
		if !allowedHost(f.Downloads[0]) {
			if clientOnly {
				continue
			}
			return fmt.Errorf("%s : hôte de téléchargement non autorisé par le format .mrpack", rel)
		}
		tf := TargetFile{Path: rel, Want: Want{URL: f.Downloads[0], SHA1: f.Hashes["sha1"], SHA512: f.Hashes["sha512"], Size: f.FileSize},
			Size: f.FileSize, Meta: Meta{Source: "modrinth", Name: strings.TrimSuffix(path.Base(rel), ".jar")}}
		if clientOnly { // pas posé sur le serveur, sauf si un autre mod l'exige
			t.Skipped = append(t.Skipped, tf)
		} else {
			add(tf)
		}
		sha1s = append(sha1s, f.Hashes["sha1"])
	}
	// overrides puis server-overrides (prioritaires)
	for _, pf := range []string{"overrides/", "server-overrides/"} {
		entries, err := ExtractToCAS(ctx, c, c.Path(sha), []string{pf}, nil)
		if err != nil {
			return err
		}
		for _, e := range entries {
			add(TargetFile{Path: e.Path, SHA256: e.SHA256, Size: e.Size, Config: isConfig(e.Path), Meta: Meta{Source: "modrinth"}})
		}
	}
	m.names(ctx, t, sha1s)
	return nil
}

// allowedHost : les .mrpack ne peuvent désigner que ces hôtes (spécification Modrinth).
func allowedHost(u string) bool {
	pu, err := url.Parse(u)
	if err != nil || pu.Scheme != "https" {
		return false
	}
	switch pu.Hostname() {
	case "cdn.modrinth.com", "github.com", "raw.githubusercontent.com", "gitlab.com":
		return true
	}
	return false
}

// names complète les noms et versions des mods (deux requêtes groupées ; sans effet en cas d'échec).
func (m *Modrinth) names(ctx context.Context, t *Target, sha1s []string) {
	if len(sha1s) == 0 {
		return
	}
	body, _ := json.Marshal(map[string]any{"hashes": sha1s, "algorithm": "sha1"})
	var byHash map[string]mrVersion
	if err := m.Pool.JSON(ctx, http.MethodPost, m.Base+"/version_files", bytes.NewReader(body), nil, &byHash); err != nil {
		return
	}
	ids := map[string]bool{}
	for _, v := range byHash {
		ids[v.ProjectID] = true
	}
	var list []string
	for id := range ids {
		list = append(list, id)
	}
	titles := map[string]string{}
	for i := 0; i < len(list); i += 400 {
		j := min(len(list), i+400)
		var ps []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		if err := m.get(ctx, "/projects", url.Values{"ids": {jsonArr(list[i:j]...)}}, &ps); err != nil {
			return
		}
		for _, p := range ps {
			titles[p.ID] = p.Title
		}
	}
	for i := range len(t.Files) + len(t.Skipped) {
		var f *TargetFile
		if i < len(t.Files) {
			f = &t.Files[i]
		} else {
			f = &t.Skipped[i-len(t.Files)]
		}
		if v, ok := byHash[f.Want.SHA1]; ok && f.Want.SHA1 != "" {
			f.Meta.ProjectID, f.Meta.VersionID, f.Meta.Version = v.ProjectID, v.ID, v.VersionNumber
			if n := titles[v.ProjectID]; n != "" {
				f.Meta.Name = n
			}
		}
	}
}

func (m *Modrinth) ResolveMod(ctx context.Context, project, version, mc, loader string) ([]TargetFile, error) {
	dir := ModDir(loader)
	seen := map[string]bool{}
	var out []TargetFile
	var walk func(project, version string, depth int) error
	walk = func(project, version string, depth int) error {
		if depth > 8 || seen[project] {
			return nil
		}
		var v mrVersion
		if version != "" {
			if err := m.get(ctx, "/version/"+url.PathEscape(version), nil, &v); err != nil {
				return err
			}
		} else {
			list, err := m.versions(ctx, project, mc, loader)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				name := project
				if p, err := m.ProjectBySlug(ctx, project); err == nil && p != nil {
					name = p.Name
				}
				return fmt.Errorf("aucune version de %s pour Minecraft %s (%s)", name, mc, loader)
			}
			v = *latest(list)
		}
		seen[v.ProjectID] = true
		seen[project] = true
		f := v.primary()
		if f == nil {
			return fmt.Errorf("version %s sans fichier", v.ID)
		}
		var proj struct {
			Title string `json:"title"`
		}
		m.get(ctx, "/project/"+url.PathEscape(v.ProjectID), nil, &proj)
		name, err := SafeRel(f.Filename)
		if err != nil || strings.Contains(name, "/") {
			return fmt.Errorf("nom de fichier refusé : %q", f.Filename)
		}
		out = append(out, TargetFile{Path: dir + "/" + name, Want: Want{URL: f.URL, SHA1: f.Hashes["sha1"], SHA512: f.Hashes["sha512"], Size: f.Size},
			Size: f.Size, Meta: Meta{Source: "modrinth", ProjectID: v.ProjectID, VersionID: v.ID, Name: proj.Title, Version: v.VersionNumber}})
		for _, d := range v.Dependencies {
			if d.DependencyType != "required" || d.ProjectID == "" {
				continue
			}
			if err := walk(d.ProjectID, d.VersionID, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return out, walk(project, version, 0)
}

// Updates cherche, à partir de l'empreinte SHA-512 de fichiers, la version la plus récente de leur projet
// compatible avec le serveur. Les fichiers inconnus de Modrinth sont absents du résultat.
func (m *Modrinth) Updates(ctx context.Context, sha512 []string, mc, loader string) (map[string]Meta, error) {
	out := map[string]Meta{}
	if len(sha512) == 0 {
		return out, nil
	}
	body, _ := json.Marshal(map[string]any{"hashes": sha512, "algorithm": "sha512", "loaders": compatible(loader), "game_versions": []string{mc}})
	var byHash map[string]mrVersion
	if err := m.Pool.JSON(ctx, http.MethodPost, m.Base+"/version_files/update", bytes.NewReader(body), nil, &byHash); err != nil {
		return nil, err
	}
	for h, v := range byHash {
		f := v.primary()
		if f == nil || strings.EqualFold(f.Hashes["sha512"], h) {
			continue // déjà la dernière version
		}
		out[strings.ToLower(h)] = Meta{Source: "modrinth", ProjectID: v.ProjectID, VersionID: v.ID, Version: v.VersionNumber}
	}
	return out, nil
}

// compatible : loaders dont les mods fonctionnent sur celui-ci.
func compatible(loader string) []string {
	switch loader {
	case "quilt":
		return []string{"quilt", "fabric"}
	case "paper":
		return []string{"paper", "spigot", "bukkit"}
	case "purpur":
		return []string{"purpur", "paper", "spigot", "bukkit"}
	}
	return []string{loader}
}

// ProjectBySlug : projet dont l'adresse courte est slug (nil s'il n'existe pas).
func (m *Modrinth) ProjectBySlug(ctx context.Context, slug string) (*Meta, error) {
	var p struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		ProjectType string `json:"project_type"`
	}
	err := m.get(ctx, "/project/"+url.PathEscape(slug), nil, &p)
	var he *HTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil || p.ProjectType != "mod" {
		return nil, err
	}
	return &Meta{Source: "modrinth", ProjectID: p.ID, Name: p.Title}, nil
}

func (m *Modrinth) Project(ctx context.Context, id string) (*Project, error) {
	var p struct {
		ID           string    `json:"id"`
		Slug         string    `json:"slug"`
		Type         string    `json:"project_type"`
		Title        string    `json:"title"`
		Description  string    `json:"description"`
		Body         string    `json:"body"`
		Downloads    int64     `json:"downloads"`
		Updated      time.Time `json:"updated"`
		GameVersions []string  `json:"game_versions"`
		Loaders      []string  `json:"loaders"`
		Server       string    `json:"server_side"`
	}
	if err := m.get(ctx, "/project/"+url.PathEscape(id), nil, &p); err != nil {
		return nil, err
	}
	return &Project{
		Hit: Hit{Source: "modrinth", ID: p.ID, Slug: p.Slug, Title: p.Title, Summary: p.Description, Downloads: p.Downloads,
			MC: lastN(releases(p.GameVersions), 6), Loaders: loadersOf(p.Loaders)},
		Body: p.Body, URL: "https://modrinth.com/" + p.Type + "/" + p.Slug, Updated: p.Updated.UnixMilli(), ClientOnly: p.Server == "unsupported",
	}, nil
}

// Mirror : adresses de fichiers publiés sur Modrinth, d'après leur empreinte SHA-1 (exactement le même contenu).
func (m *Modrinth) Mirror(ctx context.Context, sha1s []string) map[string]string {
	out := map[string]string{}
	body, _ := json.Marshal(map[string]any{"hashes": sha1s, "algorithm": "sha1"})
	var byHash map[string]mrVersion
	if m.Pool.JSON(ctx, http.MethodPost, m.Base+"/version_files", bytes.NewReader(body), nil, &byHash) != nil {
		return out
	}
	for _, v := range byHash {
		for _, f := range v.Files {
			if s := strings.ToLower(f.Hashes["sha1"]); s != "" && allowedHost(f.URL) {
				out[s] = f.URL
			}
		}
	}
	return out
}
