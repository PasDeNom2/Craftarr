// Package players : joueurs d'un serveur (historique des connexions, liste blanche, opérateurs, bannis).
//
// Serveur en marche : les changements passent par RCON et s'appliquent aussitôt. Serveur arrêté : les
// fichiers whitelist.json, ops.json et banned-players.json sont modifiés directement (UUID retrouvé dans
// l'historique ou auprès de Mojang).
package players

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

var (
	ErrBadName    = errors.New("nom de joueur invalide (1 à 16 lettres, chiffres ou _)")
	ErrNotRunning = errors.New("le serveur doit être en marche")
	ErrNotSeen    = errors.New("ce joueur n'est jamais venu sur ce serveur")
	ErrUnknown    = errors.New("joueur inconnu de Mojang")
	ErrBadAction  = errors.New("action inconnue")
	ErrFailed     = errors.New("le serveur a refusé la commande")
)

// un joueur Bedrock (Floodgate) porte un point devant son nom
var validName = regexp.MustCompile(`^\.?[A-Za-z0-9_]{1,16}$`)

// Servers : ce que le service attend du gestionnaire de serveurs.
type Servers interface {
	ServerDir(id string) string
	Status(id string) (servers.Status, error)
	Command(id, actor, cmd string) (string, error)
	PlayerEvents() <-chan servers.PlayerEvent
	PlayerLines() <-chan servers.PlayerLine
}

type Service struct {
	st   *store.Store
	mgr  Servers
	log  *slog.Logger
	http *http.Client
	// MojangURL : point d'accès des profils (remplacé dans les tests)
	MojangURL string
	// SessionURL : profils avec leur skin (remplacé dans les tests)
	SessionURL string
	// HeadDir : dossier des têtes de joueurs gardées sur le disque
	HeadDir     string
	skinAllowed func(*url.URL) bool
	headSlots   chan struct{}

	// Events reçoit les arrivées et départs de joueurs.
	Events events.Sink

	mu     sync.Mutex
	online map[string][]string // dernière liste connue, par serveur

	hist *recorder // historique (history.go)
}

func New(st *store.Store, mgr Servers, log *slog.Logger) *Service {
	s := &Service{st: st, mgr: mgr, log: log, http: &http.Client{Timeout: 8 * time.Second},
		MojangURL: "https://api.mojang.com/users/profiles/minecraft/", online: map[string][]string{},
		SessionURL: "https://sessionserver.mojang.com/session/minecraft/profile/", skinAllowed: skinHost, headSlots: make(chan struct{}, 4)}
	s.hist = newRecorder(s)
	return s
}

// Run enregistre les arrivées et départs jusqu'à l'annulation.
func (s *Service) Run(ctx context.Context) {
	if err := s.st.CloseSessions(ctx); err != nil {
		s.log.Warn("sessions de joueurs", "err", err)
	}
	go s.hist.run(ctx)
	ch := s.mgr.PlayerEvents()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-ch:
			s.apply(ctx, ev)
		}
	}
}

func (s *Service) apply(ctx context.Context, ev servers.PlayerEvent) {
	s.mu.Lock()
	prev, known := s.online[ev.Server]
	s.online[ev.Server] = ev.Online
	s.mu.Unlock()
	// premier relevé d'un serveur (redémarrage de Craftarr) : pas de notification d'arrivée
	notify := func(k events.Kind, n, verb string) {
		if s.Events == nil || (!known && k == events.PlayerJoin) {
			return
		}
		name := ev.Server
		if sv, err := s.st.ServerByID(ctx, ev.Server); err == nil {
			name = sv.Name
		}
		s.Events(events.Event{Kind: k, Server: ev.Server, ServerName: name, Text: n + " " + verb + " " + name + ".", At: ev.At})
	}
	for _, n := range ev.Online {
		if !slices.Contains(prev, n) || ev.UUIDs[n] != "" {
			if err := s.st.PlayerJoined(ctx, ev.Server, n, ev.UUIDs[n], ev.At); err != nil {
				s.log.Warn("arrivée d'un joueur", "err", err)
			}
			if !slices.Contains(prev, n) {
				notify(events.PlayerJoin, n, "a rejoint")
			}
		}
	}
	for _, n := range prev {
		if !slices.Contains(ev.Online, n) {
			if err := s.st.PlayerLeft(ctx, ev.Server, n, ev.At); err != nil {
				s.log.Warn("départ d'un joueur", "err", err)
			}
			notify(events.PlayerLeave, n, "a quitté")
		}
	}
	if known && len(prev) > 0 && len(ev.Online) == 0 && s.Events != nil {
		name := ev.Server
		if sv, err := s.st.ServerByID(ctx, ev.Server); err == nil {
			name = sv.Name
		}
		s.Events(events.Event{Kind: events.ServerEmpty, Server: ev.Server, ServerName: name, Text: "Plus aucun joueur sur " + name + ".", At: ev.At})
	}
}

// ---- vue d'ensemble ----

type Player struct {
	Name        string `json:"name"`
	UUID        string `json:"uuid"`
	Online      bool   `json:"online"`
	OnlineSince int64  `json:"onlineSince,omitempty"`
	FirstSeen   int64  `json:"firstSeen,omitempty"`
	LastSeen    int64  `json:"lastSeen,omitempty"`
	PlaytimeMS  int64  `json:"playtimeMs"`
	Sessions    int    `json:"sessions"`
	Op          bool   `json:"op"`
	OpLevel     int    `json:"opLevel,omitempty"`
	Whitelisted bool   `json:"whitelisted"`
	Banned      bool   `json:"banned"`
	BanReason   string `json:"banReason,omitempty"`
	BannedAt    string `json:"bannedAt,omitempty"`
}

type entry struct {
	UUID    string `json:"uuid"`
	Name    string `json:"name"`
	Level   int    `json:"level,omitempty"`
	Bypass  *bool  `json:"bypassesPlayerLimit,omitempty"`
	Created string `json:"created,omitempty"`
	Source  string `json:"source,omitempty"`
	Expires string `json:"expires,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

func readList(dir, file string) []entry {
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return nil
	}
	var out []entry
	json.Unmarshal(b, &out)
	return out
}

func writeList(dir, file string, list []entry) error {
	if list == nil {
		list = []entry{}
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+file+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, file))
}

// WhitelistOn : valeur de white-list dans server.properties.
func WhitelistOn(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "server.properties"))
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(k) == "white-list" {
			return strings.TrimSpace(v) == "true"
		}
	}
	return false
}

// List : joueurs vus ou présents dans les listes, joueurs en ligne en tête.
func (s *Service) List(ctx context.Context, srvID string) ([]Player, error) {
	seen, err := s.st.Players(ctx, srvID)
	if err != nil {
		return nil, err
	}
	dir := s.mgr.ServerDir(srvID)
	by := map[string]*Player{}
	var order []string
	get := func(name, uuid string) *Player {
		k := strings.ToLower(name)
		p, ok := by[k]
		if !ok {
			p = &Player{Name: name}
			by[k] = p
			order = append(order, k)
		}
		if p.UUID == "" {
			p.UUID = uuid
		}
		return p
	}
	for _, sp := range seen {
		p := get(sp.Name, sp.UUID)
		p.FirstSeen, p.LastSeen, p.PlaytimeMS, p.Sessions = sp.FirstSeen, sp.LastSeen, sp.Playtime, sp.Sessions
		if sp.OnlineSince > 0 {
			p.Online, p.OnlineSince = true, sp.OnlineSince
		}
	}
	for _, e := range readList(dir, "ops.json") {
		p := get(e.Name, e.UUID)
		p.Op, p.OpLevel = true, e.Level
	}
	for _, e := range readList(dir, "whitelist.json") {
		get(e.Name, e.UUID).Whitelisted = true
	}
	for _, e := range readList(dir, "banned-players.json") {
		p := get(e.Name, e.UUID)
		p.Banned, p.BanReason, p.BannedAt = true, e.Reason, e.Created
	}
	// en ligne selon le serveur (fait foi : la base peut avoir un temps de retard)
	if st, err := s.mgr.Status(srvID); err == nil {
		live := []string{}
		if st.Players != nil {
			live = st.Players.Names
		}
		for _, p := range by {
			p.Online = slices.ContainsFunc(live, func(n string) bool { return strings.EqualFold(n, p.Name) })
			if !p.Online {
				p.OnlineSince = 0
			}
		}
		for _, n := range live {
			if p := get(n, ""); p.OnlineSince == 0 {
				p.Online, p.OnlineSince = true, time.Now().UnixMilli()
			}
		}
	}
	out := make([]Player, 0, len(order))
	for _, k := range order {
		out = append(out, *by[k])
	}
	slices.SortStableFunc(out, func(a, b Player) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return 0
	})
	return out, nil
}

// ---- actions ----

var Actions = []string{"whitelist", "unwhitelist", "op", "deop", "ban", "pardon", "kick", "msg"}

// Act applique une action sur un joueur. text : motif (ban, kick) ou message (msg).
func (s *Service) Act(ctx context.Context, srvID, actor, name, action, text string) error {
	if !validName.MatchString(name) {
		return ErrBadName
	}
	text = strings.Join(strings.Fields(text), " ") // une seule ligne : pas d'injection de commande
	if len(text) > 200 {
		text = strings.ToValidUTF8(text[:200], "") // un caractère coupé en deux serait refusé par le serveur
	}
	running := false
	if st, err := s.mgr.Status(srvID); err == nil {
		running = st.State == servers.Running
	}
	if running {
		cmd := map[string]string{
			"whitelist": "whitelist add " + name, "unwhitelist": "whitelist remove " + name,
			"op": "op " + name, "deop": "deop " + name,
			"ban": strings.TrimSpace("ban " + name + " " + text), "pardon": "pardon " + name,
			"kick": strings.TrimSpace("kick " + name + " " + text), "msg": "tell " + name + " " + text,
		}[action]
		if cmd == "" {
			return ErrBadAction
		}
		if action == "msg" && text == "" {
			return errors.New("message vide")
		}
		out, err := s.mgr.Command(srvID, actor, cmd)
		if err != nil {
			return err
		}
		low := strings.ToLower(out)
		for _, bad := range []string{"that player does not exist", "no player was found", "unknown", "incorrect argument"} {
			if strings.Contains(low, bad) {
				return fmt.Errorf("%w : %s", ErrFailed, strings.TrimSpace(out))
			}
		}
		s.hist.admin(ctx, srvID, actor, name, action, text)
		return nil
	}
	if action == "kick" || action == "msg" {
		return ErrNotRunning
	}
	if err := s.offline(ctx, srvID, actor, name, action, text); err != nil {
		return err
	}
	s.hist.admin(ctx, srvID, actor, name, action, text)
	return nil
}

// offline modifie les fichiers de listes d'un serveur arrêté.
func (s *Service) offline(ctx context.Context, srvID, actor, name, action, text string) error {
	dir := s.mgr.ServerDir(srvID)
	file := map[string]string{"whitelist": "whitelist.json", "unwhitelist": "whitelist.json", "op": "ops.json", "deop": "ops.json",
		"ban": "banned-players.json", "pardon": "banned-players.json"}[action]
	if file == "" {
		return ErrBadAction
	}
	list := readList(dir, file)
	idx := slices.IndexFunc(list, func(e entry) bool { return strings.EqualFold(e.Name, name) })
	switch action {
	case "unwhitelist", "deop", "pardon":
		if idx < 0 {
			return nil
		}
		return writeList(dir, file, slices.Delete(list, idx, idx+1))
	}
	if idx >= 0 {
		return nil // déjà présent
	}
	uuid, canon, err := s.uuid(ctx, name)
	if err != nil {
		return err
	}
	e := entry{UUID: uuid, Name: canon}
	switch action {
	case "op":
		f := false
		e.Level, e.Bypass = 4, &f
	case "ban":
		e.Created = time.Now().Format("2006-01-02 15:04:05 -0700")
		e.Source, e.Expires, e.Reason = actor+" (Craftarr)", "forever", text
		if e.Reason == "" {
			e.Reason = "Banned by an operator."
		}
	}
	return writeList(dir, file, append(list, e))
}

// uuid : UUID d'un joueur (historique de l'instance, sinon Mojang).
func (s *Service) uuid(ctx context.Context, name string) (id, canon string, err error) {
	if id := s.st.PlayerUUID(ctx, name); id != "" {
		return id, name, nil
	}
	return s.mojangUUID(ctx, name)
}

// mojangUUID : UUID officiel d'un pseudo.
func (s *Service) mojangUUID(ctx context.Context, name string) (id, canon string, err error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.MojangURL+name, nil)
	resp, err := s.http.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("Mojang injoignable : %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent {
		return "", "", ErrUnknown
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("Mojang : HTTP %d", resp.StatusCode)
	}
	var p struct{ ID, Name string }
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil || len(p.ID) != 32 {
		return "", "", ErrUnknown
	}
	return p.ID[:8] + "-" + p.ID[8:12] + "-" + p.ID[12:16] + "-" + p.ID[16:20] + "-" + p.ID[20:], p.Name, nil
}
