package content

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/level"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// Meta : d'où vient un fichier (affiché dans la liste du contenu).
type Meta struct {
	Source    string `json:"source,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	VersionID string `json:"versionId,omitempty"`
	Name      string `json:"name,omitempty"`
	Version   string `json:"version,omitempty"`
}

// TargetFile : un fichier de l'installation visée. Soit SHA256 est connu (fichier extrait d'une archive,
// déjà dans le cache), soit Want dit où le télécharger.
type TargetFile struct {
	Path   string `json:"path"`
	Want   Want   `json:"want"`
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size"`
	Config bool   `json:"config,omitempty"` // configuration : une version modifiée par l'utilisateur est conservée
	Meta   Meta   `json:"meta"`
}

// Target : une version de modpack résolue.
type Target struct {
	Source        string       `json:"source"`
	ProjectID     string       `json:"projectId"`
	VersionID     string       `json:"versionId"`
	Name          string       `json:"name"`
	VersionName   string       `json:"versionName"`
	MC            string       `json:"mc"`
	Loader        string       `json:"loader"`
	LoaderVersion string       `json:"loaderVersion"`
	Files         []TargetFile `json:"files"`
	Skipped       []TargetFile `json:"-"` // mods déclarés inutiles au serveur (voir Complete)
}

func (t *Target) Pack() store.Pack {
	return store.Pack{Source: t.Source, ProjectID: t.ProjectID, VersionID: t.VersionID, Name: t.Name, VersionName: t.VersionName,
		Loader: t.Loader, LoaderVersion: t.LoaderVersion}
}

// Prefetch met dans le cache tous les fichiers manquants (le serveur peut tourner pendant ce temps).
// progress(done, total) en octets ; total ne compte que ce qui doit être téléchargé.
func (c *CAS) Prefetch(ctx context.Context, t *Target, progress func(done, total int64)) error {
	var need []int
	var total int64
	for i := range t.Files {
		f := &t.Files[i]
		if f.SHA256 != "" {
			continue
		}
		if sha, ok := c.Lookup(ctx, f.Want); ok {
			f.SHA256 = sha
			continue
		}
		need = append(need, i)
		total += f.Want.Size
	}
	if len(need) == 0 {
		progress(0, 0)
		return nil
	}
	var mu sync.Mutex
	var done int64
	last := time.Time{}
	report := func(n int64) {
		mu.Lock()
		done += n
		d := done
		now := time.Now()
		if now.Sub(last) < 200*time.Millisecond && d < total {
			mu.Unlock()
			return
		}
		last = now
		mu.Unlock()
		progress(d, total)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, len(need))
	var wg sync.WaitGroup
	for _, i := range need {
		wg.Add(1)
		go func(f *TargetFile) { // le pool limite la concurrence réelle (16, dont 6 par hôte)
			defer wg.Done()
			sha, err := c.Fetch(ctx, f.Want, report)
			if err != nil {
				errs <- fmt.Errorf("%s : %w", f.Path, err)
				cancel()
				return
			}
			f.SHA256 = sha
		}(&t.Files[i])
	}
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return err
	}
	progress(total, total)
	return nil
}

// Change : une ligne du plan affiché.
type Change struct {
	Op   string `json:"op"` // add, replace, remove
	Path string `json:"path"`
	Name string `json:"name"`
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
}

// Plan : différences entre l'installation actuelle et la cible. Seuls les fichiers posés par le pack sont
// touchés : le monde, les mods ajoutés à la main et les configurations modifiées restent en place.
type Plan struct {
	Target  Target   `json:"target"`
	Add     int      `json:"add"`
	Replace int      `json:"replace"`
	Remove  int      `json:"remove"`
	Keep    int      `json:"keep"`
	Kept    []string `json:"kept"` // configurations modifiées par l'utilisateur, conservées
	Changes []Change `json:"changes"`
	// opérations (chemins relatifs) : write = à poser depuis le cache, del = à retirer, track = à enregistrer
	Write   []string `json:"write"`
	Del     []string `json:"del"`
	Untrack []string `json:"untrack"`

	files []TargetFile // fichiers de la cible, au chemin réellement posé (mods désactivés compris)
}

const disabledExt = ".disabled"

// placed : fichiers de la cible au chemin où les poser. Un mod que l'utilisateur a désactivé (renommé en
// .jar.disabled) le reste, y compris quand sa nouvelle version change de nom de fichier.
func placed(dir string, inst map[string]store.InstalledFile, files []TargetFile) []TargetFile {
	exists := func(rel string) bool {
		_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
		return err == nil
	}
	off := map[string]bool{} // projets désactivés
	for p, f := range inst {
		if f.ProjectID != "" && strings.HasSuffix(p, ".jar"+disabledExt) && exists(p) {
			off[f.ProjectID] = true
		}
	}
	out := append([]TargetFile(nil), files...)
	for i := range out {
		f := &out[i]
		if !strings.HasSuffix(f.Path, ".jar") || exists(f.Path) {
			continue
		}
		if exists(f.Path+disabledExt) || (f.Meta.ProjectID != "" && off[f.Meta.ProjectID]) {
			f.Path += disabledExt
		}
	}
	return out
}

// Without : la cible sans les mods du pack que l'utilisateur a retirés (« source/projet », ou chemin).
func (t Target) Without(removed []string) Target {
	if len(removed) == 0 {
		return t
	}
	drop := map[string]bool{}
	for _, r := range removed {
		drop[r] = true
	}
	files := t.Files
	t.Files = nil
	for _, f := range files {
		if !drop[ModKey(f.Meta.Source, f.Meta.ProjectID, f.Path)] {
			t.Files = append(t.Files, f)
		}
	}
	return t
}

// ModKey désigne un mod du pack d'une version à l'autre : son projet s'il est connu, son chemin sinon.
func ModKey(source, project, path string) string {
	if project != "" {
		return source + "/" + project
	}
	return strings.TrimSuffix(path, disabledExt)
}

// protected : chemins jamais retirés par une mise à jour.
func protected(world, p string) bool {
	top := strings.SplitN(p, "/", 2)[0]
	_, isWorld := level.Suffix(world, top)
	return isWorld || strings.HasPrefix(top, "world") || top == "logs" || top == "crash-reports" || top == "backups"
}

// Diff calcule le plan. installed : fichiers « pack » enregistrés pour ce serveur ; dir : dossier du serveur.
func Diff(dir string, installed []store.InstalledFile, t *Target) *Plan {
	p := &Plan{Target: *t, Kept: []string{}, Changes: []Change{}}
	inst := map[string]store.InstalledFile{}
	for _, f := range installed {
		if f.Origin == "pack" {
			inst[f.Path] = f
		}
	}
	p.files = placed(dir, inst, t.Files)
	world := level.Name(dir)
	diskHash := func(rel string) string {
		h, err := HashFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return ""
		}
		return h
	}
	name := func(m Meta, rel string) string {
		if m.Name != "" {
			return m.Name
		}
		return filepath.Base(rel)
	}
	seen := map[string]bool{}
	for _, f := range p.files {
		seen[f.Path] = true
		old, had := inst[f.Path]
		cur := diskHash(f.Path)
		switch {
		case cur == f.SHA256: // déjà en place
			p.Keep++
			if !had || old.SHA256 != f.SHA256 {
				p.Write = append(p.Write, f.Path) // rien à écrire de nouveau, mais à enregistrer
			}
		case cur == "": // absent
			p.Add++
			p.Write = append(p.Write, f.Path)
			p.Changes = append(p.Changes, Change{Op: "add", Path: f.Path, Name: name(f.Meta, f.Path), To: f.Meta.Version})
		case f.Config && (!had || cur != old.SHA256): // configuration modifiée par l'utilisateur : conservée
			p.Keep++
			p.Kept = append(p.Kept, f.Path)
		default:
			p.Replace++
			p.Write = append(p.Write, f.Path)
			p.Changes = append(p.Changes, Change{Op: "replace", Path: f.Path, Name: name(f.Meta, f.Path), From: old.Version, To: f.Meta.Version})
		}
	}
	for path, old := range inst {
		if seen[path] {
			continue
		}
		p.Untrack = append(p.Untrack, path)
		cur := diskHash(path)
		if cur == "" || protected(world, path) {
			continue
		}
		if cur != old.SHA256 && !strings.HasSuffix(strings.TrimSuffix(path, disabledExt), ".jar") { // modifié à la main : on le laisse
			p.Kept = append(p.Kept, path)
			continue
		}
		p.Remove++
		p.Del = append(p.Del, path)
		n := old.Name
		if n == "" {
			n = filepath.Base(path)
		}
		p.Changes = append(p.Changes, Change{Op: "remove", Path: path, Name: n, From: old.Version})
	}
	// un mod mis à jour change souvent de nom de fichier : l'ajout et le retrait d'un même projet sont
	// présentés comme un remplacement (les opérations sur les fichiers, elles, ne changent pas)
	removed := map[string]int{}
	for i, c := range p.Changes {
		if c.Op == "remove" {
			if pid := inst[c.Path].ProjectID; pid != "" {
				removed[pid] = i
			}
		}
	}
	targetPID := map[string]string{}
	for _, f := range p.files {
		targetPID[f.Path] = f.Meta.ProjectID
	}
	drop := map[int]bool{}
	for i := range p.Changes {
		c := &p.Changes[i]
		if c.Op != "add" {
			continue
		}
		if j, ok := removed[targetPID[c.Path]]; ok && targetPID[c.Path] != "" && !drop[j] {
			c.Op, c.From = "replace", p.Changes[j].From
			drop[j] = true
			p.Add--
			p.Remove--
			p.Replace++
		}
	}
	if len(drop) > 0 {
		kept := p.Changes[:0]
		for i, c := range p.Changes {
			if !drop[i] {
				kept = append(kept, c)
			}
		}
		p.Changes = kept
	}
	order := map[string]int{"add": 0, "replace": 1, "remove": 2}
	sort.Slice(p.Changes, func(i, j int) bool {
		a, b := p.Changes[i], p.Changes[j]
		if order[a.Op] != order[b.Op] {
			return order[a.Op] < order[b.Op]
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	sort.Strings(p.Kept)
	return p
}

// Apply pose le plan dans dir (Plan.Begin a écrit le journal). Chaque fichier remplacé ou retiré est d'abord
// déplacé dans rollbackDir ; en cas d'échec, Recover remet tout en place. Renvoie les enregistrements à faire
// en base.
func (c *CAS) Apply(ctx context.Context, dir, rollbackDir string, p *Plan) (put []store.InstalledFile, err error) {
	if err := os.MkdirAll(rollbackDir, 0o755); err != nil {
		return nil, err
	}
	files := map[string]TargetFile{}
	if p.files == nil {
		p.files = p.Target.Files
	}
	for _, f := range p.files {
		files[f.Path] = f
	}
	stash := func(rel string) error {
		src := filepath.Join(dir, filepath.FromSlash(rel))
		if _, err := os.Lstat(src); err != nil {
			return nil // absent : rien à sauver
		}
		dst := filepath.Join(rollbackDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.Rename(src, dst)
	}
	for _, rel := range p.Del {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err := stash(rel); err != nil {
			return nil, err
		}
	}
	for _, rel := range p.Write {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		f, ok := files[rel]
		if !ok || f.SHA256 == "" {
			return nil, fmt.Errorf("%s : fichier absent du cache", rel)
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if h, _ := HashFile(dst); h == f.SHA256 { // déjà en place : seulement enregistré
			put = append(put, installed(f))
			continue
		}
		if err := stash(rel); err != nil {
			return nil, err
		}
		if err := c.Link(f.SHA256, dst); err != nil {
			return nil, err
		}
		put = append(put, installed(f))
	}
	return put, nil
}

func installed(f TargetFile) store.InstalledFile {
	return store.InstalledFile{Path: f.Path, SHA256: f.SHA256, Origin: "pack", Source: f.Meta.Source, ProjectID: f.Meta.ProjectID,
		VersionID: f.Meta.VersionID, Name: f.Meta.Name, Version: f.Meta.Version}
}

// ErrManual : fichiers que l'éditeur interdit de télécharger par l'API (CurseForge).
type ErrManual struct {
	Files []string
	Items []ManualFile // modpack : de quoi les demander à l'utilisateur
}

// ManualFile : fichier à télécharger à la main sur la page de son auteur, reconnu ensuite à son empreinte.
type ManualFile struct{ Name, File, URL, SHA1 string }

func (e *ErrManual) Error() string {
	if len(e.Items) > 0 {
		return fmt.Sprintf("%d fichier(s) à déposer vous-même : leur auteur interdit le téléchargement automatique depuis CurseForge. L'espace Contenu donne les liens.", len(e.Items))
	}
	return fmt.Sprintf("%d fichier(s) ne peuvent pas être téléchargés automatiquement (choix de leur auteur sur CurseForge) : %s",
		len(e.Files), strings.Join(e.Files, ", "))
}

var ErrNoKey = errors.New("clé d'API CurseForge absente : un administrateur peut la renseigner dans Craftarr (elle est chiffrée) ou définir CURSEFORGE_API_KEY")
