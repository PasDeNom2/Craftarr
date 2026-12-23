package content

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Icônes des projets : le navigateur ne parle jamais aux catalogues (CSP), Craftarr les télécharge une fois
// et les garde sur le disque.

const (
	maxIcon    = 4 << 20
	iconTTL    = 7 * 24 * time.Hour
	iconKeep   = 60 * 24 * time.Hour
	iconGather = 40 * time.Millisecond // une liste de mods demande ses icônes d'un coup : une seule requête au catalogue
)

// ErrNoIcon : le projet n'a pas d'icône (ou une image d'un format refusé).
var ErrNoIcon = errors.New("pas d'icône")

// IconSource : catalogue qui sait donner les adresses des icônes de plusieurs projets à la fois.
type IconSource interface {
	IconURLs(ctx context.Context, ids []string) (map[string]string, error)
}

type iconBatch struct {
	ids  map[string]bool
	done chan struct{}
	urls map[string]string
	err  error
}

type Icons struct {
	dir     string
	sources map[string]IconSource
	client  *http.Client
	slots   chan struct{}
	allowed func(*url.URL) bool

	mu      sync.Mutex
	urls    map[string]string // « source/projet » → adresse (vide : pas d'icône)
	batches map[string]*iconBatch
}

func iconHost(u *url.URL) bool {
	return u.Scheme == "https" && (u.Host == "cdn.modrinth.com" || u.Host == "media.forgecdn.net")
}

func NewIcons(dir string, sources map[string]IconSource) *Icons {
	ic := &Icons{dir: dir, sources: sources, slots: make(chan struct{}, 12), allowed: iconHost, urls: map[string]string{}, batches: map[string]*iconBatch{}}
	ic.client = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || !ic.allowed(r.URL) {
			return errors.New("redirection refusée")
		}
		return nil
	}}
	return ic
}

func (ic *Icons) remember(source string, urls map[string]string) {
	ic.mu.Lock()
	defer ic.mu.Unlock()
	if len(ic.urls) > 20000 {
		ic.urls = map[string]string{}
	}
	for id, u := range urls {
		ic.urls[source+"/"+id] = u
	}
}

// Learn retient les adresses données par une recherche : ses icônes ne redemandent rien au catalogue.
func (ic *Icons) Learn(hits []Hit) {
	for _, h := range hits {
		if _, ok := ic.sources[h.Source]; ok {
			ic.remember(h.Source, map[string]string{h.ID: h.Icon})
		}
	}
}

func (ic *Icons) address(ctx context.Context, source, id string) (string, error) {
	ic.mu.Lock()
	if u, ok := ic.urls[source+"/"+id]; ok {
		ic.mu.Unlock()
		return u, nil
	}
	b := ic.batches[source]
	if b == nil {
		b = &iconBatch{ids: map[string]bool{}, done: make(chan struct{})}
		ic.batches[source] = b
		time.AfterFunc(iconGather, func() { ic.resolve(source, b) })
	}
	b.ids[id] = true
	ic.mu.Unlock()
	select {
	case <-b.done:
		return b.urls[id], b.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (ic *Icons) resolve(source string, b *iconBatch) {
	ic.mu.Lock()
	delete(ic.batches, source) // les demandes suivantes ouvrent un nouveau lot
	ids := make([]string, 0, len(b.ids))
	for id := range b.ids {
		ids = append(ids, id)
	}
	ic.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	b.urls = map[string]string{}
	for len(ids) > 0 && b.err == nil {
		n := min(len(ids), 100)
		var got map[string]string
		if got, b.err = ic.sources[source].IconURLs(ctx, ids[:n]); b.err == nil {
			for _, id := range ids[:n] {
				b.urls[id] = got[id]
			}
		}
		ids = ids[n:]
	}
	ic.remember(source, b.urls)
	close(b.done)
}

// Get renvoie l'icône d'un projet et son type MIME.
func (ic *Icons) Get(ctx context.Context, source, id string) ([]byte, string, error) {
	if ic.sources[source] == nil {
		return nil, "", ErrNoIcon
	}
	h := sha256.Sum256([]byte(source + "/" + id))
	file := filepath.Join(ic.dir, hex.EncodeToString(h[:16]))
	var old []byte
	if fi, err := os.Stat(file); err == nil {
		if old, err = os.ReadFile(file); err == nil && time.Since(fi.ModTime()) < iconTTL {
			return image(old)
		}
	}
	b, err := ic.fetch(ctx, source, id)
	if err != nil && !errors.Is(err, ErrNoIcon) {
		if len(old) > 0 { // catalogue injoignable : l'ancienne icône vaut mieux que rien
			return image(old)
		}
		return nil, "", err
	}
	ic.save(file, b) // un fichier vide retient l'absence d'icône
	return image(b)
}

func (ic *Icons) fetch(ctx context.Context, source, id string) ([]byte, error) {
	raw, err := ic.address(ctx, source, id)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(raw)
	if raw == "" || err != nil || !ic.allowed(u) {
		return nil, ErrNoIcon
	}
	select {
	case ic.slots <- struct{}{}:
		defer func() { <-ic.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := ic.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, ErrNoIcon
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{URL: raw, Status: resp.StatusCode}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxIcon+1))
	if err != nil {
		return nil, err
	}
	if _, _, err := image(b); err != nil {
		return nil, err
	}
	return b, nil
}

func (ic *Icons) save(file string, b []byte) {
	if os.MkdirAll(ic.dir, 0o755) != nil {
		return
	}
	tmp, err := os.CreateTemp(ic.dir, ".tmp-*")
	if err != nil {
		return
	}
	_, err = tmp.Write(b)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil || os.Rename(tmp.Name(), file) != nil {
		os.Remove(tmp.Name())
	}
}

// Clean efface les icônes qui n'ont pas été rafraîchies depuis deux mois.
func (ic *Icons) Clean() {
	ents, _ := os.ReadDir(ic.dir)
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > iconKeep {
			os.Remove(filepath.Join(ic.dir, e.Name()))
		}
	}
}

// image vérifie qu'il s'agit d'une image matricielle : un SVG ou du HTML ne sont jamais servis.
func image(b []byte) ([]byte, string, error) {
	if len(b) == 0 || len(b) > maxIcon {
		return nil, "", ErrNoIcon
	}
	switch t := http.DetectContentType(b); t {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return b, t, nil
	}
	return nil, "", ErrNoIcon
}

func (m *Modrinth) IconURLs(ctx context.Context, ids []string) (map[string]string, error) {
	var r []struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
		Icon string `json:"icon_url"`
	}
	if err := m.get(ctx, "/projects", url.Values{"ids": {jsonArr(ids...)}}, &r); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, p := range r {
		out[p.ID], out[p.Slug] = p.Icon, p.Icon
	}
	return out, nil
}

func (c *CurseForge) IconURLs(ctx context.Context, ids []string) (map[string]string, error) {
	nums := []int{}
	for _, id := range ids {
		if n, err := strconv.Atoi(id); err == nil {
			nums = append(nums, n)
		}
	}
	out := map[string]string{}
	if len(nums) == 0 {
		return out, nil
	}
	var r struct {
		Data []cfMod `json:"data"`
	}
	if err := c.call(ctx, http.MethodPost, "/v1/mods", nil, map[string]any{"modIds": nums}, &r); err != nil {
		return nil, err
	}
	for i := range r.Data {
		out[strconv.Itoa(r.Data[i].ID)] = r.Data[i].icon()
	}
	return out, nil
}

var tomlLogo = regexp.MustCompile(`(?m)^\s*logoFile\s*=\s*["']([^"'\r\n]+)["']`)

// JarIcon : icône déclarée dans le jar, pour les mods déposés à la main.
func JarIcon(file string) ([]byte, string, error) {
	if fi, err := os.Lstat(file); err != nil || !fi.Mode().IsRegular() {
		return nil, "", ErrNoIcon
	}
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, "", ErrNoIcon
	}
	defer z.Close()
	read := func(name string, limit int64) []byte {
		name = strings.TrimPrefix(path.Clean("/"+name), "/")
		for _, f := range z.File {
			if f.Name != name || int64(f.UncompressedSize64) > limit {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return nil
			}
			defer r.Close()
			b, _ := io.ReadAll(io.LimitReader(r, limit))
			return b
		}
		return nil
	}
	var names []string
	var fm struct {
		Icon json.RawMessage `json:"icon"`
	}
	json.Unmarshal(lenientJSON(read("fabric.mod.json", maxMeta)), &fm)
	var qm struct {
		Loader struct {
			Metadata struct {
				Icon json.RawMessage `json:"icon"`
			} `json:"metadata"`
		} `json:"quilt_loader"`
	}
	json.Unmarshal(lenientJSON(read("quilt.mod.json", maxMeta)), &qm)
	for _, raw := range []json.RawMessage{fm.Icon, qm.Loader.Metadata.Icon} {
		var one string
		var many map[string]string // par taille : la plus grande
		if json.Unmarshal(raw, &one) == nil && one != "" {
			names = append(names, one)
		} else if json.Unmarshal(raw, &many) == nil {
			best := -1
			for k := range many {
				if n, _ := strconv.Atoi(k); n > best {
					best, one = n, many[k]
				}
			}
			names = append(names, one)
		}
	}
	for _, f := range []string{"META-INF/neoforge.mods.toml", "META-INF/mods.toml"} {
		if m := tomlLogo.FindSubmatch(read(f, maxMeta)); m != nil {
			names = append(names, string(m[1]))
		}
	}
	for _, n := range append(names, "pack.png", "icon.png", "logo.png") {
		if b, t, err := image(read(n, maxIcon)); err == nil {
			return b, t, nil
		}
	}
	return nil, "", ErrNoIcon
}
