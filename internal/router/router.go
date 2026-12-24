// Package router : un seul port public pour tous les serveurs, distingués par leur sous-domaine. Craftarr crée et
// surveille un conteneur mc-router ; il lui donne les routes par son API, et reçoit de lui les demandes de réveil
// des serveurs mis en veille.
package router

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/docker"
	"github.com/craftarr/craftarr/v2/internal/i18n"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const (
	image   = "itzg/mc-router:1.55.0"
	label   = "craftarr.router"
	apiPort = "25564"
)

var (
	domainRe = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:[a-z]{2,63}|xn--[a-z0-9-]{2,59})$`)
	hostRe   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
)

// ValidDomain : « mc.exemple.fr » ou « mc.lan ».
func ValidDomain(d string) bool { return len(d) <= 253 && domainRe.MatchString(d) }

// ValidHost : un seul nom, en minuscules.
func ValidHost(h string) bool { return hostRe.MatchString(h) }

// Host : sous-domaine d'un serveur (son nom court par défaut).
func Host(s *store.Server) string {
	if s.Extras.Subdomain != "" {
		return s.Extras.Subdomain
	}
	return strings.Trim(s.Slug[:min(63, len(s.Slug))], "-")
}

// Address : adresse à donner aux joueurs, vide si le routeur est désactivé.
func Address(c store.RouterConfig, s *store.Server) string {
	if !c.Enabled {
		return ""
	}
	a := Host(s) + "." + c.Domain
	if c.Port != 25565 {
		a += ":" + strconv.Itoa(c.Port)
	}
	return a
}

type Service struct {
	st      *store.Store
	dk      *docker.Client
	mgr     *servers.Manager
	log     *slog.Logger
	name    string // nom du conteneur
	network string
	self    string // adresse de Craftarr vue du réseau Docker
	token   string
	kick    chan struct{}
	http    *http.Client

	mu    sync.Mutex
	state string // off, starting, running, error
	msg   string
}

func New(st *store.Store, dk *docker.Client, mgr *servers.Manager, name, network, self string, key []byte, log *slog.Logger) *Service {
	h := sha256.Sum256(append([]byte("routeur\x00"), key...))
	return &Service{st: st, dk: dk, mgr: mgr, log: log, name: name + "-mc-router", network: network, self: self, token: hex.EncodeToString(h[:16]),
		kick: make(chan struct{}, 1), http: &http.Client{Timeout: 5 * time.Second}, state: "off"}
}

// Kick applique sans attendre un changement (serveur créé, renommé, réglages du routeur).
func (s *Service) Kick() {
	if s == nil {
		return
	}
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// State : off, starting, running ou error, avec le détail de l'erreur.
func (s *Service) State() (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.msg
}

func (s *Service) set(state, msg string) {
	s.mu.Lock()
	changed := s.state != state || s.msg != msg
	s.state, s.msg = state, msg
	s.mu.Unlock()
	if changed && state == "error" {
		s.log.Warn("routeur de sous-domaines", "err", msg)
	}
}

func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if err := s.sync(ctx); err != nil && ctx.Err() == nil {
			s.set("error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
		case <-t.C:
		}
	}
}

func (s *Service) spec(c store.RouterConfig) *docker.CreateSpec {
	env := []string{"PORT=25565", "API_BINDING=0.0.0.0:" + apiPort, "CONNECTION_RATE_LIMIT=20",
		"AUTO_SCALE_UP=true", "AUTO_SCALE_WEBHOOK_URL=" + s.self + "/api/router/wake",
		"AUTO_SCALE_WEBHOOK_HEADERS=X-Craftarr=1,X-Craftarr-Router=" + s.token,
		"AUTO_SCALE_WEBHOOK_WAKE_TIMEOUT=10s",
		"AUTO_SCALE_ASLEEP_MOTD=§7" + i18n.T("Serveur arrêté ou en veille"),
		"AUTO_SCALE_WAKE_KICK_MESSAGE=" + i18n.T("Le serveur n'est pas en ligne. S'il était en veille, il démarre : réessayez dans une minute.")}
	spec := &docker.CreateSpec{Image: image, Env: env, ExposedPorts: map[string]struct{}{"25565/tcp": {}},
		HostConfig: docker.HostConfig{
			PortBindings:  map[string][]docker.PortBinding{"25565/tcp": {{HostPort: strconv.Itoa(c.Port)}}},
			RestartPolicy: docker.RestartPolicy{Name: "unless-stopped"},
			Memory:        64 << 20,
			NetworkMode:   s.network,
			LogConfig:     docker.BoundedLogs(),
		}}
	b, _ := json.Marshal(spec)
	h := sha256.Sum256(b)
	spec.Labels = map[string]string{label: hex.EncodeToString(h[:8])}
	return spec
}

func (s *Service) sync(ctx context.Context) error {
	c, err := s.st.Router(ctx)
	if err != nil {
		return err
	}
	cur, err := s.dk.InspectContainer(ctx, s.name)
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		if !c.Enabled { // Docker injoignable : signalé ailleurs
			return nil
		}
		return err
	}
	exists := err == nil
	if exists && cur.Config.Labels[label] == "" {
		return fmt.Errorf("un conteneur nommé %s existe déjà et n'appartient pas à Craftarr", s.name)
	}
	if !c.Enabled {
		if exists {
			if err := s.dk.RemoveContainer(ctx, cur.ID); err != nil {
				return err
			}
		}
		s.set("off", "")
		return nil
	}
	spec := s.spec(c)
	id := ""
	if exists {
		id = cur.ID
	}
	if exists && cur.Config.Labels[label] != spec.Labels[label] {
		if err := s.dk.RemoveContainer(ctx, id); err != nil {
			return err
		}
		exists = false
	}
	if !exists {
		s.set("starting", "")
		if ok, err := s.dk.HasImage(ctx, image); err != nil {
			return err
		} else if !ok {
			if err := s.dk.Pull(ctx, image, func(docker.PullProgress) {}); err != nil {
				return fmt.Errorf("téléchargement du routeur : %w", err)
			}
		}
		if err := s.dk.EnsureNetwork(ctx, s.network); err != nil {
			return err
		}
		if id, err = s.dk.CreateContainer(ctx, s.name, spec); err != nil {
			return err
		}
	}
	if !exists || !cur.State.Running {
		if err := s.dk.StartContainer(ctx, id); err != nil {
			if strings.Contains(err.Error(), "port is already allocated") || strings.Contains(err.Error(), "address already in use") {
				return fmt.Errorf("le port %d est déjà utilisé par un autre programme", c.Port)
			}
			return err
		}
	}
	list, err := s.st.ListServers(ctx)
	if err != nil {
		return err
	}
	want := map[string]string{}
	for _, sv := range list {
		want[Host(sv)+"."+c.Domain] = "craftarr-" + sv.Slug + ":25565"
	}
	for i := 0; ; i++ { // le routeur met un instant à écouter
		if err = s.routes(ctx, "http://"+s.name+":"+apiPort, want); err == nil || i == 5 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if err != nil {
		return fmt.Errorf("le routeur ne répond pas : %w", err)
	}
	s.set("running", "")
	return nil
}

// routes met la table du routeur en accord avec want (nom complet → conteneur:port).
func (s *Service) routes(ctx context.Context, base string, want map[string]string) error {
	have := map[string]struct {
		Backend string `json:"backend"`
	}{}
	if err := s.call(ctx, http.MethodGet, base+"/routes", nil, &have); err != nil {
		return err
	}
	for h, r := range have {
		if want[h] != r.Backend {
			if err := s.call(ctx, http.MethodDelete, base+"/routes/"+url.PathEscape(h), nil, nil); err != nil {
				return err
			}
		}
	}
	for h, b := range want {
		if have[h].Backend != b {
			if err := s.call(ctx, http.MethodPost, base+"/routes", map[string]string{"serverAddress": h, "backend": b}, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) call(ctx context.Context, method, u string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s : HTTP %d", method, req.URL.Path, resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// Token : secret que le routeur joint à ses demandes.
func (s *Service) Token() string { return s.token }

// Wake démarre le serveur visé s'il s'était arrêté tout seul, faute de joueurs. Un serveur arrêté à la main le
// reste : un inconnu ne doit pas pouvoir le lancer.
func (s *Service) Wake(ctx context.Context, backend string) error {
	list, err := s.st.ListServers(ctx)
	if err != nil {
		return err
	}
	for _, sv := range list {
		if "craftarr-"+sv.Slug+":25565" != backend {
			continue
		}
		st, err := s.mgr.Status(sv.ID)
		if err != nil {
			return err
		}
		if st.State == servers.Stopped && st.Asleep {
			s.log.Info("réveil à la connexion d'un joueur", "serveur", sv.Slug)
			return s.mgr.Start(ctx, sv.ID)
		}
		return nil
	}
	return nil
}
