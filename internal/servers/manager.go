// Package servers supervise les serveurs Minecraft : une machine à états par serveur, pilotée par les
// événements Docker (aucune interrogation périodique), un tampon de console par serveur, RCON persistant.
package servers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/craftarr/craftarr/v2/internal/diag"
	"github.com/craftarr/craftarr/v2/internal/docker"
	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/hub"
	"github.com/craftarr/craftarr/v2/internal/rcon"
	"github.com/craftarr/craftarr/v2/internal/secret"
	"github.com/craftarr/craftarr/v2/internal/store"
)

type State string

const (
	Provisioning State = "provisioning" // préparation : image, conteneur
	Stopped      State = "stopped"
	Starting     State = "starting"
	Running      State = "running"
	Stopping     State = "stopping"
	Crashed      State = "crashed"
	Deleting     State = "deleting"
	Error        State = "error"
)

const (
	label       = "craftarr.server-id"
	stopTimeout = 120 * time.Second // un gros monde peut mettre longtemps à sauvegarder
	ringSize    = 10000
	flushEvery  = 50 * time.Millisecond
	crashWindow = 10 * time.Minute
	crashLimit  = 3
)

var (
	ErrBusy       = errors.New("une opération est déjà en cours sur ce serveur")
	ErrNotRunning = errors.New("le serveur n'est pas démarré")
	ErrNotFound   = errors.New("serveur introuvable")
	ErrNoPack     = errors.New("le modpack n'est pas installé : relancez son installation depuis l'onglet Contenu")
)

type Progress struct {
	Phase string `json:"phase"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

// Status : état publié d'un serveur (API et WebSocket).
type Status struct {
	ID        string    `json:"id"`
	State     State     `json:"state"`
	Since     int64     `json:"since"` // horodatage (ms) du dernier changement d'état
	Detail    string    `json:"detail,omitempty"`
	Progress  *Progress `json:"progress,omitempty"`
	StartedAt int64     `json:"startedAt,omitempty"`
	// RestartNeeded : des réglages modifiés s'appliqueront au prochain démarrage.
	RestartNeeded bool `json:"restartNeeded,omitempty"`
	// Asleep : mis en veille faute de joueurs (processus figé si le serveur tourne, arrêté sinon).
	Asleep bool `json:"asleep,omitempty"`
	// Issues : problèmes lus dans la console depuis le dernier lancement, avec les mods en cause.
	Issues  []diag.Issue `json:"issues,omitempty"`
	Players *Players     `json:"players,omitempty"` // connus seulement quand le serveur tourne
}

// Players : joueurs connectés, tenus à jour par les lignes « joined/left the game » de la console
// (et un « list » RCON au démarrage) : aucune interrogation périodique.
type Players struct {
	Online int      `json:"online"`
	Max    int      `json:"max"`
	Names  []string `json:"names"`
}

// statsMsg : mesures en direct d'un serveur (sujet « stats », actif seulement si quelqu'un regarde).
type statsMsg struct {
	T        string  `json:"t"`
	ID       string  `json:"id"`
	CPU      float64 `json:"cpu"` // fraction de la machine (0..1)
	Cores    int     `json:"cores"`
	Mem      int64   `json:"mem"`
	MemLimit int64   `json:"memLimit"`
	Rx       float64 `json:"rx"`
	Tx       float64 `json:"tx"`
}

const statsTopic = "stats"

type Options struct {
	DataDir     string // /data dans le conteneur Craftarr
	HostDataDir string // le même dossier vu par le démon Docker
	Name        string // préfixe des conteneurs (« craftarr »)
	Network     string // réseau Docker partagé avec Craftarr (accès RCON)
	ImagePin    string // version figée de l'image itzg (facultatif)
	TZ          string
}

type Manager struct {
	opt   Options
	st    *store.Store
	dk    *docker.Client
	hub   *hub.Hub
	log   *slog.Logger
	key   []byte
	epoch int64 // change à chaque démarrage de Craftarr : le client repart de zéro pour la console

	mu sync.RWMutex
	rt map[string]*runtime

	dockerMu  sync.Mutex
	dockerErr string
	ctx       context.Context
	statsOn   atomic.Bool
	players   chan PlayerEvent
	// lignes de console sur les joueurs (playerlog.go)
	playerLines chan PlayerLine

	// StayAwake : le serveur ne doit pas se mettre en veille pour l'instant (pré-génération en cours).
	StayAwake func(id string) bool

	// Doctor remédie aux démarrages empêchés par un mod (à fixer avant Run).
	Doctor Doctor

	// Events reçoit démarrages, arrêts et plantages (à fixer avant Run ; ne doit pas bloquer).
	Events events.Sink
}

func (m *Manager) emit(e events.Event) {
	if m.Events != nil {
		e.At = now()
		m.Events(e)
	}
}

// PlayerEvent : joueurs en ligne d'un serveur après un changement (liste vide quand il s'arrête).
type PlayerEvent struct {
	Server string
	Online []string
	UUIDs  map[string]string // nom → UUID, lus dans la console (« UUID of player … is … »)
	At     int64
}

// PlayerEvents : flux ordonné des changements de joueurs en ligne (un seul lecteur).
func (m *Manager) PlayerEvents() <-chan PlayerEvent { return m.players }

type runtime struct {
	m         *Manager
	srv       store.Server
	mu        sync.Mutex
	status    Status
	container string
	ring      *ring
	published uint64
	flushing  bool
	logStop   context.CancelFunc
	logGen    int       // numéro du flux de journaux en cours
	logLast   time.Time // heure de la dernière ligne : reprise après une coupure du flux
	stopping  bool      // arrêt demandé par Craftarr : la sortie qui suit n'est pas un plantage
	oom       bool
	killed    bool // arrêté hors de Craftarr (docker stop, docker kill, Docker Desktop) : Docker ne le relancera pas
	dies      []time.Time
	busy      bool
	reserved  bool // créé par Register : réservé à la tâche d'installation
	rc        *rcon.Client
	statsStop context.CancelFunc
	statsGen  int
	sample    *statsMsg
	uuids     map[string]string
	cfg       string                         // empreinte de configuration du conteneur existant (label craftarr.config)
	jvm       bool                           // l'image a lancé Java : avant, elle ignore les demandes d'arrêt
	autostop  bool                           // l'arrêt qui vient est celui de la mise en veille
	watch     map[*regexp.Regexp]chan string // lignes attendues (WaitLine)
	meter     meter                          // relevé des mesures par minute (metrics.go)
	adopting  bool                           // synchronisation en cours : un serveur déjà en marche n'est pas un démarrage

	scan        diag.Scanner // problèmes connus lus dans la console (startup.go)
	known       map[diag.ModRef]diag.ModRef
	identifying bool
	autopsying  bool
	hung        bool          // démarrage raté dont le processus ne se terminait pas : arrêté par Craftarr
	halted      chan struct{} // Craftarr a renoncé à relancer le serveur (giveUp) ; fermé quand le conteneur est arrêté
	aside       []diag.ModRef // mods désactivés par Craftarr depuis que l'utilisateur a lancé le serveur
	keepAside   bool          // le prochain Start vient de Craftarr

	saveMu sync.Mutex // suspension des écritures du monde (saves.go) ; jamais pris sous mu
	saves  int
}

func New(opt Options, st *store.Store, dk *docker.Client, h *hub.Hub, log *slog.Logger) (*Manager, error) {
	if opt.Network == "" {
		opt.Network = "craftarr"
	}
	key, err := secret.LoadKey(filepath.Join(opt.DataDir, "secret.key"))
	if err != nil {
		return nil, err
	}
	m := &Manager{opt: opt, st: st, dk: dk, hub: h, log: log, key: key, epoch: time.Now().UnixMilli(), rt: map[string]*runtime{}, players: make(chan PlayerEvent, 1024), playerLines: make(chan PlayerLine, 8192)}
	h.Watch(statsTopic, func(active bool) {
		m.statsOn.Store(active)
		go m.syncAllStats() // hors du verrou du hub
	})
	return m, nil
}

// Key : clé maîtresse de l'instance (secrets en base, mots de passe RCON).
func (m *Manager) Key() []byte { return m.key }

func (m *Manager) rconPassword(id string) string {
	h := hmac.New(sha256.New, m.key)
	h.Write([]byte("rcon:" + id))
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// containerName : préfixé par le nom de l'installation, pour que deux Craftarr cohabitent sur une machine.
func (m *Manager) containerName(s *store.Server) string { return m.opt.Name + "-" + s.Slug }

func now() int64 { return time.Now().UnixMilli() }

// ---- démarrage et synchronisation avec Docker ----

// Run charge les serveurs, se synchronise avec Docker puis suit ses événements jusqu'à l'annulation.
// Si Docker est injoignable, il réessaie avec un délai croissant (1 s → 30 s).
func (m *Manager) Run(ctx context.Context) error {
	m.ctx = ctx
	list, err := m.st.ListServers(ctx)
	if err != nil {
		return err
	}
	m.mu.Lock()
	for _, s := range list {
		m.rt[s.ID] = m.newRuntime(*s, Stopped)
	}
	m.mu.Unlock()

	backoff := time.Second
	first := true
	for ctx.Err() == nil {
		t0 := time.Now()
		err := m.sync(ctx, first)
		if err == nil {
			first = false
			m.setDockerErr("")
			backoff = time.Second
			err = m.dk.Events(ctx, label, t0.Add(-time.Second), m.onEvent)
		}
		if ctx.Err() != nil {
			break
		}
		m.setDockerErr("Docker injoignable : " + err.Error())
		m.log.Warn("connexion à Docker perdue", "err", err, "nouvel essai dans", backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
	return nil
}

func (m *Manager) setDockerErr(msg string) {
	m.dockerMu.Lock()
	changed := m.dockerErr != msg
	m.dockerErr = msg
	m.dockerMu.Unlock()
	if changed {
		m.hub.Publish("fleet", "", hub.Encode(map[string]any{"t": "docker", "error": msg}))
	}
	if changed && msg != "" {
		for _, r := range m.runtimes() {
			r.mu.Lock()
			if r.status.State != Provisioning {
				r.setState(Error, msg)
			}
			r.mu.Unlock()
		}
	}
}

// HostInfo : la machine vue par Docker (tableau de bord).
type HostInfo struct {
	Docker    string `json:"docker"`
	CPUs      int    `json:"cpus"`
	MemTotal  int64  `json:"memTotal"`
	DiskTotal int64  `json:"diskTotal" doc:"Disque qui porte les données de Craftarr"`
	DiskFree  int64  `json:"diskFree"`
	TZ        string `json:"tz" doc:"Fuseau horaire des serveurs et des automatisations (vide : UTC)"`
}

func (m *Manager) Host(ctx context.Context) (HostInfo, error) {
	i, err := m.dk.Info(ctx)
	if err != nil {
		return HostInfo{}, err
	}
	h := HostInfo{Docker: i.ServerVersion, CPUs: i.NCPU, MemTotal: i.MemTotal}
	h.DiskTotal, h.DiskFree = m.Disk()
	return h, nil
}

// DockerError : message si Docker est injoignable, vide sinon.
func (m *Manager) DockerError() string {
	m.dockerMu.Lock()
	defer m.dockerMu.Unlock()
	return m.dockerErr
}

// sync aligne l'état mémoire sur les conteneurs existants. Au premier passage, relance les serveurs
// qui doivent tourner (redémarrage de la machine, mise à jour de Craftarr…).
func (m *Manager) sync(ctx context.Context, boot bool) error {
	if err := m.dk.EnsureNetwork(ctx, m.opt.Network); err != nil {
		return err
	}
	list, err := m.dk.ListContainers(ctx, label)
	if err != nil {
		return err
	}
	byServer, cfgOf := map[string]string{}, map[string]string{}
	for _, c := range list {
		byServer[c.Labels[label]] = c.ID
		cfgOf[c.Labels[label]] = c.Labels[cfgLabel]
	}
	for _, r := range m.runtimes() {
		r.mu.Lock()
		if r.status.State == Provisioning || r.status.State == Deleting {
			r.mu.Unlock()
			continue
		}
		r.container, r.cfg = byServer[r.srv.ID], cfgOf[r.srv.ID]
		var info *docker.ContainerJSON
		if r.container != "" {
			info, err = m.dk.InspectContainer(ctx, r.container)
			if errors.Is(err, docker.ErrNotFound) {
				r.container, err = "", nil
			}
			if err != nil {
				r.mu.Unlock()
				return err
			}
		}
		switch {
		case info != nil && info.State.Running:
			st := Starting
			if info.State.Health != nil && info.State.Health.Status == "healthy" {
				st = Running
			}
			r.status.StartedAt = info.State.StartedAt.UnixMilli()
			r.adopting, r.jvm, r.halted = true, true, nil
			r.status.Asleep = r.frozen()
			r.setState(st, "")
			r.adopting = false
			if r.logStop == nil {
				if r.logLast.IsZero() {
					r.followLogs(1000, time.Time{})
				} else { // flux coupé (Docker injoignable un moment) : seulement ce qui a été manqué
					r.followLogs(-1, r.logLast.Add(time.Nanosecond))
				}
			}
		case info != nil && info.State.Status == "restarting":
			r.setState(Crashed, "Redémarrage après un plantage…")
		default:
			r.setState(Stopped, "")
		}
		desired := r.srv.DesiredRunning && (info == nil || !info.State.Running)
		r.mu.Unlock()
		if boot && desired {
			id := r.srv.ID
			go func() {
				if err := m.Start(m.ctx, id); err != nil {
					m.log.Warn("relance automatique", "serveur", id, "err", err)
				}
			}()
		}
	}
	return nil
}

func (m *Manager) newRuntime(s store.Server, st State) *runtime {
	return &runtime{m: m, srv: s, ring: newRing(ringSize), status: Status{ID: s.ID, State: st, Since: now()}}
}

func (m *Manager) runtimes() []*runtime {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*runtime, 0, len(m.rt))
	for _, r := range m.rt {
		out = append(out, r)
	}
	return out
}

func (m *Manager) get(id string) (*runtime, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r := m.rt[id]
	if r == nil {
		return nil, ErrNotFound
	}
	return r, nil
}

// ---- événements Docker ----

var exitCodeRe = regexp.MustCompile(`^\d+$`)

func (m *Manager) onEvent(e docker.Event) {
	id := e.Actor.Attributes[label]
	r, err := m.get(id)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status.State == Deleting {
		return
	}
	at := time.Unix(0, e.TimeNano)
	switch {
	case e.Action == "start":
		if r.halted != nil || r.stopping { // relancé par Docker après un plantage, alors que Craftarr l'arrête
			return
		}
		r.container = e.Actor.ID
		r.stopping, r.oom, r.killed, r.jvm, r.autostop, r.hung = false, false, false, false, false, false
		r.status.Asleep = false
		r.status.StartedAt = at.UnixMilli()
		r.setState(Starting, "")
		r.followLogs(-1, at.Add(-time.Second))
	case e.Action == "health_status: healthy":
		if r.status.State == Starting {
			r.setState(Running, "")
		}
	case e.Action == "oom":
		r.oom = true
	case e.Action == "kill":
		r.killed = !r.hung
	case e.Action == "die":
		code := -1
		if s := e.Actor.Attributes["exitCode"]; exitCodeRe.MatchString(s) {
			code, _ = strconv.Atoi(s)
		}
		r.onDie(code, at)
	case e.Action == "destroy":
		if r.container == e.Actor.ID {
			r.container = ""
			if r.status.State != Provisioning {
				r.setState(Stopped, "")
			}
		}
	}
}

// onDie : arrêt demandé, arrêt propre (commande stop), démarrage raté ou plantage.
func (r *runtime) onDie(code int, at time.Time) {
	// fin déjà constatée (settle), ou lancement qui ne compte plus (giveUp) : événement tardif
	if r.status.State == Stopped || !r.stopping && (r.halted != nil || r.status.StartedAt == 0) {
		return
	}
	r.stopLogs()
	if r.rc != nil {
		r.rc.Close()
		r.rc = nil
	}
	started := time.UnixMilli(r.status.StartedAt)
	r.status.StartedAt = 0
	asked := r.stopping || r.killed || code == 143 || code == 130
	examine := r.status.State == Starting && r.jvm && !asked && !r.oom && !r.autopsying && r.m.Doctor != nil &&
		slices.Contains([]string{"FORGE", "NEOFORGE", "FABRIC", "QUILT"}, serverType(&r.srv))
	r.jvm = false // si Docker le relance, l'image recommence à préparer le serveur
	if examine {
		r.autopsying = true
		hung := r.hung
		go r.autopsy(r.container, started, at, func(issues []diag.Issue) {
			why, sure := blameText(issues)
			switch { // des loaders se terminent sans code d'erreur, et Docker ne les relance pas
			case why == "" && hung:
				r.giveUp("Le serveur n'a pas pu démarrer : la console en donne la raison.")
			case why == "" && code == 0: // « stop » tapé pendant le démarrage
				r.quit()
			case sure || hung || code == 0:
				r.giveUp(why)
			default:
				r.crash(code, why)
			}
		})
		return
	}
	switch {
	case r.stopping:
		r.stopping, r.status.Asleep = false, false
		r.setState(Stopped, "")
	case asked || code == 0:
		r.quit()
	default:
		r.crash(code, "")
	}
}

// quit : le serveur s'est arrêté proprement sans que Craftarr le demande (appelé sous r.mu) : « stop » tapé dans la
// console, et l'utilisateur ne veut plus qu'il tourne, ou mise en veille.
func (r *runtime) quit() {
	r.srv.DesiredRunning = false
	go r.forgetDesired()
	r.status.Asleep = r.autostop
	if r.autostop {
		r.setState(Stopped, "En veille : personne ne jouait.")
		return
	}
	r.setState(Stopped, "")
}

// crash : arrêt inattendu, après lequel Docker relance le serveur (appelé sous r.mu). Plusieurs plantages rapprochés
// suspendent ces relances au lieu de boucler indéfiniment. why : ce qu'en dit la console, si elle a été relue.
func (r *runtime) crash(code int, why string) {
	r.status.Asleep = false
	t := time.Now()
	r.dies = append(r.dies, t)
	for t.Sub(r.dies[0]) > crashWindow {
		r.dies = r.dies[1:]
	}
	detail := why
	switch {
	case why != "":
	case r.oom:
		detail = fmt.Sprintf("Mémoire épuisée : le système a arrêté le serveur. Augmentez la RAM (actuellement %d Mo).", r.srv.RAMMB)
	case code == 137:
		detail = "Le serveur a été tué (code 137), le plus souvent parce que la machine manque de mémoire."
	default:
		detail = fmt.Sprintf("Arrêt inattendu (code %d).", code)
	}
	if n := len(r.dies); n >= crashLimit {
		r.giveUp(detail + fmt.Sprintf(" %d plantages en %d min : redémarrage automatique suspendu, consultez la console.", n, int(crashWindow.Minutes())))
		return
	}
	again := r.status.StartedAt != 0 // Docker l'a déjà relancé pendant la relecture de la console
	r.setState(Crashed, detail+" Redémarrage automatique…")
	if again {
		r.setState(Starting, "")
	}
}

// giveUp : Craftarr renonce à relancer le serveur (appelé sous r.mu). Docker, lui, l'a déjà relancé ou va le faire : son
// conteneur est arrêté, et ce qui arrive encore à ce lancement ne compte pas pour un nouveau plantage.
func (r *runtime) giveUp(why string) {
	r.stopLogs()
	r.dies, r.status.StartedAt = nil, 0
	r.srv.DesiredRunning = false // pas de relance automatique au prochain démarrage de Craftarr
	halted := make(chan struct{})
	r.halted = halted
	r.setState(Crashed, why)
	cid := r.container
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		r.m.st.SetDesiredRunning(ctx, r.srv.ID, false)
		if cid != "" {
			if err := r.m.dk.StopContainer(ctx, cid, 5*time.Second); err != nil && !errors.Is(err, docker.ErrNotFound) {
				r.m.log.Warn("arrêt d'un serveur qui plante", "serveur", r.srv.ID, "err", err)
			}
		}
		close(halted)
		time.Sleep(haltGrace)
		r.mu.Lock()
		if r.halted == halted {
			r.halted = nil
		}
		r.mu.Unlock()
	}()
}

// haltGrace : les derniers événements d'un conteneur arrêté arrivent un peu après la réponse de Docker.
const haltGrace = 2 * time.Second

// stopGrace : quand la machine s'éteint, Docker arrête les serveurs et Craftarr ensemble. L'arrêt d'un serveur
// n'est donc retenu que si Craftarr est toujours là un peu après : sinon il ne repartirait pas avec la machine.
var stopGrace = 15 * time.Second

func (r *runtime) forgetDesired() {
	select {
	case <-r.m.ctx.Done():
		return
	case <-time.After(stopGrace):
	}
	r.mu.Lock()
	if r.status.State == Starting || r.status.State == Running { // relancé entre-temps hors de Craftarr (docker restart)
		r.srv.DesiredRunning = true
	}
	still := !r.srv.DesiredRunning
	r.mu.Unlock()
	if still {
		r.m.st.SetDesiredRunning(r.m.ctx, r.srv.ID, false)
	}
}

// setState publie le nouvel état (appelé sous r.mu).
func (r *runtime) setState(st State, detail string) {
	if r.status.State == st && r.status.Detail == detail && r.status.Progress == nil {
		return
	}
	prev := r.status.State
	r.status.State, r.status.Detail, r.status.Since = st, detail, now()
	if st != Provisioning {
		r.status.Progress = nil
	}
	if st != Running && st != Starting && r.status.Players != nil {
		r.status.Players = nil
		r.emitPlayers()
	}
	r.publishState()
	r.syncStats()
	if st == Running && prev != Running {
		go r.refreshPlayers(3)
		go r.recoverSaves()
	}
	switch {
	case st == Running && prev != Running && !r.adopting:
		r.m.emit(events.Event{Kind: events.ServerStarted, Server: r.srv.ID, ServerName: r.srv.Name, Text: r.srv.Name + " a démarré."})
	case st == Stopped && (prev == Running || prev == Starting || prev == Stopping) && !r.srv.DesiredRunning:
		// un redémarrage (DesiredRunning reste vrai) ne compte pas comme un arrêt
		r.m.emit(events.Event{Kind: events.ServerStopped, Server: r.srv.ID, ServerName: r.srv.Name, Text: r.srv.Name + " est arrêté."})
	case st == Crashed && prev != Crashed:
		r.m.emit(events.Event{Kind: events.ServerCrashed, Server: r.srv.ID, ServerName: r.srv.Name, Text: r.srv.Name + " a planté. " + detail, Bad: true})
	}
}

func (r *runtime) publishState() {
	up := r.status.State == Running || r.status.State == Starting
	r.status.RestartNeeded = up && r.container != "" && r.cfg != "" && r.cfg != r.m.wantCfg(&r.srv)
	r.m.hub.Publish("fleet", r.srv.ID, hub.Encode(map[string]any{"t": "state", "d": r.status}))
}

// ---- console ----

func logsTopic(id string) string { return "srv:" + id + ":logs" }

type logsMsg struct {
	T     string   `json:"t"`
	ID    string   `json:"id"`
	Epoch int64    `json:"epoch"`
	Seq   uint64   `json:"seq"` // numéro de la première ligne
	Lines []string `json:"lines"`
}

// followLogs lance la lecture des journaux du conteneur (appelé sous r.mu).
func (r *runtime) followLogs(tail int, since time.Time) {
	r.stopLogs()
	ctx, cancel := context.WithCancel(r.m.ctx)
	r.logStop = cancel
	r.logGen++
	gen, cid := r.logGen, r.container
	go func() {
		err := r.m.dk.Logs(ctx, cid, tail, since, r.addLine)
		if err != nil && ctx.Err() == nil {
			r.m.log.Debug("fin du flux de journaux", "serveur", r.srv.ID, "err", err)
		}
		// flux terminé de lui-même : la prochaine synchronisation pourra le rouvrir
		r.mu.Lock()
		if r.logGen == gen {
			r.stopLogs()
		}
		r.mu.Unlock()
	}()
}

func (r *runtime) stopLogs() {
	if r.logStop != nil {
		r.logStop()
		r.logStop = nil
	}
}

func (r *runtime) addLine(at time.Time, line string) {
	line = cleanLine(line)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ring.add(line)
	r.logLast = at
	if r.status.State == Starting && failedLine.MatchString(line) && at.UnixMilli() >= r.status.StartedAt {
		go r.checkHung(r.container, r.status.StartedAt)
	}
	r.playerLine(at, line)
	if at.UnixMilli() >= r.status.StartedAt { // les dernières lignes du lancement précédent sont parfois relues
		r.scanLine(line)
	}
	for re, ch := range r.watch {
		if m := re.FindString(line); m != "" {
			select {
			case ch <- m:
			default:
			}
		}
	}
	switch {
	case launchLine.MatchString(line):
		r.jvm = true
	case strings.Contains(line, "Pausing Java process"):
		r.setAsleep(true)
	case r.status.Asleep && r.status.State == Running && resumeLine.MatchString(line):
		r.setAsleep(false)
	case autostopLine.MatchString(line):
		r.autostop = true
	}
	if r.status.State == Starting && doneLine.MatchString(line) {
		r.jvm = true
		r.setState(Running, "")
	}
	if m := uuidLine.FindStringSubmatch(line); m != nil {
		if r.uuids == nil {
			r.uuids = map[string]string{}
		}
		r.uuids[m[1]] = m[2]
	}
	// une ligne d'avant le démarrage de Craftarr est relue : la liste demandée au serveur en tient déjà compte
	if m := joinLine.FindStringSubmatch(line); m != nil && r.status.Players != nil && at.UnixMilli() >= r.m.epoch {
		r.status.Players.Names = slices.DeleteFunc(r.status.Players.Names, func(n string) bool { return n == m[1] })
		if m[2] == "joined" {
			r.status.Players.Names = append(r.status.Players.Names, m[1])
		}
		r.status.Players.Online = len(r.status.Players.Names)
		r.publishState()
		r.emitPlayers()
	}
	r.scheduleFlush()
}

// ---- veille ----

var (
	resumeLine   = regexp.MustCompile(`resuming Java process|Server was knocked`)
	autostopLine = regexp.MustCompile(`\[Autostop loop\].*(No client reconnected - stopping|- stopping server)$`)
)

// frozen : l'image a figé Java (elle pose alors ce fichier).
func (r *runtime) frozen() bool {
	_, err := os.Stat(filepath.Join(r.m.ServerDir(r.srv.ID), ".paused"))
	return err == nil
}

// setAsleep : passage en veille ou réveil d'un serveur figé (appelé sous r.mu). La connexion RCON est
// fermée : c'est l'ouverture d'une nouvelle connexion qui réveille le serveur.
func (r *runtime) setAsleep(on bool) {
	if r.status.Asleep == on {
		return
	}
	r.status.Asleep = on
	if on && r.rc != nil {
		r.rc.Close()
		r.rc = nil
	}
	r.publishState()
}

// ---- joueurs ----

var (
	// l'en-tête « [heure] [fil/niveau]: » est exigé en entier juste avant le message : un joueur ne peut pas
	// imiter ces lignes dans le chat, dont le texte est précédé de son nom
	uuidLine = regexp.MustCompile(`^(?:\[[^\]]*\] ?)+: UUID of player (\.?[A-Za-z0-9_]{1,16}) is ([0-9a-f-]{36})$`)
	// Paper 26 et suivants : « System chat: Steve joined the game »
	joinLine = regexp.MustCompile(`^(?:\[[^\]]*\] ?)+: (?:System chat: )?(\.?[A-Za-z0-9_]{1,16}) (joined|left) the game$`)
	listLine = regexp.MustCompile(`(?i)there are (\d+)\D+?(\d+) players online(?::(.*))?`)
	mcFormat = regexp.MustCompile(`§.`)
)

// refreshPlayers lit la liste des joueurs par RCON : au passage à « en ligne », puis à chaque minute, car la console
// peut annoncer les arrivées sous une forme inconnue (nouvelle version, message modifié par un plugin).
func (r *runtime) refreshPlayers(tries int) {
	var out string
	var err error
	for i := 0; i < tries; i++ { // RCON peut ouvrir un instant après la ligne « Done »
		if out, err = r.rcon().Command("list"); err == nil {
			break
		}
		if i+1 < tries {
			time.Sleep(2 * time.Second)
		}
	}
	if err != nil {
		r.m.log.Debug("liste des joueurs", "serveur", r.srv.ID, "err", err)
		return
	}
	p := parseList(out)
	r.mu.Lock()
	defer r.mu.Unlock()
	if p != nil && r.status.State == Running && !samePlayers(p, r.status.Players) {
		r.status.Players = p
		r.publishState()
		r.emitPlayers()
	}
}

func samePlayers(a, b *Players) bool {
	if a == nil || b == nil || a.Online != b.Online || a.Max != b.Max || len(a.Names) != len(b.Names) {
		return false
	}
	return !slices.ContainsFunc(a.Names, func(n string) bool { return !slices.Contains(b.Names, n) })
}

// emitPlayers publie la liste des joueurs en ligne aux abonnés internes (appelé sous r.mu).
func (r *runtime) emitPlayers() {
	ev := PlayerEvent{Server: r.srv.ID, Online: []string{}, UUIDs: map[string]string{}, At: now()}
	if r.status.Players != nil {
		ev.Online = slices.Clone(r.status.Players.Names)
	}
	for _, n := range ev.Online {
		if id, ok := r.uuids[n]; ok {
			ev.UUIDs[n] = id
		}
	}
	select {
	case r.m.players <- ev:
	default:
		r.m.log.Warn("file des événements joueurs pleine", "serveur", r.srv.ID)
	}
}

func parseList(out string) *Players {
	m := listLine.FindStringSubmatch(mcFormat.ReplaceAllString(out, ""))
	if m == nil {
		return nil
	}
	p := &Players{Names: []string{}}
	p.Max, _ = strconv.Atoi(m[2])
	for _, n := range strings.Split(m[3], ",") {
		if n = strings.TrimSpace(n); n != "" {
			p.Names = append(p.Names, n)
		}
	}
	p.Online = len(p.Names)
	if p.Online == 0 {
		p.Online, _ = strconv.Atoi(m[1])
	}
	return p
}

func (r *runtime) rcon() *rcon.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rc == nil {
		r.rc = rcon.New(r.m.containerName(&r.srv)+":25575", r.m.rconPassword(r.srv.ID))
	}
	return r.rc
}

// ---- mesures en direct ----

// syncStats ouvre ou ferme le flux de mesures Docker selon l'état du serveur et la présence d'abonnés
// (appelé sous r.mu).
func (r *runtime) syncStats() {
	want := r.m.statsOn.Load() && r.m.ctx != nil && r.container != "" && (r.status.State == Starting || r.status.State == Running)
	if want == (r.statsStop != nil) {
		return
	}
	if !want {
		r.statsStop()
		r.statsStop, r.sample = nil, nil
		return
	}
	ctx, cancel := context.WithCancel(r.m.ctx)
	r.statsGen++
	gen, cid := r.statsGen, r.container
	r.statsStop = cancel
	go func() {
		err := r.m.dk.Stats(ctx, cid, r.onSample)
		if ctx.Err() == nil {
			r.m.log.Debug("fin du flux de mesures", "serveur", r.srv.ID, "err", err)
		}
		r.mu.Lock()
		if r.statsGen == gen && r.statsStop != nil {
			r.statsStop()
			r.statsStop, r.sample = nil, nil
		}
		r.mu.Unlock()
	}()
}

func (m *Manager) syncAllStats() {
	for _, r := range m.runtimes() {
		r.mu.Lock()
		r.syncStats()
		r.mu.Unlock()
	}
}

func (r *runtime) onSample(s docker.Sample) {
	msg := &statsMsg{T: "stats", ID: r.srv.ID, CPU: s.CPU, Cores: s.Cores, Mem: s.Mem, MemLimit: s.MemLimit, Rx: s.Rx, Tx: s.Tx}
	r.mu.Lock()
	r.sample = msg
	r.mu.Unlock()
	r.m.hub.Publish(statsTopic, r.srv.ID, hub.Encode(msg))
}

// SubscribeStats abonne c aux mesures en direct ; il reçoit d'abord la dernière mesure de chaque serveur.
func (m *Manager) SubscribeStats(c *hub.Conn) {
	var initial [][]byte
	for _, r := range m.runtimes() {
		if c.Allow != nil && !c.Allow(r.srv.ID) {
			continue
		}
		r.mu.Lock()
		if r.sample != nil {
			initial = append(initial, hub.Encode(r.sample))
		}
		r.mu.Unlock()
	}
	m.hub.Subscribe(c, statsTopic, initial...)
}

// scheduleFlush regroupe les lignes : au plus un message toutes les 50 ms, aucun minuteur au repos.
func (r *runtime) scheduleFlush() {
	if r.flushing {
		return
	}
	r.flushing = true
	time.AfterFunc(flushEvery, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.flushing = false
		first, lines := r.ring.since(r.published)
		if len(lines) == 0 {
			return
		}
		r.published = r.ring.seq
		r.m.hub.Publish(logsTopic(r.srv.ID), r.srv.ID, hub.Encode(logsMsg{T: "logs", ID: r.srv.ID, Epoch: r.m.epoch, Seq: first, Lines: lines}))
	})
}

// SubscribeLogs abonne c à la console du serveur ; il reçoit d'abord les lignes après « after »
// (toutes si after vaut 0 ou si l'époque a changé).
func (m *Manager) SubscribeLogs(c *hub.Conn, id string, epoch int64, after uint64) error {
	r, err := m.get(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if epoch != m.epoch {
		after = 0
	}
	first, lines := r.ring.since(after)
	if lines == nil {
		lines = []string{} // [] et non null dans le JSON
	}
	m.hub.Subscribe(c, logsTopic(id), hub.Encode(logsMsg{T: "logs", ID: id, Epoch: m.epoch, Seq: first, Lines: lines}))
	return nil
}

// SubscribeFleet abonne c aux changements d'état ; il reçoit d'abord l'état de tous les serveurs visibles.
// extra : instantanés supplémentaires (tâches en cours), envoyés après l'état.
func (m *Manager) SubscribeFleet(c *hub.Conn, extra ...[]byte) {
	m.hub.Subscribe(c, "fleet", append([][]byte{hub.Encode(map[string]any{"t": "fleet", "d": m.Statuses(c.Allow)})}, extra...)...)
}

// Statuses : état courant des serveurs que allow autorise (nil = tous).
func (m *Manager) Statuses(allow func(string) bool) []Status {
	out := []Status{}
	for _, r := range m.runtimes() {
		if allow != nil && !allow(r.srv.ID) {
			continue
		}
		r.mu.Lock()
		out = append(out, r.status)
		r.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *Manager) Status(id string) (Status, error) {
	r, err := m.get(id)
	if err != nil {
		return Status{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status, nil
}

// ---- actions ----

// Add enregistre un serveur créé en base et prépare son conteneur en arrière-plan (puis le démarre si start).
func (m *Manager) Add(s *store.Server, start bool) {
	r := m.newRuntime(*s, Provisioning)
	r.busy = true
	m.mu.Lock()
	m.rt[s.ID] = r
	m.mu.Unlock()
	r.mu.Lock()
	r.status.Progress = &Progress{Phase: "Préparation"}
	r.publishState()
	r.mu.Unlock()
	go func() {
		err := m.provision(m.ctx, r)
		r.mu.Lock()
		r.busy = false
		if err != nil {
			m.log.Error("préparation du serveur", "serveur", s.ID, "err", err)
			r.setState(Error, "Préparation impossible : "+err.Error())
			r.mu.Unlock()
			return
		}
		r.setState(Stopped, "")
		r.mu.Unlock()
		if start {
			if err := m.Start(m.ctx, s.ID); err != nil {
				m.log.Warn("démarrage après création", "serveur", s.ID, "err", err)
			}
		}
	}()
}

func (r *runtime) progress(phase string, done, total int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status.Progress = &Progress{Phase: phase, Done: done, Total: total}
	r.publishState()
}

// provision : dossier du serveur, image (téléchargée si absente), conteneur.
func (m *Manager) provision(ctx context.Context, r *runtime) error {
	dir := filepath.Join(m.opt.DataDir, "servers", r.srv.ID, "server")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("dossier du serveur : %w", err)
	}
	image := m.image(&r.srv)
	ok, err := m.dk.HasImage(ctx, image)
	if err != nil {
		return err
	}
	if !ok {
		r.progress("Téléchargement de l'image Java", 0, 0)
		if err := m.dk.Pull(ctx, image, func(p docker.PullProgress) { r.progress("Téléchargement de l'image Java", p.Done, p.Total) }); err != nil {
			return fmt.Errorf("téléchargement de %s : %w", image, err)
		}
	}
	r.progress("Création du conteneur", 0, 0)
	id, cfg, err := m.createContainer(ctx, &r.srv, image)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.container, r.cfg = id, cfg
	r.publishState()
	r.mu.Unlock()
	return nil
}

func (m *Manager) hostServerDir(id string) string {
	h := m.opt.HostDataDir
	if strings.Contains(h, `\`) || (len(h) > 1 && h[1] == ':') { // hôte Windows (Docker Desktop)
		return strings.TrimRight(h, `\/`) + `\servers\` + id + `\server`
	}
	return path.Join(h, "servers", id, "server")
}

const cfgLabel = "craftarr.config"

// image : image itzg du serveur (Java selon la version de Minecraft).
func (m *Manager) image(s *store.Server) string {
	return Image(RequiredJava(s.MCVersion), m.opt.ImagePin)
}

// wantCfg : empreinte de la configuration que doit avoir le conteneur du serveur.
func (m *Manager) wantCfg(s *store.Server) string { return m.cfgOf(s, m.containerEnv(s), m.image(s)) }

// cfgOf : l'environnement, l'image et les ports publiés.
func (m *Manager) cfgOf(s *store.Server, env []string, image string) string {
	return configHash(append(slices.Clone(env), fmt.Sprint(portBindings(s))), image)
}

// portBindings : ports publiés sur la machine (jeu, puis modules activés).
func portBindings(s *store.Server) map[string][]docker.PortBinding {
	out := map[string][]docker.PortBinding{"25565/tcp": {{HostPort: strconv.Itoa(s.Port)}}}
	// voix : même port dedans et dehors, le mod l'annonce tel quel aux joueurs
	for inner, p := range map[string]int{"8100/tcp": s.Extras.MapPort, strconv.Itoa(s.Extras.VoicePort) + "/udp": s.Extras.VoicePort} {
		if p != 0 {
			out[inner] = []docker.PortBinding{{HostPort: strconv.Itoa(p)}}
		}
	}
	// Bedrock : la connexion se négocie en TCP puis passe en UDP, sur le même numéro, que Geyser annonce tel quel
	if p := strconv.Itoa(s.Extras.BedrockPort); p != "0" {
		out[p+"/tcp"], out[p+"/udp"] = []docker.PortBinding{{HostPort: p}}, []docker.PortBinding{{HostPort: p}}
	}
	return out
}

// sleepEnv : mise en veille après un temps sans joueur, faite par l'image elle-même.
func sleepEnv(s *store.Server) []string {
	sec := strconv.Itoa(max(1, s.Extras.SleepMinutes) * 60)
	switch s.Extras.SleepMode {
	case "pause": // un serveur figé dépasserait le délai de réponse que Minecraft s'impose : contrôle coupé
		return []string{"ENABLE_AUTOPAUSE=TRUE", "AUTOPAUSE_TIMEOUT_EST=" + sec, "AUTOPAUSE_TIMEOUT_INIT=" + sec, "MAX_TICK_TIME=-1"}
	case "stop":
		return []string{"ENABLE_AUTOSTOP=TRUE", "AUTOSTOP_TIMEOUT_EST=" + sec, "AUTOSTOP_TIMEOUT_INIT=" + sec}
	}
	return nil
}

func (m *Manager) createContainer(ctx context.Context, s *store.Server, image string) (string, string, error) {
	env := m.containerEnv(s)
	cfg := m.cfgOf(s, env, image)
	id, err := m.createWith(ctx, s, image, env, cfg)
	return id, cfg, err
}

func (m *Manager) containerEnv(s *store.Server) []string {
	version := s.MCVersion
	if version == "" {
		version = "LATEST"
	}
	env := []string{
		"EULA=TRUE",
		"TYPE=" + serverType(s),
		"VERSION=" + version,
		fmt.Sprintf("MEMORY=%dM", s.RAMMB),
		"ENABLE_RCON=true",
		"RCON_PORT=25575",
		"RCON_PASSWORD=" + m.rconPassword(s.ID),
		"ENABLE_ROLLING_LOGS=true",
		"MALLOC_ARENA_MAX=2", // évite ~1 Go de mémoire native gaspillée par les arènes glibc
	}
	if m.opt.TZ != "" {
		env = append(env, "TZ="+m.opt.TZ)
	}
	env = append(env, ownerEnv(os.Getuid(), os.Getgid())...)
	env = append(env, loaderEnv(s)...)
	if m.StayAwake == nil || !m.StayAwake(s.ID) {
		env = append(env, sleepEnv(s)...)
	}
	return append(env, settingsEnv(s)...)
}

// ownerEnv : le serveur écrit ses fichiers avec le compte de Craftarr (PUID, PGID), sinon celui-ci ne pourrait ni les
// modifier ni les sauvegarder. L'image utilise 1000 par défaut et rend elle-même le dossier au bon compte.
func ownerEnv(uid, gid int) []string {
	var env []string
	if uid > 0 && uid != 1000 {
		env = append(env, "UID="+strconv.Itoa(uid))
	}
	if gid > 0 && gid != 1000 {
		env = append(env, "GID="+strconv.Itoa(gid))
	}
	return env
}

func (m *Manager) createWith(ctx context.Context, s *store.Server, image string, env []string, cfg string) (string, error) {
	ports := portBindings(s)
	exposed := map[string]struct{}{}
	for p := range ports {
		exposed[p] = struct{}{}
	}
	spec := &docker.CreateSpec{
		Image:        image,
		Env:          env,
		Labels:       map[string]string{label: s.ID, "craftarr.managed": "true", cfgLabel: cfg},
		ExposedPorts: exposed,
		StopTimeout:  int(stopTimeout.Seconds()),
		HostConfig: docker.HostConfig{
			Mounts:        []docker.Mount{{Type: "bind", Source: m.hostServerDir(s.ID), Target: "/data"}},
			PortBindings:  ports,
			RestartPolicy: docker.RestartPolicy{Name: "on-failure"},
			// Java occupe le tas + ~25 % (métaspace, threads, tampons natifs) ; la marge évite l'OOM-kill.
			Memory:      int64(s.RAMMB)*1024*1024*5/4 + 512<<20,
			NetworkMode: m.opt.Network,
			LogConfig:   docker.BoundedLogs(),
		},
	}
	id, err := m.dk.CreateContainer(ctx, m.containerName(s), spec)
	var de *docker.Error
	if errors.As(err, &de) && de.Status == 409 {
		// conteneur du même nom laissé par une installation précédente de ce serveur : remplacé
		old, ierr := m.dk.InspectContainer(ctx, m.containerName(s))
		if ierr != nil || old.Config.Labels[label] != s.ID {
			return "", fmt.Errorf("le nom %s est déjà pris par un conteneur étranger à ce serveur", m.containerName(s))
		}
		if err := m.dk.RemoveContainer(ctx, old.ID); err != nil {
			return "", err
		}
		id, err = m.dk.CreateContainer(ctx, m.containerName(s), spec)
	}
	if err != nil {
		return "", fmt.Errorf("création du conteneur : %w", err)
	}
	return id, nil
}

// Start démarre le serveur (recrée le conteneur s'il a disparu).
func (m *Manager) Start(ctx context.Context, id string) error {
	r, err := m.get(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	switch {
	case r.busy:
		r.mu.Unlock()
		return ErrBusy
	case r.status.State == Starting || r.status.State == Running:
		r.mu.Unlock()
		return nil
	case r.status.State == Stopping || r.status.State == Deleting:
		r.mu.Unlock()
		return ErrBusy
	}
	if e := m.DockerError(); e != "" {
		r.mu.Unlock()
		return errors.New(e)
	}
	if r.srv.Kind == "modpack" && r.srv.Pack.VersionID == "" {
		r.mu.Unlock()
		return ErrNoPack
	}
	r.busy = true
	cid := r.container
	r.srv.DesiredRunning = true
	halted := r.halted
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.busy = false; r.mu.Unlock() }()

	if halted != nil { // le lancement précédent finit de s'arrêter
		select {
		case <-halted:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := m.st.SetDesiredRunning(ctx, id, true); err != nil {
		return err
	}
	// réglages, mémoire ou nom modifiés depuis la création du conteneur : il est recréé
	r.mu.Lock()
	stale := cid != "" && r.cfg != m.wantCfg(&r.srv)
	r.mu.Unlock()
	if stale {
		if err := m.dk.RemoveContainer(ctx, cid); err != nil && !errors.Is(err, docker.ErrNotFound) {
			return err
		}
		r.mu.Lock()
		r.container, r.cfg, cid = "", "", ""
		r.mu.Unlock()
	}
	r.mu.Lock()
	srv := r.srv
	r.mu.Unlock()
	if !m.portsFree(ctx, &srv) {
		r.mu.Lock()
		r.setState(Error, "Démarrage impossible : "+ErrPortBusy.Error())
		r.mu.Unlock()
		return ErrPortBusy
	}
	if cid == "" {
		r.mu.Lock()
		r.status.Progress = &Progress{Phase: "Préparation"}
		r.setState(Provisioning, "")
		r.mu.Unlock()
		if err := m.provision(ctx, r); err != nil {
			r.mu.Lock()
			r.setState(Error, "Préparation impossible : "+err.Error())
			r.mu.Unlock()
			return err
		}
		r.mu.Lock()
		cid = r.container
		r.mu.Unlock()
	}
	r.mu.Lock()
	r.dies, r.halted, r.stopping = nil, nil, false
	if !r.keepAside {
		r.aside = nil
	}
	r.keepAside, r.scan, r.known = false, diag.Scanner{}, nil
	r.refreshIssues()
	r.setState(Starting, "")
	r.mu.Unlock()
	if err := m.dk.StartContainer(ctx, cid); err != nil {
		if docker.PortTaken(err) {
			err = ErrPortBusy
		}
		r.mu.Lock()
		r.setState(Error, "Démarrage impossible : "+err.Error())
		r.mu.Unlock()
		return err
	}
	return nil
}

// stopContainer arrête le conteneur puis attend que l'état ait quitté « arrêt en cours ». L'événement « die »
// s'en charge d'habitude ; il n'y en a pas si le conteneur était déjà sorti (serveur planté), et il peut se
// perdre avec le flux d'événements : l'arrêt est alors constaté ici.
func (m *Manager) stopContainer(ctx context.Context, r *runtime, cid string) error {
	wait := 50 // × 100 ms
	if info, err := m.dk.InspectContainer(ctx, cid); err == nil {
		if info.State.Status == "restarting" { // entre deux lancements : l'arrêt annule le suivant, souvent sans événement
			wait = 10
		} else if !info.State.Running {
			wait = 0
		}
	}
	timeout := stopTimeout
	r.mu.Lock()
	if !r.jvm { // l'image prépare encore le serveur (téléchargements) : elle ignore l'arrêt, et il n'y a rien à sauvegarder
		timeout = 3 * time.Second
	}
	r.mu.Unlock()
	if err := m.dk.StopContainer(ctx, cid, timeout); err != nil && !errors.Is(err, docker.ErrNotFound) {
		r.mu.Lock()
		r.stopping = false
		r.setState(Error, "Arrêt impossible : "+err.Error())
		r.mu.Unlock()
		return err
	}
	for range wait {
		r.mu.Lock()
		done := r.status.State != Stopping
		r.mu.Unlock()
		if done {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status.State == Stopping {
		r.stopLogs()
		if r.rc != nil {
			r.rc.Close()
			r.rc = nil
		}
		r.stopping, r.status.StartedAt = false, 0
		r.setState(Stopped, "")
	}
	return nil
}

// Stop arrête proprement le serveur (sauvegarde du monde). La requête Docker est faite en arrière-plan ;
// l'événement « die » fait passer l'état à « arrêté ».
func (m *Manager) Stop(ctx context.Context, id string) error {
	r, err := m.get(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.busy || r.status.State == Deleting {
		r.mu.Unlock()
		return ErrBusy
	}
	r.srv.DesiredRunning = false
	cid := r.container
	running := r.status.State == Starting || r.status.State == Running || r.status.State == Crashed
	if running && cid != "" {
		r.stopping = true
		r.setState(Stopping, "")
	}
	r.mu.Unlock()
	if err := m.st.SetDesiredRunning(ctx, id, false); err != nil {
		return err
	}
	if running && cid != "" {
		go func() {
			if err := m.stopContainer(m.ctx, r, cid); err != nil {
				m.log.Error("arrêt du serveur", "serveur", id, "err", err)
			}
		}()
	}
	return nil
}

// Kill force l'arrêt immédiat (le monde n'est pas sauvegardé), y compris pendant un arrêt trop long.
func (m *Manager) Kill(ctx context.Context, id string) error {
	r, err := m.get(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	cid, state := r.container, r.status.State
	if cid == "" || (state != Starting && state != Running && state != Stopping && state != Crashed) {
		r.mu.Unlock()
		return ErrNotRunning
	}
	if state != Stopping {
		if r.busy {
			r.mu.Unlock()
			return ErrBusy
		}
		r.stopping, r.srv.DesiredRunning = true, false
		r.setState(Stopping, "Arrêt forcé")
	}
	r.mu.Unlock()
	if state != Stopping {
		if err := m.st.SetDesiredRunning(ctx, id, false); err != nil {
			return err
		}
	}
	if err := m.dk.KillContainer(ctx, cid); err != nil && !errors.Is(err, docker.ErrNotFound) {
		return err
	}
	if state != Stopping {
		go m.stopContainer(m.ctx, r, cid) // constate la fin même si l'événement se perd
	}
	return nil
}

// Restart arrête puis redémarre le serveur, en arrière-plan.
func (m *Manager) Restart(ctx context.Context, id string) error {
	r, err := m.get(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.busy || r.status.State == Deleting || r.status.State == Stopping {
		r.mu.Unlock()
		return ErrBusy
	}
	cid := r.container
	wasUp := cid != "" && (r.status.State == Starting || r.status.State == Running || r.status.State == Crashed)
	if wasUp {
		r.busy = true
		r.stopping = true
		r.setState(Stopping, "")
	}
	r.mu.Unlock()
	if !wasUp {
		return m.Start(ctx, id)
	}
	go func() {
		err := m.stopContainer(m.ctx, r, cid)
		r.mu.Lock()
		r.busy = false
		r.mu.Unlock()
		if err == nil {
			err = m.Start(m.ctx, id)
		}
		if err != nil {
			m.log.Error("redémarrage du serveur", "serveur", id, "err", err)
		}
	}()
	return nil
}

// Delete arrête proprement le serveur, supprime son conteneur et le marque supprimé en base.
// Ses fichiers restent sur le disque ; after, appelée ensuite, peut les effacer.
func (m *Manager) Delete(ctx context.Context, id string, after func(context.Context)) error {
	r, err := m.get(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.busy || r.status.State == Deleting {
		r.mu.Unlock()
		return ErrBusy
	}
	r.busy = true
	cid := r.container
	r.stopping = true
	r.setState(Deleting, "")
	r.mu.Unlock()
	go func() {
		fail := func(e error) {
			m.log.Error("suppression du serveur", "serveur", id, "err", e)
			r.mu.Lock()
			r.busy, r.stopping = false, false
			r.setState(Error, "Suppression impossible : "+e.Error())
			r.mu.Unlock()
		}
		if cid != "" {
			if err := m.dk.StopContainer(m.ctx, cid, stopTimeout); err != nil && !errors.Is(err, docker.ErrNotFound) {
				fail(err)
				return
			}
			if err := m.dk.RemoveContainer(m.ctx, cid); err != nil {
				fail(err)
				return
			}
		}
		if err := m.st.DeleteServer(m.ctx, id); err != nil {
			fail(err)
			return
		}
		r.mu.Lock()
		r.stopLogs()
		if r.rc != nil {
			r.rc.Close()
		}
		r.mu.Unlock()
		m.mu.Lock()
		delete(m.rt, id)
		m.mu.Unlock()
		m.hub.Publish("fleet", id, hub.Encode(map[string]any{"t": "removed", "id": id}))
		if after != nil {
			after(m.ctx)
		}
	}()
	return nil
}

// Command envoie une commande par RCON. La commande et sa réponse sont ajoutées à la console,
// visibles de tous ceux qui la regardent.
func (m *Manager) Command(id, actor, cmd string) (string, error) {
	r, err := m.get(id)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	up := r.status.State == Running || r.status.State == Starting
	r.mu.Unlock()
	if !up {
		return "", ErrNotRunning
	}
	out, err := r.rcon().Command(cmd)
	r.mu.Lock()
	r.ring.add("> " + strings.TrimPrefix(strings.TrimSpace(cmd), "/") + "  · " + actor)
	if err != nil {
		r.ring.add("! " + err.Error())
	} else {
		for _, l := range strings.Split(strings.TrimRight(cleanLine(out), "\n"), "\n") {
			if l != "" {
				r.ring.add("< " + l)
			}
		}
	}
	r.scheduleFlush()
	r.mu.Unlock()
	return out, err
}

// WaitLine surveille la console : le canal reçoit la première partie de ligne qui correspond à re. stop met fin à
// la surveillance.
func (m *Manager) WaitLine(id string, re *regexp.Regexp) (found <-chan string, stop func(), err error) {
	r, err := m.get(id)
	if err != nil {
		return nil, nil, err
	}
	ch := make(chan string, 1)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.watch == nil {
		r.watch = map[*regexp.Regexp]chan string{}
	}
	r.watch[re] = ch
	return ch, func() {
		r.mu.Lock()
		delete(r.watch, re)
		r.mu.Unlock()
	}, nil
}
