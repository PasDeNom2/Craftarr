package content

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Contenu d'un modpack avant son installation : seuls le sommaire et le manifeste de l'archive sont téléchargés
// (requêtes partielles), pas les centaines de Mo du modpack.

type PackMod struct {
	Name       string `json:"name"`
	File       string `json:"file"`
	ProjectID  string `json:"projectId"`
	URL        string `json:"url"`
	Size       int64  `json:"size"`
	ClientOnly bool   `json:"clientOnly" doc:"Inutile au serveur : il ne sera pas installé"`
	Blocked    bool   `json:"blocked" doc:"Son auteur interdit le téléchargement automatique ; Craftarr cherchera une copie ailleurs"`
}

// ModLister : catalogue capable d'énumérer les mods d'une version de modpack.
type ModLister interface {
	PackMods(ctx context.Context, project, version string) ([]PackMod, error)
}

// remoteFile lit un fichier distant par morceaux. Les blocs lus restent en mémoire le temps de la lecture.
type remoteFile struct {
	ctx    context.Context
	pool   *Pool
	url    string
	size   int64
	mu     sync.Mutex
	blocks map[int64][]byte
}

const remoteBlock = 256 << 10

func (r *remoteFile) block(i int64) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b, ok := r.blocks[i]; ok {
		return b, nil
	}
	if len(r.blocks) > 256 { // 64 Mo : l'archive n'est pas celle d'un modpack ordinaire
		return nil, errors.New("sommaire du modpack trop volumineux")
	}
	req, err := http.NewRequestWithContext(r.ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	from := i * remoteBlock
	to := min(from+remoteBlock, r.size) - 1
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to))
	resp, err := r.pool.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		if resp.StatusCode == http.StatusOK {
			return nil, errRangeIgnored
		}
		return nil, &HTTPError{URL: r.url, Status: resp.StatusCode}
	}
	b := make([]byte, to-from+1)
	if _, err := io.ReadFull(resp.Body, b); err != nil {
		return nil, err
	}
	r.blocks[i] = b
	return b, nil
}

func (r *remoteFile) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		if off >= r.size {
			return n, io.EOF
		}
		b, err := r.block(off / remoteBlock)
		if err != nil {
			return n, err
		}
		k := copy(p[n:], b[off%remoteBlock:])
		n += k
		off += int64(k)
	}
	return n, nil
}

func (p *Pool) remoteZip(ctx context.Context, u string, size int64) (*zip.Reader, error) {
	return zip.NewReader(&remoteFile{ctx: ctx, pool: p, url: u, size: size, blocks: map[int64][]byte{}}, size)
}

func zipJSON(zr *zip.Reader, name string, out any) error {
	f, err := zr.Open(name)
	if err != nil {
		return fmt.Errorf("modpack illisible : %w", err)
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 64<<20)).Decode(out)
}

// packedJars : mods livrés dans l'archive elle-même, sous l'un des dossiers donnés.
func packedJars(zr *zip.Reader, dirs ...string) []PackMod {
	out := []PackMod{}
	for _, f := range zr.File {
		for _, d := range dirs {
			if n, ok := strings.CutPrefix(f.Name, d+"/mods/"); ok && strings.HasSuffix(strings.ToLower(n), ".jar") && !strings.Contains(n, "/") {
				out = append(out, PackMod{Name: strings.TrimSuffix(n, path.Ext(n)), File: n, Size: int64(f.UncompressedSize64), ClientOnly: d == "client-overrides"})
			}
		}
	}
	return out
}

func sortMods(l []PackMod) []PackMod {
	slices.SortStableFunc(l, func(a, b PackMod) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return l
}

func (m *Modrinth) PackMods(ctx context.Context, _, version string) ([]PackMod, error) {
	var v mrVersion
	if err := m.get(ctx, "/version/"+url.PathEscape(version), nil, &v); err != nil {
		return nil, err
	}
	f := v.primary()
	if f == nil {
		return []PackMod{}, nil
	}
	zr, err := m.Pool.remoteZip(ctx, f.URL, f.Size)
	if err != nil {
		return nil, err
	}
	var idx mrIndex
	if err := zipJSON(zr, "modrinth.index.json", &idx); err != nil {
		return nil, err
	}
	t := &Target{}
	client := []bool{}
	sums := []string{}
	for _, f := range idx.Files {
		if !strings.HasPrefix(f.Path, "mods/") {
			continue
		}
		t.Files = append(t.Files, TargetFile{Path: f.Path, Want: Want{SHA1: f.Hashes["sha1"]}, Size: f.FileSize, Meta: Meta{Name: strings.TrimSuffix(path.Base(f.Path), ".jar")}})
		client = append(client, f.Env["server"] == "unsupported")
		sums = append(sums, f.Hashes["sha1"])
	}
	m.names(ctx, t, sums)
	out := packedJars(zr, "overrides", "server-overrides", "client-overrides")
	for i, f := range t.Files {
		p := PackMod{Name: f.Meta.Name, File: path.Base(f.Path), ProjectID: f.Meta.ProjectID, Size: f.Size, ClientOnly: client[i]}
		if p.ProjectID != "" {
			p.URL = "https://modrinth.com/project/" + p.ProjectID
		}
		out = append(out, p)
	}
	return sortMods(out), nil
}

func (c *CurseForge) PackMods(ctx context.Context, project, version string) ([]PackMod, error) {
	f, err := c.file(ctx, project, version)
	if err != nil {
		return nil, err
	}
	if f.DownloadURL == "" {
		return nil, &ErrManual{Files: []string{f.FileName}}
	}
	zr, err := c.Pool.remoteZip(ctx, f.DownloadURL, f.FileLength)
	if err != nil {
		return nil, err
	}
	var man cfManifest
	if err := zipJSON(zr, "manifest.json", &man); err != nil {
		return nil, err
	}
	ids := []int{}
	for _, m := range man.Files {
		ids = append(ids, m.FileID)
	}
	var files struct {
		Data []cfFile `json:"data"`
	}
	if len(ids) > 0 {
		if err := c.call(ctx, http.MethodPost, "/v1/mods/files", nil, map[string]any{"fileIds": ids}, &files); err != nil {
			return nil, err
		}
	}
	mods := c.modInfos(ctx, files.Data)
	if man.Overrides == "" {
		man.Overrides = "overrides"
	}
	out := packedJars(zr, man.Overrides)
	for i := range files.Data {
		f := &files.Data[i]
		if !strings.HasSuffix(strings.ToLower(f.FileName), ".jar") { // packs de textures, shaders
			continue
		}
		p := PackMod{Name: mods[f.ModID].Name, File: f.FileName, ProjectID: strconv.Itoa(f.ModID), Size: f.FileLength, ClientOnly: f.clientOnly(), Blocked: f.DownloadURL == ""}
		if u := mods[f.ModID].Links.URL; strings.HasPrefix(u, "https://www.curseforge.com/") {
			p.URL = u
		}
		if p.Name == "" {
			p.Name = strings.TrimSuffix(f.FileName, path.Ext(f.FileName))
		}
		out = append(out, p)
	}
	return sortMods(out), nil
}
