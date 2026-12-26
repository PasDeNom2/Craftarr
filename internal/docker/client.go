// Package docker est un client minimal de l'API Docker Engine (version négociée), limité à ce dont Craftarr a
// besoin : images, réseau, conteneurs, journaux et flux d'événements. Pas de SDK officiel : il pèse
// plusieurs Mo et tire des dizaines de dépendances pour quelques appels HTTP.
package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxAPI : version de l'API visée. Un démon plus ancien (Debian 12 : 1.41) ou qui a abandonné cette
// version (minimum plus récent) impose la sienne : elle est négociée à la première requête.
const maxAPI = "1.43"

// ErrNotFound : conteneur, image ou réseau inexistant (HTTP 404).
var ErrNotFound = errors.New("objet Docker introuvable")

// Error : réponse d'erreur du démon.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("docker %d : %s", e.Status, e.Message) }

func (e *Error) Is(target error) bool {
	return target == ErrNotFound && e.Status == http.StatusNotFound
}

type Client struct {
	http *http.Client // requêtes courtes
	long *http.Client // flux (journaux, événements, téléchargement d'images) : sans délai global
	base string

	mu  sync.Mutex
	api string // préfixe négocié (« /v1.41 »), vide tant que le démon n'a pas répondu
}

// New crée un client pour host : tcp://hôte:port, unix:///chemin/docker.sock ou vide (socket Unix par défaut).
func New(host string) (*Client, error) {
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	u, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("DOCKER_HOST invalide : %w", err)
	}
	var dial func(ctx context.Context, _, _ string) (net.Conn, error)
	base := "http://docker"
	switch u.Scheme {
	case "unix":
		path := u.Path
		dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		}
	case "tcp", "http":
		base = "http://" + u.Host
	default:
		return nil, fmt.Errorf("DOCKER_HOST : schéma %q non pris en charge (tcp:// ou unix://)", u.Scheme)
	}
	tr := &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: 90 * time.Second, DisableCompression: true}
	if dial != nil {
		tr.DialContext = dial
	}
	return &Client{
		http: &http.Client{Transport: tr, Timeout: 60 * time.Second},
		long: &http.Client{Transport: tr},
		base: base,
	}, nil
}

// prefix renvoie le préfixe de version, négocié une fois avec le démon.
func (c *Client) prefix(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.api != "" {
		return c.api, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/version", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var v struct{ ApiVersion, MinAPIVersion string }
	if resp.StatusCode != http.StatusOK {
		return "", &Error{Status: resp.StatusCode, Message: "version de l'API Docker illisible"}
	}
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", fmt.Errorf("version de l'API Docker illisible : %w", err)
	}
	c.api = "/v" + pickAPI(v.ApiVersion, v.MinAPIVersion)
	return c.api, nil
}

// pickAPI choisit la version à employer selon celles que le démon accepte.
func pickAPI(server, min string) string {
	switch {
	case server != "" && apiLess(server, maxAPI):
		return server
	case min != "" && apiLess(maxAPI, min):
		return min
	}
	return maxAPI
}

// apiLess compare deux versions « 1.43 » numériquement.
func apiLess(a, b string) bool {
	var a1, a2, b1, b2 int
	fmt.Sscanf(a, "%d.%d", &a1, &a2)
	fmt.Sscanf(b, "%d.%d", &b1, &b2)
	return a1 < b1 || a1 == b1 && a2 < b2
}

func (c *Client) do(ctx context.Context, cl *http.Client, method, path string, q url.Values, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	api, err := c.prefix(ctx)
	if err != nil {
		return nil, err
	}
	u := c.base + api + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		var e struct{ Message string }
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if json.Unmarshal(b, &e) != nil || e.Message == "" {
			e.Message = strings.TrimSpace(string(b))
		}
		return nil, &Error{Status: resp.StatusCode, Message: e.Message}
	}
	return resp, nil
}

// call exécute une requête courte et décode la réponse JSON dans out (si non nil).
func (c *Client) call(ctx context.Context, method, path string, q url.Values, body, out any) error {
	resp, err := c.do(ctx, c.http, method, path, q, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// ---- système ----

type Info struct {
	ServerVersion string
	MemTotal      int64
	NCPU          int
	OSType        string
}

func (c *Client) Info(ctx context.Context) (*Info, error) {
	var i Info
	return &i, c.call(ctx, http.MethodGet, "/info", nil, nil, &i)
}

// ---- images ----

// HasImage indique si l'image est présente localement.
func (c *Client) HasImage(ctx context.Context, ref string) (bool, error) {
	err := c.call(ctx, http.MethodGet, "/images/"+ref+"/json", nil, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// PullProgress : avancement agrégé d'un téléchargement d'image (octets de toutes les couches).
type PullProgress struct {
	Done, Total int64
	Status      string
}

// Pull télécharge une image et rapporte l'avancement (au plus une fois toutes les 250 ms).
func (c *Client) Pull(ctx context.Context, ref string, progress func(PullProgress)) error {
	img, tag := ref, "latest"
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		img, tag = ref[:i], ref[i+1:]
	}
	resp, err := c.do(ctx, c.long, http.MethodPost, "/images/create", url.Values{"fromImage": {img}, "tag": {tag}}, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	type layer struct{ cur, tot int64 }
	layers := map[string]*layer{}
	var last time.Time
	dec := json.NewDecoder(resp.Body)
	for {
		var m struct {
			ID             string `json:"id"`
			Status         string `json:"status"`
			Error          string `json:"error"`
			ProgressDetail struct {
				Current int64 `json:"current"`
				Total   int64 `json:"total"`
			} `json:"progressDetail"`
		}
		if err := dec.Decode(&m); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
		if m.ID != "" && m.Status == "Downloading" && m.ProgressDetail.Total > 0 {
			layers[m.ID] = &layer{m.ProgressDetail.Current, m.ProgressDetail.Total}
		} else if l := layers[m.ID]; l != nil && (m.Status == "Download complete" || m.Status == "Pull complete") {
			l.cur = l.tot
		}
		if progress != nil && time.Since(last) > 250*time.Millisecond {
			last = time.Now()
			var p PullProgress
			for _, l := range layers {
				p.Done += l.cur
				p.Total += l.tot
			}
			p.Status = m.Status
			progress(p)
		}
	}
	return nil
}

// ---- réseau ----

// EnsureNetwork crée le réseau bridge s'il n'existe pas.
func (c *Client) EnsureNetwork(ctx context.Context, name string) error {
	err := c.call(ctx, http.MethodGet, "/networks/"+name, nil, nil, nil)
	if !errors.Is(err, ErrNotFound) {
		return err
	}
	err = c.call(ctx, http.MethodPost, "/networks/create", nil, map[string]any{"Name": name, "Driver": "bridge"}, nil)
	var de *Error
	if errors.As(err, &de) && de.Status == http.StatusConflict {
		return nil // créé entre-temps
	}
	return err
}

// ---- conteneurs ----

type PortBinding struct {
	HostIP   string `json:"HostIp,omitempty"`
	HostPort string `json:"HostPort"`
}

type Mount struct {
	Type   string `json:"Type"`
	Source string `json:"Source"`
	Target string `json:"Target"`
}

type RestartPolicy struct {
	Name              string `json:"Name"`
	MaximumRetryCount int    `json:"MaximumRetryCount,omitempty"`
}

type HostConfig struct {
	Mounts        []Mount                  `json:"Mounts,omitempty"`
	PortBindings  map[string][]PortBinding `json:"PortBindings,omitempty"`
	RestartPolicy RestartPolicy            `json:"RestartPolicy"`
	Memory        int64                    `json:"Memory,omitempty"`
	NetworkMode   string                   `json:"NetworkMode,omitempty"`
	Init          bool                     `json:"Init,omitempty"`
	AutoRemove    bool                     `json:"AutoRemove,omitempty"`
	SecurityOpt   []string                 `json:"SecurityOpt,omitempty"`
	LogConfig     *LogConfig               `json:"LogConfig,omitempty"`
}

// LogConfig : sans limite, le journal d'un conteneur finit par remplir le disque.
type LogConfig struct {
	Type   string            `json:"Type"`
	Config map[string]string `json:"Config"`
}

// BoundedLogs : trois fichiers de 20 Mo au plus.
func BoundedLogs() *LogConfig {
	return &LogConfig{"json-file", map[string]string{"max-size": "20m", "max-file": "3"}}
}

type CreateSpec struct {
	Image        string              `json:"Image"`
	Entrypoint   []string            `json:"Entrypoint,omitempty"`
	Cmd          []string            `json:"Cmd,omitempty"`
	WorkingDir   string              `json:"WorkingDir,omitempty"`
	Env          []string            `json:"Env,omitempty"`
	Labels       map[string]string   `json:"Labels,omitempty"`
	ExposedPorts map[string]struct{} `json:"ExposedPorts,omitempty"`
	StopTimeout  int                 `json:"StopTimeout,omitempty"`
	Tty          bool                `json:"Tty"`
	OpenStdin    bool                `json:"OpenStdin"`
	HostConfig   HostConfig          `json:"HostConfig"`
}

func (c *Client) CreateContainer(ctx context.Context, name string, spec *CreateSpec) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, spec, &out)
	return out.ID, err
}

func (c *Client) StartContainer(ctx context.Context, id string) error {
	err := c.call(ctx, http.MethodPost, "/containers/"+id+"/start", nil, nil, nil)
	var de *Error
	if errors.As(err, &de) && de.Status == http.StatusNotModified {
		return nil
	}
	return err
}

// StopContainer envoie SIGTERM puis SIGKILL après timeout. La requête dure jusqu'à l'arrêt effectif.
func (c *Client) StopContainer(ctx context.Context, id string, timeout time.Duration) error {
	q := url.Values{"t": {strconv.Itoa(int(timeout.Seconds()))}}
	resp, err := c.do(ctx, c.long, http.MethodPost, "/containers/"+id+"/stop", q, nil)
	var de *Error
	if errors.As(err, &de) && de.Status == http.StatusNotModified {
		return nil
	}
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// KillContainer envoie SIGKILL (sans effet si le conteneur est déjà arrêté).
func (c *Client) KillContainer(ctx context.Context, id string) error {
	err := c.call(ctx, http.MethodPost, "/containers/"+id+"/kill", nil, nil, nil)
	var de *Error
	if errors.As(err, &de) && de.Status == http.StatusConflict {
		return nil
	}
	return err
}

func (c *Client) RemoveContainer(ctx context.Context, id string) error {
	err := c.call(ctx, http.MethodDelete, "/containers/"+id, url.Values{"force": {"true"}, "v": {"true"}}, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

type ContainerState struct {
	Status     string // created, running, paused, restarting, removing, exited, dead
	Running    bool
	OOMKilled  bool
	ExitCode   int
	StartedAt  time.Time
	FinishedAt time.Time
	Health     *struct{ Status string }
}

type ContainerJSON struct {
	ID     string `json:"Id"`
	Name   string
	State  ContainerState
	Config struct {
		Image  string
		Labels map[string]string
	}
	Mounts []struct{ Source, Destination string }
}

func (c *Client) InspectContainer(ctx context.Context, id string) (*ContainerJSON, error) {
	var out ContainerJSON
	if err := c.call(ctx, http.MethodGet, "/containers/"+id+"/json", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type ContainerSummary struct {
	ID     string `json:"Id"`
	Names  []string
	State  string
	Labels map[string]string
	Ports  []PublishedPort
}

// PublishedPort : port de la machine relié à un conteneur en marche (0 : port non publié).
type PublishedPort struct{ PublicPort int }

// PortTaken : le démarrage a échoué parce qu'un port publié est déjà pris, ou réservé par Windows.
func PortTaken(err error) bool {
	return err != nil && slices.ContainsFunc([]string{"port is already allocated", "address already in use", "ports are not available",
		"Only one usage of each socket address", "forbidden by its access permissions"}, func(s string) bool { return strings.Contains(err.Error(), s) })
}

// ListContainers liste tous les conteneurs (arrêtés compris) portant le label donné.
func (c *Client) ListContainers(ctx context.Context, label string) ([]ContainerSummary, error) {
	f, _ := json.Marshal(map[string][]string{"label": {label}})
	var out []ContainerSummary
	err := c.call(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"true"}, "filters": {string(f)}}, nil, &out)
	return out, err
}

// ---- journaux ----

// Logs suit la sortie d'un conteneur (stdout + stderr) et appelle line pour chaque ligne complète, avec l'heure notée par Docker.
// tail : nombre de lignes passées à relire (0 = aucune, négatif = toutes). Retourne quand le conteneur s'arrête ou ctx expire.
func (c *Client) Logs(ctx context.Context, id string, tail int, since time.Time, line func(time.Time, string)) error {
	t := "all"
	if tail >= 0 {
		t = strconv.Itoa(tail)
	}
	q := url.Values{"follow": {"true"}, "stdout": {"true"}, "stderr": {"true"}, "timestamps": {"true"}, "tail": {t}}
	if !since.IsZero() {
		q.Set("since", fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond()))
	}
	resp, err := c.do(ctx, c.long, http.MethodGet, "/containers/"+id+"/logs", q, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var r io.Reader = resp.Body
	if resp.Header.Get("Content-Type") != "application/vnd.docker.raw-stream" {
		r = demux(resp.Body) // sans TTY, Docker multiplexe stdout/stderr avec un en-tête de 8 octets
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l, at := strings.TrimRight(sc.Text(), "\r"), time.Now()
		if head, rest, _ := strings.Cut(l, " "); len(head) >= 20 {
			if t, err := time.Parse(time.RFC3339Nano, head); err == nil {
				l, at = rest, t
			}
		}
		line(at, l)
	}
	return sc.Err()
}

// demux retire les en-têtes de trames [flux, 0, 0, 0, taille sur 4 octets] du flux multiplexé.
func demux(src io.Reader) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		br := bufio.NewReaderSize(src, 32<<10)
		hdr := make([]byte, 8)
		for {
			if _, err := io.ReadFull(br, hdr); err != nil {
				pw.CloseWithError(err)
				return
			}
			n := int64(binary.BigEndian.Uint32(hdr[4:]))
			if _, err := io.CopyN(pw, br, n); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
	}()
	return pr
}

// ---- événements ----

// ---- mesures ----

// Sample : une mesure du conteneur. CPU est la fraction de la machine entière (0..1), Cores le nombre de
// cœurs vus par Docker ; Mem exclut le cache de fichiers (comme `docker stats`) ; Rx/Tx en octets/s.
type Sample struct {
	CPU      float64
	Cores    int
	Mem      int64
	MemLimit int64
	Rx, Tx   float64
}

type statsJSON struct {
	Read     time.Time `json:"read"`
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs  int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	MemoryStats struct {
		Usage int64            `json:"usage"`
		Limit int64            `json:"limit"`
		Stats map[string]int64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		Rx int64 `json:"rx_bytes"`
		Tx int64 `json:"tx_bytes"`
	} `json:"networks"`
}

// Stats suit les mesures d'un conteneur (une par seconde, au rythme de Docker) jusqu'à l'annulation
// ou l'arrêt du conteneur.
func (c *Client) Stats(ctx context.Context, id string, fn func(Sample)) error {
	resp, err := c.do(ctx, c.long, http.MethodGet, "/containers/"+id+"/stats", url.Values{"stream": {"true"}}, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	var prev *statsJSON
	for {
		var s statsJSON
		if err := dec.Decode(&s); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if s.Read.IsZero() || s.CPUStats.SystemUsage == 0 { // conteneur arrêté : mesures vides
			prev = nil
			continue
		}
		if prev != nil {
			fn(sampleOf(prev, &s))
		}
		prev = &s
	}
}

// Meter mesure un conteneur à la demande : chaque Read rend la moyenne depuis le précédent.
type Meter struct {
	id   string
	prev *statsJSON
}

// Read : ok est faux au premier relevé (rien à quoi comparer) et si le conteneur ne tourne pas.
func (mt *Meter) Read(ctx context.Context, c *Client, id string) (s Sample, ok bool, err error) {
	var cur statsJSON
	if err := c.call(ctx, http.MethodGet, "/containers/"+id+"/stats", url.Values{"stream": {"false"}, "one-shot": {"true"}}, nil, &cur); err != nil {
		mt.prev = nil
		return Sample{}, false, err
	}
	if cur.Read.IsZero() || cur.CPUStats.SystemUsage == 0 {
		mt.prev = nil
		return Sample{}, false, nil
	}
	prev := mt.prev
	if mt.id != id {
		prev = nil
	}
	mt.id, mt.prev = id, &cur
	if prev == nil {
		return Sample{}, false, nil
	}
	return sampleOf(prev, &cur), true, nil
}

func sampleOf(a, b *statsJSON) Sample {
	out := Sample{Cores: b.CPUStats.OnlineCPUs, MemLimit: b.MemoryStats.Limit}
	if dc, ds := float64(b.CPUStats.CPUUsage.TotalUsage)-float64(a.CPUStats.CPUUsage.TotalUsage),
		float64(b.CPUStats.SystemUsage)-float64(a.CPUStats.SystemUsage); dc > 0 && ds > 0 {
		out.CPU = min(1, dc/ds)
	}
	cache := b.MemoryStats.Stats["inactive_file"]                // cgroup v2
	if v, ok := b.MemoryStats.Stats["total_inactive_file"]; ok { // cgroup v1
		cache = v
	}
	out.Mem = max(0, b.MemoryStats.Usage-cache)
	if dt := b.Read.Sub(a.Read).Seconds(); dt > 0 {
		var rx, tx int64
		for k, n := range b.Networks {
			if p, ok := a.Networks[k]; ok {
				rx += n.Rx - p.Rx
				tx += n.Tx - p.Tx
			}
		}
		out.Rx, out.Tx = max(0, float64(rx)/dt), max(0, float64(tx)/dt)
	}
	return out
}

type Event struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	TimeNano int64 `json:"timeNano"`
}

// Events suit les événements des conteneurs portant le label donné, jusqu'à l'erreur ou l'annulation.
// since rejoue les événements survenus depuis cet instant (aucun n'est perdu pendant une resynchronisation).
func (c *Client) Events(ctx context.Context, label string, since time.Time, fn func(Event)) error {
	f, _ := json.Marshal(map[string][]string{"type": {"container"}, "label": {label}})
	q := url.Values{"filters": {string(f)}}
	if !since.IsZero() {
		q.Set("since", fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond()))
	}
	resp, err := c.do(ctx, c.long, http.MethodGet, "/events", q, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var e Event
		if err := dec.Decode(&e); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		fn(e)
	}
}
