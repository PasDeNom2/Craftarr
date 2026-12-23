package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
)

// CustomConfig décrit un catalogue ajouté par l'administrateur : une API JSON et le chemin de chaque champ
// (« data.items », « file.url »…).
type CustomConfig struct {
	BaseURL  string `json:"baseUrl" format:"uri" maxLength:"500"`
	Search   string `json:"search" maxLength:"200" doc:"Chemin de la recherche, ajouté à l'adresse"`
	Param    string `json:"param" maxLength:"50" doc:"Paramètre qui reçoit le texte cherché"`
	Items    string `json:"items" maxLength:"200" doc:"Chemin de la liste dans la réponse ; vide : la réponse elle-même"`
	ID       string `json:"id" maxLength:"200"`
	Title    string `json:"title" maxLength:"200"`
	Summary  string `json:"summary" maxLength:"200"`
	Count    string `json:"downloads" maxLength:"200"`
	MC       string `json:"mcVersion" maxLength:"200"`
	Loader   string `json:"loader" maxLength:"200"`
	Version  string `json:"version" maxLength:"200"`
	Download string `json:"downloadUrl" maxLength:"200"`
}

func (c *CustomConfig) Defaults() {
	for _, d := range []struct {
		p *string
		v string
	}{{&c.Search, "search"}, {&c.Param, "query"}, {&c.ID, "id"}, {&c.Title, "name"}, {&c.Summary, "description"}, {&c.Count, "downloads"},
		{&c.MC, "mcVersion"}, {&c.Loader, "loader"}, {&c.Version, "version"}, {&c.Download, "downloadUrl"}} {
		if *d.p = strings.TrimSpace(*d.p); *d.p == "" {
			*d.p = d.v
		}
	}
}

// Custom : catalogue décrit par une CustomConfig. L'archive proposée est un .mrpack, un modpack CurseForge ou
// un dossier de serveur compressé.
type Custom struct {
	ID     string
	Config CustomConfig
	Key    string // envoyée en « Authorization: Bearer »
	Pool   *Pool
	MR     *Modrinth
	CF     *CurseForge

	mu    sync.Mutex
	known map[string]customItem
}

type customItem struct {
	Hit
	version, url string
}

var errCustomUnknown = errors.New("ce modpack n'est plus dans le catalogue")

func (c *Custom) Name() string { return c.ID }

// at suit un chemin « a.b.0.c » dans une valeur JSON.
func at(v any, p string) any {
	if p == "" {
		return v
	}
	for _, k := range strings.Split(p, ".") {
		switch n := v.(type) {
		case map[string]any:
			v = n[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(n) {
				return nil
			}
			v = n[i]
		default:
			return nil
		}
	}
	return v
}

func str(v any) string {
	switch n := v.(type) {
	case string:
		return n
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return ""
}

func strs(v any) []string {
	out := []string{}
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s := str(x); s != "" {
				out = append(out, s)
			}
		}
	} else if s := str(v); s != "" {
		out = append(out, s)
	}
	return out
}

// safeID : identifiant utilisable dans l'API de Craftarr, quel que soit celui du catalogue.
func safeID(s string) string {
	ok := s != "" && len(s) <= 64
	for _, r := range s {
		ok = ok && (r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}
	if ok {
		return s
	}
	h := sha256.Sum256([]byte(s))
	return "h" + hex.EncodeToString(h[:12])
}

func (c *Custom) Search(ctx context.Context, q Query) ([]Hit, int, error) {
	if q.Type != "" && q.Type != "modpack" || q.Offset > 0 {
		return []Hit{}, 0, nil
	}
	u, err := url.Parse(strings.TrimRight(c.Config.BaseURL, "/") + "/" + strings.TrimLeft(c.Config.Search, "/"))
	if err != nil {
		return nil, 0, err
	}
	if q.Text != "" {
		v := u.Query()
		v.Set(c.Config.Param, q.Text)
		u.RawQuery = v.Encode()
	}
	var h map[string]string
	if c.Key != "" {
		h = map[string]string{"Authorization": "Bearer " + c.Key}
	}
	var data any
	if err := c.Pool.JSON(ctx, http.MethodGet, u.String(), nil, h, &data); err != nil {
		return nil, 0, err
	}
	list, ok := at(data, c.Config.Items).([]any)
	if !ok && c.Config.Items == "" { // réponse enveloppée : clés habituelles
		for _, k := range []string{"data", "items", "results", "hits"} {
			if list, ok = at(data, k).([]any); ok {
				break
			}
		}
	}
	if !ok {
		return nil, 0, fmt.Errorf("aucune liste trouvée dans la réponse (chemin « %s »)", c.Config.Items)
	}
	out := []Hit{}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.known == nil || len(c.known) > 2000 {
		c.known = map[string]customItem{}
	}
	for _, raw := range list[:min(len(list), 100)] {
		title := str(at(raw, c.Config.Title))
		id := str(at(raw, c.Config.ID))
		if title == "" {
			continue
		}
		if id == "" {
			id = title
		}
		n, _ := strconv.ParseFloat(str(at(raw, c.Config.Count)), 64)
		it := customItem{Hit: Hit{Source: c.ID, ID: safeID(id), Slug: safeID(id), Title: title, Summary: str(at(raw, c.Config.Summary)), Downloads: int64(n),
			MC: strs(at(raw, c.Config.MC)), Loaders: loadersOf(strs(at(raw, c.Config.Loader)))}, version: str(at(raw, c.Config.Version)), url: str(at(raw, c.Config.Download))}
		c.known[it.ID] = it
		out = append(out, it.Hit)
	}
	return out, len(out), nil
}

func (c *Custom) item(ctx context.Context, id string) (customItem, error) {
	get := func() (customItem, bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		it, ok := c.known[id]
		return it, ok
	}
	if it, ok := get(); ok {
		return it, nil
	}
	if _, _, err := c.Search(ctx, Query{}); err != nil { // après un redémarrage : la liste par défaut du catalogue
		return customItem{}, err
	}
	if it, ok := get(); ok {
		return it, nil
	}
	return customItem{}, errCustomUnknown
}

func (it customItem) versionID() string {
	h := sha256.Sum256([]byte(it.version + "\n" + it.url))
	return hex.EncodeToString(h[:8])
}

func (c *Custom) Versions(ctx context.Context, project, typ, mc, loader string) ([]ProjectVersion, error) {
	it, err := c.item(ctx, project)
	if err != nil {
		return nil, err
	}
	name := it.version
	if name == "" {
		name = "dernière"
	}
	return []ProjectVersion{{ID: it.versionID(), Name: name, Number: name, MC: it.MC, Loaders: it.Loaders, Channel: "release"}}, nil
}

func (c *Custom) Project(ctx context.Context, id string) (*Project, error) {
	it, err := c.item(ctx, id)
	if err != nil {
		return nil, err
	}
	return &Project{Hit: it.Hit}, nil
}

func (c *Custom) ResolveMod(context.Context, string, string, string, string) ([]TargetFile, error) {
	return nil, errors.New("ce catalogue ne propose que des modpacks")
}

func (c *Custom) ResolvePack(ctx context.Context, cas *CAS, project, version string) (*Target, error) {
	it, err := c.item(ctx, project)
	if err != nil {
		return nil, err
	}
	if it.versionID() != version {
		return nil, errors.New("cette version n'est plus proposée par le catalogue")
	}
	if !strings.HasPrefix(it.url, "https://") && !strings.HasPrefix(it.url, "http://") {
		return nil, errors.New("le catalogue ne donne pas d'adresse de téléchargement pour ce modpack")
	}
	sha, err := cas.Download(ctx, it.url)
	if err != nil {
		return nil, err
	}
	t := &Target{Source: c.ID, ProjectID: project, VersionID: version, Name: it.Title, VersionName: it.version}
	if len(it.MC) > 0 {
		t.MC = it.MC[len(it.MC)-1]
	}
	if len(it.Loaders) > 0 {
		t.Loader = it.Loaders[0]
	}
	var names []string
	if err := zipNames(cas.Path(sha), &names); err != nil {
		return nil, fmt.Errorf("l'archive du modpack est illisible : %w", err)
	}
	for _, n := range names {
		switch n {
		case "modrinth.index.json":
			return t, c.MR.readPack(ctx, cas, sha, t)
		case "manifest.json":
			return t, c.CF.readPack(ctx, cas, sha, t, nil)
		}
	}
	// archive d'un serveur prêt à l'emploi
	if t.MC == "" || t.Loader == "" {
		return nil, errors.New("le catalogue doit indiquer la version de Minecraft et le loader de ce modpack")
	}
	return t, readServerPack(ctx, cas, sha, t)
}

func readServerPack(ctx context.Context, cas *CAS, sha string, t *Target) error {
	prefix, err := commonDir(cas.Path(sha))
	if err != nil {
		return err
	}
	entries, err := ExtractToCAS(ctx, cas, cas.Path(sha), []string{prefix}, func(rel string) bool { return !serverPackSkip(rel) })
	if err != nil {
		return err
	}
	for _, e := range entries {
		t.Files = append(t.Files, TargetFile{Path: e.Path, SHA256: e.SHA256, Size: e.Size, Config: isConfig(e.Path),
			Meta: Meta{Source: t.Source, Name: strings.TrimSuffix(path.Base(e.Path), ".jar")}})
	}
	return nil
}

// Download met en cache un fichier sans empreinte publiée (catalogue choisi par l'administrateur).
func (c *CAS) Download(ctx context.Context, u string) (string, error) {
	f, err := os.CreateTemp(c.dir, "dl-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := c.pool.Get(ctx, u, 0, f, nil); err != nil {
		return "", err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return "", err
	}
	sha, _, err := c.Put(ctx, f)
	return sha, err
}

// geyserMC : site officiel de Geyser et Floodgate, dont les versions Spigot ne sont pas publiées sur Modrinth.
const geyserMC = "https://download.geysermc.org/v2/projects/"

// FloodgatePlugin met en cache le plugin Floodgate officiel et vérifie son empreinte publiée.
func (c *CAS) FloodgatePlugin(ctx context.Context) (TargetFile, error) {
	var b struct {
		Version   string
		Downloads map[string]struct{ Name, SHA256 string }
	}
	u := geyserMC + "floodgate/versions/latest/builds/latest"
	if err := c.pool.JSON(ctx, http.MethodGet, u, nil, nil, &b); err != nil {
		return TargetFile{}, err
	}
	d := b.Downloads["spigot"]
	if d.SHA256 == "" {
		return TargetFile{}, fmt.Errorf("%s : aucune empreinte publiée, téléchargement refusé", u)
	}
	sha, err := c.Download(ctx, u+"/downloads/spigot")
	if err != nil {
		return TargetFile{}, err
	}
	if !strings.EqualFold(sha, d.SHA256) {
		return TargetFile{}, errors.New("empreinte du fichier incorrecte")
	}
	st, err := os.Stat(c.Path(sha))
	if err != nil {
		return TargetFile{}, err
	}
	return TargetFile{Path: "plugins/floodgate-spigot.jar", SHA256: sha, Size: st.Size(), Meta: Meta{Name: "Floodgate " + b.Version}}, nil
}
