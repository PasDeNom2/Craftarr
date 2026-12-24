// Package selfupdate met Craftarr à jour depuis l'interface.
//
// Les versions sont les étiquettes X.Y.Z du dépôt officiel. Craftarr ne peut pas se remplacer lui-même (son
// arrêt couperait l'opération) : un conteneur temporaire exécute update.sh et note son avancement dans
// <données>/update, relu par l'interface dès que la nouvelle version répond.
package selfupdate

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/docker"
)

const (
	repo        = "PasDeNom2/Craftarr"
	gitURL      = "https://github.com/" + repo + ".git"
	helperImage = "docker:29-cli" // client Docker, Compose, buildx et git
	helperLabel = "craftarr.updater"
	service     = "craftarr"
	checkTTL    = 6 * time.Hour
	retryTTL    = 10 * time.Minute
)

//go:embed update.sh
var script string

// Erreurs montrées telles quelles à l'administrateur.
var (
	ErrRunning  = errors.New("une mise à jour est déjà en cours")
	ErrUpToDate = errors.New("Craftarr est déjà à jour")
	ErrOffline  = errors.New("impossible de joindre GitHub pour vérifier la dernière version")
)

// Unsupported : cette installation ne peut pas se mettre à jour seule.
type Unsupported struct{ Code, Message string }

func (e *Unsupported) Error() string { return e.Message }

type UpdateJob struct {
	State      string `json:"state" enum:"running,done,failed"`
	Step       string `json:"step" enum:"prepare,download,build,restart,done"`
	Code       string `json:"code" doc:"Cause d'un échec : local_changes, diverged, custom_compose, layout, download, build, start, helper, interrupted…"`
	RolledBack bool   `json:"rolledBack" doc:"Après un échec : l'ancienne version est toujours en service"`
	From       string `json:"from"`
	To         string `json:"to"`
	UpdatedAt  int64  `json:"updatedAt"`
}

type AppUpdate struct {
	Current     string     `json:"current"`
	Latest      string     `json:"latest"`
	Available   bool       `json:"available"`
	Notes       string     `json:"notes"`
	PublishedAt string     `json:"publishedAt"`
	CheckedAt   int64      `json:"checkedAt"`
	CheckFailed bool       `json:"checkFailed"`
	Unsupported string     `json:"unsupported" doc:"Pourquoi le bouton n'est pas proposé (vide : il l'est)"`
	Job         *UpdateJob `json:"job,omitempty"`
	Log         []string   `json:"log"`
}

type release struct{ version, notes, published string }

type Service struct {
	Current string // version en service
	API     string // API du dépôt (remplacée dans les tests)
	dir     string // <données>/update
	data    string // dossier des données vu dans le conteneur
	dk      *docker.Client
	pool    *content.Pool
	log     *slog.Logger

	checking sync.Mutex
	mu       sync.Mutex
	rel      release
	checked  time.Time
	failed   bool
	starting bool
}

func New(current, dataDir string, dk *docker.Client, pool *content.Pool, log *slog.Logger) *Service {
	return &Service{Current: current, API: "https://api.github.com/repos/" + repo, dir: filepath.Join(dataDir, "update"), data: dataDir, dk: dk, pool: pool, log: log}
}

var versionRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

// Less compare deux versions X.Y.Z ; une version illisible est la plus petite.
func Less(a, b string) bool {
	x, y := versionRe.FindStringSubmatch(a), versionRe.FindStringSubmatch(b)
	if x == nil || y == nil {
		return x == nil && y != nil
	}
	for i := 1; i < 4; i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m < n
		}
	}
	return false
}

var (
	notesHead = regexp.MustCompile(`(?i)^release\s*:\s*v?[\d.]+\s*(?:[—–-]\s*)?`)
	notesSign = regexp.MustCompile(`(?im)^(co-authored-by|signed-off-by):.*$`)
)

// notesOf : message du commit publié, sans son préfixe ni ses signatures.
func notesOf(msg string) string {
	return strings.TrimSpace(notesSign.ReplaceAllString(notesHead.ReplaceAllString(msg, ""), ""))
}

// Check interroge le dépôt. Un échec est retenu dans l'état, l'ancienne réponse reste valable.
func (s *Service) Check(ctx context.Context) {
	s.checking.Lock()
	defer s.checking.Unlock()
	h := map[string]string{"Accept": "application/vnd.github+json"}
	var tags []struct{ Name string }
	err := s.pool.JSON(ctx, http.MethodGet, s.API+"/tags?per_page=100", nil, h, &tags)
	best := ""
	for _, t := range tags {
		if versionRe.MatchString(t.Name) && (best == "" || Less(best, t.Name)) {
			best = t.Name
		}
	}
	s.mu.Lock()
	rel := s.rel
	s.mu.Unlock()
	if err == nil && best != "" && best != rel.version {
		var c struct {
			Commit struct {
				Message   string
				Committer struct{ Date string }
			}
		}
		if err = s.pool.JSON(ctx, http.MethodGet, s.API+"/commits/"+best, nil, h, &c); err == nil {
			rel = release{best, notesOf(c.Commit.Message), c.Commit.Committer.Date}
		}
	}
	if err != nil {
		s.log.Warn("recherche d'une nouvelle version", "err", err)
	}
	s.mu.Lock()
	s.rel, s.checked, s.failed = rel, time.Now(), err != nil
	s.mu.Unlock()
}

// Status : version en service, dernière version publiée et mise à jour en cours. La réponse est immédiate ;
// une vérification trop ancienne est refaite en arrière-plan.
func (s *Service) Status(ctx context.Context) AppUpdate {
	s.mu.Lock()
	ttl := checkTTL
	if s.failed {
		ttl = retryTTL
	}
	stale, first := time.Since(s.checked) > ttl, s.checked.IsZero()
	s.mu.Unlock()
	if first {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		s.Check(c)
		cancel()
	} else if stale && s.checking.TryLock() {
		s.checking.Unlock()
		go func() {
			c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			s.Check(c)
		}()
	}
	s.mu.Lock()
	out := AppUpdate{Current: s.Current, Latest: strings.TrimPrefix(s.rel.version, "v"), Notes: s.rel.notes, PublishedAt: s.rel.published,
		CheckFailed: s.failed, Available: s.rel.version != "" && Less(s.Current, s.rel.version), Log: []string{}}
	if !s.checked.IsZero() {
		out.CheckedAt = s.checked.UnixMilli()
	}
	s.mu.Unlock()
	if _, err := s.find(ctx); err != nil {
		out.Unsupported = err.Error()
	}
	if out.Job = s.job(ctx); out.Job != nil {
		out.Log = s.tail(60)
	}
	return out
}

// ---- installation en place ----

type place struct {
	dir, data, v1, project, socket string
	windows                        bool
}

var (
	composeFile = regexp.MustCompile(`^docker-compose(\.override)?\.ya?ml$`)
	winPath     = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
)

// find retrouve l'installation d'après les étiquettes que Docker Compose pose sur notre conteneur.
func (s *Service) find(ctx context.Context) (*place, error) {
	if s.dk == nil {
		return nil, &Unsupported{"not_docker", "Craftarr ne tourne pas dans Docker."}
	}
	me, err := s.dk.Self(ctx)
	if err != nil {
		if errors.Is(err, docker.ErrNotFound) {
			return nil, &Unsupported{"not_docker", "Craftarr ne tourne pas dans Docker."}
		}
		return nil, &Unsupported{"docker", "Docker ne répond pas."}
	}
	l := me.Config.Labels
	own := l["craftarr.install-dir"] // posée par une mise à jour précédente sous Windows
	p := &place{dir: own, data: me.MountSource(s.data), v1: me.MountSource("/v1"), project: l["com.docker.compose.project"], socket: "/var/run/docker.sock"}
	if own == "" {
		p.dir = l["com.docker.compose.project.working_dir"]
		for _, f := range strings.Split(l["com.docker.compose.project.config_files"], ",") {
			if f = f[strings.LastIndexAny(f, `/\`)+1:]; f != "" && !composeFile.MatchString(f) {
				return nil, &Unsupported{"custom_compose", "Cette installation utilise ses propres fichiers Compose."}
			}
		}
	}
	if p.project == "" || p.dir == "" || p.data == "" || l["com.docker.compose.service"] != service {
		return nil, &Unsupported{"not_compose", "Craftarr n'a pas été installé avec Docker Compose."}
	}
	p.windows = winPath.MatchString(p.dir)
	// socket réelle : différente de /var/run/docker.sock avec Docker « rootless »
	if list, err := s.dk.ListContainers(ctx, "com.docker.compose.project="+p.project); err == nil {
		for _, c := range list {
			if c.Labels["com.docker.compose.service"] == "docker-proxy" {
				if j, err := s.dk.InspectContainer(ctx, c.ID); err == nil && j.MountSource("/var/run/docker.sock") != "" {
					p.socket = j.MountSource("/var/run/docker.sock")
				}
			}
		}
	}
	return p, nil
}

func (s *Service) spec(p *place, from, tag string) *docker.CreateSpec {
	dir := p.dir // Linux et macOS : même chemin des deux côtés, « ./craftarr-data » garde son sens pour Compose
	env := []string{}
	if p.windows {
		dir = "/craftarr"
		env = append(env, "UPD_WIN_DIR="+p.dir, "UPD_WIN_DATA="+p.data, "UPD_WIN_V1="+p.v1)
	}
	env = append(env, "UPD_DIR="+dir, "UPD_DATA=/craftarr-data", "UPD_STATE=/craftarr-data/update", "UPD_PROJECT="+p.project,
		"UPD_REPO="+gitURL, "UPD_FROM="+from, "UPD_TAG="+tag, "UPD_TO="+strings.TrimPrefix(tag, "v"))
	bind := func(src, dst string) docker.Mount { return docker.Mount{Type: "bind", Source: src, Target: dst} }
	return &docker.CreateSpec{
		Image: helperImage, Entrypoint: []string{"sh", "-c", script}, Cmd: []string{}, WorkingDir: "/tmp", Env: env,
		Labels: map[string]string{helperLabel: p.project},
		HostConfig: docker.HostConfig{
			AutoRemove: true, SecurityOpt: []string{"label=disable"}, // SELinux : accès au dossier d'installation
			Mounts: []docker.Mount{bind(p.dir, dir), bind(p.data, "/craftarr-data"), bind(p.socket, "/var/run/docker.sock")},
		},
	}
}

// ---- avancement ----

func (s *Service) read() *UpdateJob {
	b, err := os.ReadFile(filepath.Join(s.dir, "status.json"))
	var j UpdateJob
	if err != nil || json.Unmarshal(b, &j) != nil {
		return nil
	}
	return &j
}

func (s *Service) write(j *UpdateJob) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	j.UpdatedAt = time.Now().UnixMilli()
	b, _ := json.Marshal(j)
	tmp := filepath.Join(s.dir, "status.new") // remplacement : le fichier précédent appartient à root
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, "status.json"))
}

func (s *Service) tail(n int) []string {
	b, err := os.ReadFile(filepath.Join(s.dir, "update.log"))
	out := []string{}
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if r := []rune(l); len(r) > 500 {
				l = string(r[:500])
			}
			out = append(out, l)
		}
	}
	return out[max(0, len(out)-n):]
}

// job : mise à jour en cours ou dernière mise à jour. Un conteneur disparu en route vaut un échec.
func (s *Service) job(ctx context.Context) *UpdateJob {
	j := s.read()
	if j == nil || j.State != "running" {
		return j
	}
	s.mu.Lock()
	starting := s.starting
	s.mu.Unlock()
	if starting || s.dk == nil {
		return j
	}
	list, err := s.dk.ListContainers(ctx, helperLabel)
	if err != nil {
		return j // Docker injoignable : on ne conclut rien
	}
	p, err := s.find(ctx)
	if err != nil {
		return j
	}
	for _, c := range list {
		if c.Labels[helperLabel] == p.project && c.State != "exited" && c.State != "dead" {
			return j
		}
	}
	if j = s.read(); j != nil && j.State == "running" { // relu : il a pu finir entre les deux
		j.State, j.Code, j.RolledBack = "failed", "interrupted", false
		_ = s.write(j)
	}
	return j
}

// Start lance la mise à jour vers la dernière version publiée.
func (s *Service) Start(ctx context.Context) (*UpdateJob, error) {
	if j := s.job(ctx); j != nil && j.State == "running" {
		return nil, ErrRunning
	}
	s.mu.Lock()
	if s.starting {
		s.mu.Unlock()
		return nil, ErrRunning
	}
	s.starting = true
	s.mu.Unlock()
	done := func() { s.mu.Lock(); s.starting = false; s.mu.Unlock() }

	s.Check(ctx)
	s.mu.Lock()
	tag, failed := s.rel.version, s.failed
	s.mu.Unlock()
	if failed || tag == "" {
		done()
		return nil, ErrOffline
	}
	if !Less(s.Current, tag) {
		done()
		return nil, ErrUpToDate
	}
	p, err := s.find(ctx)
	if err != nil {
		done()
		return nil, err
	}
	j := &UpdateJob{State: "running", Step: "prepare", From: s.Current, To: strings.TrimPrefix(tag, "v")}
	os.Remove(filepath.Join(s.dir, "update.log"))
	if err := s.write(j); err != nil {
		done()
		return nil, fmt.Errorf("dossier de la mise à jour : %w", err)
	}
	go func() {
		defer done()
		if err := s.launch(context.Background(), p, tag); err != nil {
			s.log.Error("mise à jour de Craftarr", "err", err)
			_ = os.WriteFile(filepath.Join(s.dir, "update.log"), []byte(err.Error()+"\n"), 0o644)
			_ = s.write(&UpdateJob{State: "failed", Step: "prepare", Code: "helper", RolledBack: true, From: j.From, To: j.To})
		}
	}()
	return j, nil
}

func (s *Service) launch(ctx context.Context, p *place, tag string) error {
	ok, err := s.dk.HasImage(ctx, helperImage)
	if err != nil {
		return err
	}
	if !ok {
		if err := s.dk.Pull(ctx, helperImage, nil); err != nil {
			return err
		}
	}
	name := p.project + "-updater"
	if err := s.dk.RemoveContainer(ctx, name); err != nil { // reste d'une mise à jour coupée net
		return err
	}
	id, err := s.dk.CreateContainer(ctx, name, s.spec(p, s.Current, tag))
	if err != nil {
		return err
	}
	s.log.Info("mise à jour de Craftarr", "de", s.Current, "vers", tag)
	return s.dk.StartContainer(ctx, id)
}
