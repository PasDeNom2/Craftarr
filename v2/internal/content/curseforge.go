package content

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CurseForge : API v1, clé obligatoire (fournie par Key à chaque appel : elle peut changer dans les réglages).
type CurseForge struct {
	Pool *Pool
	Base string
	Key  func(ctx context.Context) string
	// Mirror : adresses où les auteurs publient eux-mêmes ces fichiers (empreintes SHA-1), par empreinte
	Mirror func(ctx context.Context, sha1s []string) map[string]string
	// Official : liste de fichiers publiée par l'éditeur d'un modpack (FTB), par empreinte SHA-1
	Official   func(ctx context.Context, pack, version string) map[string]OfficialFile
	isOfficial func(*cfMod) bool
	// Twin : même mod et même version, publiés ailleurs par l'auteur dans un autre fichier
	Twin func(ctx context.Context, name, slug string, authors []string, file, mc, loader string) (f *TargetFile, clientOnly bool)
}

func byFTB(m *cfMod) bool {
	for _, a := range m.Authors {
		if a.Name == "FTB" {
			return true
		}
	}
	return false
}

func NewCurseForge(p *Pool, key func(context.Context) string) *CurseForge {
	return &CurseForge{Pool: p, Base: "https://api.curseforge.com", Key: key, isOfficial: byFTB}
}

func (c *CurseForge) Name() string { return "curseforge" }

const cfMinecraft = 432

var cfClass = map[string]int{"modpack": 4471, "mod": 6, "plugin": 5}
var cfLoader = map[string]int{"forge": 1, "fabric": 4, "quilt": 5, "neoforge": 6}

func (c *CurseForge) call(ctx context.Context, method, p string, q url.Values, body any, out any) error {
	key := c.Key(ctx)
	if key == "" {
		return ErrNoKey
	}
	u := c.Base + p
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	var err error
	if rd != nil {
		err = c.Pool.JSON(ctx, method, u, rd, map[string]string{"x-api-key": key}, out)
	} else {
		err = c.Pool.JSON(ctx, method, u, nil, map[string]string{"x-api-key": key}, out)
	}
	if he, ok := err.(*HTTPError); ok && he.Status == http.StatusForbidden {
		return fmt.Errorf("CurseForge refuse la clé d'API (HTTP 403)")
	}
	return err
}

type cfMod struct {
	ID        int     `json:"id"`
	Slug      string  `json:"slug"`
	Name      string  `json:"name"`
	Summary   string  `json:"summary"`
	Downloads float64 `json:"downloadCount"`
	Authors   []struct {
		Name string `json:"name"`
	} `json:"authors"`
	LatestFilesIndexes []struct {
		GameVersion string `json:"gameVersion"`
		ModLoader   *int   `json:"modLoader"`
	} `json:"latestFilesIndexes"`
	AllowModDistribution *bool `json:"allowModDistribution"`
	Links                struct {
		URL string `json:"websiteUrl"`
	} `json:"links"`
	Logo *struct {
		Thumb string `json:"thumbnailUrl"`
		URL   string `json:"url"`
	} `json:"logo"`
}

func (m *cfMod) icon() string {
	if m.Logo == nil {
		return ""
	}
	if m.Logo.Thumb != "" {
		return m.Logo.Thumb
	}
	return m.Logo.URL
}

func (m *cfMod) hit() Hit {
	h := Hit{Source: "curseforge", ID: strconv.Itoa(m.ID), Slug: m.Slug, Title: m.Name, Summary: m.Summary, Downloads: int64(m.Downloads), MC: []string{}, Loaders: []string{}, Icon: m.icon()}
	if len(m.Authors) > 0 {
		h.Author = m.Authors[0].Name
	}
	seenMC, seenL := map[string]bool{}, map[string]bool{}
	for _, f := range m.LatestFilesIndexes {
		if !seenMC[f.GameVersion] && len(h.MC) < 3 {
			seenMC[f.GameVersion] = true
			h.MC = append(h.MC, f.GameVersion)
		}
		if f.ModLoader != nil {
			for name, id := range cfLoader {
				if id == *f.ModLoader && !seenL[name] {
					seenL[name] = true
					h.Loaders = append(h.Loaders, name)
				}
			}
		}
	}
	sort.Strings(h.Loaders)
	return h
}

func (c *CurseForge) Search(ctx context.Context, q Query) ([]Hit, int, error) {
	typ := q.Type
	if typ == "" {
		typ = "modpack"
	}
	v := url.Values{"gameId": {strconv.Itoa(cfMinecraft)}, "classId": {strconv.Itoa(cfClass[typ])}, "searchFilter": {q.Text},
		"sortField": {"2"}, "sortOrder": {"desc"}, "pageSize": {"24"}, "index": {strconv.Itoa(q.Offset)}}
	if q.MC != "" {
		v.Set("gameVersion", q.MC)
	}
	if l, ok := cfLoader[q.Loader]; ok {
		v.Set("modLoaderType", strconv.Itoa(l))
	}
	var r struct {
		Data       []cfMod `json:"data"`
		Pagination struct {
			Total int `json:"totalCount"`
		} `json:"pagination"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/mods/search", v, nil, &r); err != nil {
		return nil, 0, err
	}
	out := make([]Hit, 0, len(r.Data))
	for _, m := range r.Data {
		out = append(out, m.hit())
	}
	return out, min(r.Pagination.Total, 10000), nil
}

type cfFile struct {
	ID          int    `json:"id"`
	ModID       int    `json:"modId"`
	DisplayName string `json:"displayName"`
	FileName    string `json:"fileName"`
	ReleaseType int    `json:"releaseType"` // 1 release, 2 beta, 3 alpha
	FileDate    string `json:"fileDate"`
	FileLength  int64  `json:"fileLength"`
	DownloadURL string `json:"downloadUrl"`
	Hashes      []struct {
		Value string `json:"value"`
		Algo  int    `json:"algo"` // 1 = sha1, 2 = md5
	} `json:"hashes"`
	GameVersions     []string `json:"gameVersions"`
	ServerPackFileID int      `json:"serverPackFileId"`
	IsServerPack     bool     `json:"isServerPack"`
	Dependencies     []struct {
		ModID        int `json:"modId"`
		RelationType int `json:"relationType"` // 3 = requise
	} `json:"dependencies"`
	inCache bool // déjà dans le cache de Craftarr (déposé à la main)
}

func (f *cfFile) sha1() string {
	for _, h := range f.Hashes {
		if h.Algo == 1 {
			return h.Value
		}
	}
	return ""
}

// clientOnly : fichier que son auteur réserve au client.
func (f *cfFile) clientOnly() bool {
	client, server := false, false
	for _, v := range f.GameVersions {
		client, server = client || v == "Client", server || v == "Server"
	}
	return client && !server
}

// unblock complète les fichiers dont CurseForge ne donne pas l'adresse (choix de l'auteur) : le même fichier,
// à l'empreinte près, déposé par l'utilisateur ou publié par l'auteur sur Modrinth. Renvoie ceux qui manquent.
func (c *CurseForge) unblock(ctx context.Context, cas *CAS, files []cfFile) (left []*cfFile) {
	var sums []string
	for i := range files {
		f := &files[i]
		if f.DownloadURL != "" {
			continue
		}
		if s := f.sha1(); s != "" {
			if cas != nil {
				if _, ok := cas.Lookup(ctx, f.want()); ok {
					f.inCache = true
					continue
				}
			}
			sums = append(sums, strings.ToLower(s))
		}
		left = append(left, f)
	}
	if len(sums) == 0 || c.Mirror == nil {
		return left
	}
	urls := c.Mirror(ctx, sums)
	miss := left[:0]
	for _, f := range left {
		if f.DownloadURL = urls[strings.ToLower(f.sha1())]; f.DownloadURL == "" {
			miss = append(miss, f)
		}
	}
	return miss
}

func (f *cfFile) want() Want { return Want{URL: f.DownloadURL, SHA1: f.sha1(), Size: f.FileLength} }

var channel = map[int]string{1: "release", 2: "beta", 3: "alpha"}

// splitVersions sépare versions de Minecraft et loaders dans gameVersions (« 1.20.1 », « Forge »…).
func splitVersions(gv []string) (mc, loaders []string) {
	mc, loaders = []string{}, []string{}
	for _, v := range gv {
		l := strings.ToLower(v)
		if _, ok := cfLoader[l]; ok {
			loaders = append(loaders, l)
		} else if len(v) > 0 && v[0] >= '0' && v[0] <= '9' {
			mc = append(mc, v)
		}
	}
	return
}

func (c *CurseForge) files(ctx context.Context, project, mc, loader string) ([]cfFile, error) {
	v := url.Values{"pageSize": {"50"}}
	if mc != "" {
		v.Set("gameVersion", mc)
	}
	if l, ok := cfLoader[loader]; ok {
		v.Set("modLoaderType", strconv.Itoa(l))
	}
	var r struct {
		Data []cfFile `json:"data"`
	}
	return r.Data, c.call(ctx, http.MethodGet, "/v1/mods/"+url.PathEscape(project)+"/files", v, nil, &r)
}

func (c *CurseForge) Versions(ctx context.Context, project, typ, mc, loader string) ([]ProjectVersion, error) {
	list, err := c.files(ctx, project, mc, loader)
	if err != nil {
		return nil, err
	}
	out := make([]ProjectVersion, 0, len(list))
	for _, f := range list {
		if f.IsServerPack {
			continue
		}
		t, _ := time.Parse(time.RFC3339, f.FileDate)
		m, l := splitVersions(f.GameVersions)
		out = append(out, ProjectVersion{ID: strconv.Itoa(f.ID), Name: f.DisplayName, Number: f.DisplayName, MC: m, Loaders: l,
			Date: t.UnixMilli(), Channel: channel[f.ReleaseType], FileSize: f.FileLength})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return out, nil
}

func (c *CurseForge) file(ctx context.Context, mod, file string) (*cfFile, error) {
	var r struct {
		Data cfFile `json:"data"`
	}
	return &r.Data, c.call(ctx, http.MethodGet, "/v1/mods/"+url.PathEscape(mod)+"/files/"+url.PathEscape(file), nil, nil, &r)
}

type cfManifest struct {
	Minecraft struct {
		Version    string `json:"version"`
		ModLoaders []struct {
			ID      string `json:"id"`
			Primary bool   `json:"primary"`
		} `json:"modLoaders"`
	} `json:"minecraft"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Overrides string `json:"overrides"`
	Files     []struct {
		ProjectID int  `json:"projectID"`
		FileID    int  `json:"fileID"`
		Required  bool `json:"required"`
	} `json:"files"`
}

// serverPackSkip : contenu d'un server pack que Craftarr ne pose pas (le loader est installé par l'image,
// les scripts de lancement et réglages de base sont gérés par Craftarr).
func serverPackSkip(rel string) bool {
	l := strings.ToLower(rel)
	top := strings.SplitN(l, "/", 2)[0]
	if !strings.Contains(l, "/") { // fichiers à la racine
		for _, s := range []string{".jar", ".sh", ".bat", ".cmd", ".ps1", ".exe", ".command"} {
			if strings.HasSuffix(l, s) {
				return true
			}
		}
		switch l {
		case "eula.txt", "server.properties", "user_jvm_args.txt", "variables.txt", "server-icon.png":
			return true
		}
		return false
	}
	switch top {
	case "libraries", "versions", ".fabric", "logs", "crash-reports", "world", ".mixin.out", "cache":
		return true
	}
	return strings.HasPrefix(top, "world")
}

func (c *CurseForge) ResolvePack(ctx context.Context, cas *CAS, project, version string) (*Target, error) {
	f, err := c.file(ctx, project, version)
	if err != nil {
		return nil, err
	}
	var mod struct {
		Data cfMod `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/mods/"+url.PathEscape(project), nil, nil, &mod); err != nil {
		return nil, err
	}
	if f.DownloadURL == "" {
		return nil, &ErrManual{Files: []string{f.FileName}}
	}
	sha, err := cas.Fetch(ctx, f.want(), nil)
	if err != nil {
		return nil, err
	}
	t := &Target{Source: "curseforge", ProjectID: project, VersionID: version, Name: mod.Data.Name, VersionName: f.DisplayName}
	// server pack de l'auteur : il ne contient que ce qui doit tourner côté serveur
	if f.ServerPackFileID > 0 {
		sp, err := c.file(ctx, project, strconv.Itoa(f.ServerPackFileID))
		if err == nil && sp.DownloadURL != "" {
			ssha, err := cas.Fetch(ctx, sp.want(), nil)
			if err != nil {
				return nil, err
			}
			if _, err := readManifest(cas, sha, t); err != nil {
				return nil, err
			}
			return t, readServerPack(ctx, cas, ssha, t)
		}
	}
	var official map[string]OfficialFile
	if c.Official != nil && c.isOfficial(&mod.Data) {
		official = c.Official(ctx, t.Name, t.VersionName)
	}
	return t, c.readPack(ctx, cas, sha, t, official)
}

// readManifest : version de Minecraft et loader du manifeste.
func readManifest(cas *CAS, sha string, t *Target) (*cfManifest, error) {
	var man cfManifest
	if err := ReadZipJSON(cas.Path(sha), "manifest.json", &man); err != nil {
		return nil, fmt.Errorf("modpack illisible : %w", err)
	}
	t.MC, t.Loader, t.LoaderVersion = man.Minecraft.Version, "", ""
	for _, l := range man.Minecraft.ModLoaders {
		if l.Primary || t.Loader == "" {
			if i := strings.IndexByte(l.ID, '-'); i > 0 {
				t.Loader, t.LoaderVersion = strings.ToLower(l.ID[:i]), l.ID[i+1:]
			}
		}
	}
	return &man, nil
}

// readPack complète t avec un modpack au format CurseForge sans dossier serveur : les mods du manifeste (dont le
// côté client ne peut pas être distingué) et ses « overrides ».
func (c *CurseForge) readPack(ctx context.Context, cas *CAS, sha string, t *Target, official map[string]OfficialFile) error {
	man, err := readManifest(cas, sha, t)
	if err != nil {
		return err
	}
	ids := []int{}
	for _, m := range man.Files {
		if m.Required {
			ids = append(ids, m.FileID)
		}
	}
	var files struct {
		Data []cfFile `json:"data"`
	}
	if len(ids) > 0 {
		if err := c.call(ctx, http.MethodPost, "/v1/mods/files", nil, map[string]any{"fileIds": ids}, &files); err != nil {
			return err
		}
	}
	for i := range files.Data {
		if f := &files.Data[i]; f.DownloadURL == "" {
			f.DownloadURL = official[strings.ToLower(f.sha1())].URL
		}
	}
	c.unblock(ctx, cas, files.Data)
	mods := c.modInfos(ctx, files.Data)
	manual := &ErrManual{}
	for _, mf := range files.Data {
		only := official[strings.ToLower(mf.sha1())].ClientOnly
		if mf.DownloadURL == "" && !mf.inCache {
			if only {
				continue
			}
			client := mf.clientOnly()
			if c.Twin != nil {
				mod := mods[mf.ModID]
				var authors []string
				for _, a := range mod.Authors {
					authors = append(authors, a.Name)
				}
				f, only := c.Twin(ctx, mod.Name, mod.Slug, authors, mf.FileName, t.MC, t.Loader)
				if f != nil {
					t.Files = append(t.Files, *f)
					continue
				}
				client = client || only
			}
			if client { // introuvable, mais inutile au serveur
				continue
			}
			it := ManualFile{Name: mods[mf.ModID].Name, File: mf.FileName, SHA1: strings.ToLower(mf.sha1())}
			if u := mods[mf.ModID].Links.URL; strings.HasPrefix(u, "https://www.curseforge.com/") {
				it.URL = strings.TrimSuffix(u, "/") + "/files/" + strconv.Itoa(mf.ID)
			}
			manual.Files, manual.Items = append(manual.Files, mf.FileName), append(manual.Items, it)
			continue
		}
		name, err := SafeRel(mf.FileName)
		if err != nil || strings.Contains(name, "/") {
			return fmt.Errorf("nom de fichier refusé : %q", mf.FileName)
		}
		tf := TargetFile{Path: "mods/" + name, Want: mf.want(), Size: mf.FileLength,
			Meta: Meta{Source: "curseforge", ProjectID: strconv.Itoa(mf.ModID), VersionID: strconv.Itoa(mf.ID), Name: mods[mf.ModID].Name, Version: mf.DisplayName}}
		if only {
			t.Skipped = append(t.Skipped, tf)
		} else {
			t.Files = append(t.Files, tf)
		}
	}
	if len(manual.Items) > 0 {
		return manual
	}
	ov := man.Overrides
	if ov == "" {
		ov = "overrides"
	}
	entries, err := ExtractToCAS(ctx, cas, cas.Path(sha), []string{strings.TrimSuffix(ov, "/") + "/"}, nil)
	if err != nil {
		return err
	}
	for _, e := range entries {
		t.Files = append(t.Files, TargetFile{Path: e.Path, SHA256: e.SHA256, Size: e.Size, Config: isConfig(e.Path), Meta: Meta{Source: "curseforge"}})
	}
	return nil
}

// commonDir : dossier racine commun à toutes les entrées d'un server pack (« ServerFiles-1.2/ »), ou vide.
func commonDir(zipPath string) (string, error) {
	var names []string
	if err := zipNames(zipPath, &names); err != nil {
		return "", err
	}
	prefix := ""
	for i, n := range names {
		top := strings.SplitN(strings.ReplaceAll(n, `\`, "/"), "/", 2)
		if len(top) < 2 {
			return "", nil
		}
		if i == 0 {
			prefix = top[0] + "/"
		} else if prefix != top[0]+"/" {
			return "", nil
		}
	}
	return prefix, nil
}

func (c *CurseForge) modInfos(ctx context.Context, files []cfFile) map[int]cfMod {
	out := map[int]cfMod{}
	ids := []int{}
	for _, f := range files {
		ids = append(ids, f.ModID)
	}
	if len(ids) == 0 {
		return out
	}
	var r struct {
		Data []cfMod `json:"data"`
	}
	if c.call(ctx, http.MethodPost, "/v1/mods", nil, map[string]any{"modIds": ids}, &r) == nil {
		for _, m := range r.Data {
			out[m.ID] = m
		}
	}
	return out
}

func (c *CurseForge) ResolveMod(ctx context.Context, project, version, mc, loader string) ([]TargetFile, error) {
	dir := ModDir(loader)
	seen := map[string]bool{}
	var out []TargetFile
	var walk func(project, version string, depth int) error
	walk = func(project, version string, depth int) error {
		if depth > 8 || seen[project] {
			return nil
		}
		seen[project] = true
		var f *cfFile
		var err error
		if version != "" {
			if f, err = c.file(ctx, project, version); err != nil {
				return err
			}
		} else {
			list, err := c.files(ctx, project, mc, loader)
			if err != nil {
				return err
			}
			for i := range list {
				if !list[i].IsServerPack && (f == nil || list[i].ReleaseType < f.ReleaseType || (list[i].ReleaseType == f.ReleaseType && list[i].FileDate > f.FileDate)) {
					f = &list[i]
				}
			}
			if f == nil {
				return fmt.Errorf("aucune version de ce mod pour Minecraft %s (%s)", mc, loader)
			}
		}
		if f.DownloadURL == "" {
			one := []cfFile{*f}
			if len(c.unblock(ctx, nil, one)) > 0 {
				return &ErrManual{Files: []string{f.FileName}}
			}
			f = &one[0]
		}
		name, err := SafeRel(f.FileName)
		if err != nil || strings.Contains(name, "/") {
			return fmt.Errorf("nom de fichier refusé : %q", f.FileName)
		}
		names := c.modInfos(ctx, []cfFile{*f})
		out = append(out, TargetFile{Path: dir + "/" + name, Want: f.want(), Size: f.FileLength,
			Meta: Meta{Source: "curseforge", ProjectID: project, VersionID: strconv.Itoa(f.ID), Name: names[f.ModID].Name, Version: f.DisplayName}})
		for _, d := range f.Dependencies {
			if d.RelationType == 3 {
				if err := walk(strconv.Itoa(d.ModID), "", depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk(project, version, 0)
}

func (c *CurseForge) Project(ctx context.Context, id string) (*Project, error) {
	var mod struct {
		Data struct {
			cfMod
			Modified time.Time `json:"dateModified"`
		} `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/mods/"+url.PathEscape(id), nil, nil, &mod); err != nil {
		return nil, err
	}
	var desc struct {
		Data string `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/v1/mods/"+url.PathEscape(id)+"/description", nil, nil, &desc); err != nil {
		return nil, err
	}
	d := mod.Data
	return &Project{Hit: d.hit(), Body: desc.Data, URL: d.Links.URL, Updated: d.Modified.UnixMilli()}, nil
}
