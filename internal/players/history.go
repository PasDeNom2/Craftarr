package players

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/nbt"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// Historique d'un joueur : la console donne ce qu'il dit et ce qui lui arrive ; les statistiques du jeu, comparées
// entre l'arrivée et le départ, donnent ce qu'il a fait pendant la session.

const (
	keepHistory   = 365 * 24 * time.Hour
	maxHistory    = 300_000 // événements gardés par serveur
	liveWindow    = time.Minute
	statsMaxDelay = 20 * time.Second // Minecraft écrit les fichiers juste après le départ, plus tard s'il s'arrête
)

type Group struct {
	Total int64   `json:"total"`
	Top   []Count `json:"top"`
}

// Did : ce que le joueur a fait, d'après les statistiques du jeu.
type Did struct {
	Mined       Group   `json:"mined"`
	Used        Group   `json:"used" doc:"Objets utilisés, blocs posés compris"`
	Crafted     Group   `json:"crafted"`
	PickedUp    Group   `json:"pickedUp"`
	Dropped     Group   `json:"dropped"`
	Broken      Group   `json:"broken" doc:"Outils usés jusqu'à casser"`
	Killed      Group   `json:"killed"`
	KilledBy    Group   `json:"killedBy"`
	Meters      int64   `json:"meters"`
	Distances   []Count `json:"distances" doc:"Mètres parcourus, par moyen"`
	Other       []Count `json:"other" doc:"Autres compteurs du jeu : coffres ouverts, animaux élevés, échanges, nuits…"`
	Deaths      int64   `json:"deaths"`
	PlayerKills int64   `json:"playerKills"`
	DamageDealt int64   `json:"damageDealt" doc:"En points de vie"`
	DamageTaken int64   `json:"damageTaken" doc:"En points de vie"`
}

// EndState : le joueur au moment de son départ.
type EndState struct {
	Pos       []float64 `json:"pos"`
	Dimension string    `json:"dimension"`
	Health    float64   `json:"health"`
	XPLevel   int       `json:"xpLevel"`
	GameMode  int       `json:"gameMode"`
}

type EventData struct {
	IP         string    `json:"ip,omitempty" doc:"Adresse de connexion (droit console seulement)"`
	Pos        string    `json:"pos,omitempty" doc:"Position à l'arrivée"`
	Since      int64     `json:"since,omitempty" doc:"Début de la session"`
	DurationMS int64     `json:"durationMs,omitempty"`
	Did        *Did      `json:"did,omitempty"`
	End        *EndState `json:"end,omitempty"`
	Killer     string    `json:"killer,omitempty"`
	With       string    `json:"with,omitempty"`
	Level      string    `json:"level,omitempty" doc:"Succès : task, goal ou challenge"`
	Action     string    `json:"action,omitempty" doc:"Action faite depuis Craftarr"`
	By         string    `json:"by,omitempty"`
	Lost       bool      `json:"lost,omitempty" doc:"Fin déduite : le serveur a redémarré sans annoncer le départ"`
}

type HistoryEvent struct {
	ID     int64     `json:"id"`
	At     int64     `json:"at"`
	Type   string    `json:"type" enum:"join,leave,chat,me,command,result,advancement,death,kill,admin"`
	Detail string    `json:"detail"`
	Data   EventData `json:"data"`
}

type CurrentSession struct {
	Since int64 `json:"since"`
	Did   *Did  `json:"did,omitempty"`
	AsOf  int64 `json:"asOf,omitempty" doc:"Date des statistiques : le jeu les écrit à chaque sauvegarde du monde"`
}

type History struct {
	Events  []HistoryEvent  `json:"events"`
	More    bool            `json:"more"`
	Counts  map[string]int  `json:"counts" doc:"Événements par type, sans les filtres"`
	First   int64           `json:"first,omitempty" doc:"Date du plus ancien événement"`
	Current *CurrentSession `json:"current,omitempty"`
}

// ---- enregistrement ----

type session struct {
	name  string
	since int64
	bare  int64 // événement d'arrivée encore sans adresse ni position
}

type track struct {
	mark  int64 // lignes déjà enregistrées avant le démarrage de Craftarr
	nano  int64
	open  map[string]session // par nom en minuscules
	known map[string]string  // nom en minuscules → nom
}

type recorder struct {
	s  *Service
	mu sync.Mutex
	by map[string]*track
	wg sync.WaitGroup // bilans de session en cours (tests)
}

func newRecorder(s *Service) *recorder { return &recorder{s: s, by: map[string]*track{}} }

func (r *recorder) run(ctx context.Context) {
	prune := func() {
		if err := r.s.st.PrunePlayerEvents(ctx, time.Now().Add(-keepHistory).UnixMilli(), maxHistory); err != nil && ctx.Err() == nil {
			r.s.log.Warn("nettoyage de l'historique des joueurs", "err", err)
		}
	}
	prune()
	day := time.NewTicker(24 * time.Hour)
	defer day.Stop()
	lines := r.s.mgr.PlayerLines()
	for {
		select {
		case <-ctx.Done():
			return
		case <-day.C:
			prune()
		case l := <-lines:
			r.line(ctx, l)
		}
	}
}

// track : état d'un serveur, relu dans la base la première fois (appelé sous r.mu).
func (r *recorder) track(ctx context.Context, srv string) (*track, error) {
	if t := r.by[srv]; t != nil {
		return t, nil
	}
	t := &track{open: map[string]session{}, known: map[string]string{}}
	var err error
	if t.mark, err = r.s.st.PlayerLogMark(ctx, srv); err != nil {
		return nil, err
	}
	open, err := r.s.st.OpenPlayerSessions(ctx, srv)
	if err != nil {
		return nil, err
	}
	for n, at := range open {
		t.open[strings.ToLower(n)] = session{name: n, since: at}
		t.known[strings.ToLower(n)] = n
	}
	seen, err := r.s.st.Players(ctx, srv)
	if err != nil {
		return nil, err
	}
	for _, p := range seen {
		t.known[strings.ToLower(p.Name)] = p.Name
	}
	r.by[srv] = t
	return t, nil
}

func (r *recorder) add(ctx context.Context, srv, name, typ, detail string, at int64, d EventData) int64 {
	b, _ := json.Marshal(d)
	id, err := r.s.st.AddPlayerEvent(ctx, srv, name, store.PlayerEvent{At: at, Type: typ, Detail: detail, Data: b})
	if err != nil && ctx.Err() == nil {
		r.s.log.Warn("historique d'un joueur", "err", err)
	}
	return id
}

var nameIn = regexp.MustCompile(`\.?[A-Za-z0-9_]{1,16}`)

// speaker retrouve le joueur dans un nom décoré par une équipe ou un plugin (« [VIP] Steve »).
func (t *track) speaker(s string) string {
	if n, ok := t.known[strings.ToLower(s)]; ok {
		return n
	}
	if validName.MatchString(s) {
		return s
	}
	parts := nameIn.FindAllString(s, -1)
	slices.Reverse(parts)
	for _, p := range parts {
		if n, ok := t.known[strings.ToLower(p)]; ok {
			return n
		}
	}
	return ""
}

func (r *recorder) line(ctx context.Context, l servers.PlayerLine) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, err := r.track(ctx, l.Server)
	if err != nil {
		if ctx.Err() == nil {
			r.s.log.Warn("historique des joueurs", "err", err)
		}
		return
	}
	if l.At <= t.mark || (l.Nano > 0 && l.Nano <= t.nano) { // ligne relue
		return
	}
	t.nano = l.Nano
	key := strings.ToLower(l.Name)
	name, known := t.known[key]
	switch l.Kind {
	case "login", "join":
		if s, on := t.open[key]; on {
			if l.Kind == "join" {
				return // « joined the game » suit « logged in »
			}
			if s.bare > 0 && l.At-s.since < 10_000 { // Paper : dans l'autre ordre
				js, _ := json.Marshal(EventData{IP: l.Text, Pos: l.Extra})
				if err := r.s.st.SetPlayerEventData(ctx, s.bare, js); err != nil && ctx.Err() == nil {
					r.s.log.Warn("historique d'un joueur", "err", err)
				}
				s.bare = 0
				t.open[key] = s
				return
			}
			r.close(ctx, l.Server, t, s, "", l.At, true)
		}
		s := session{name: l.Name, since: l.At}
		id := r.add(ctx, l.Server, l.Name, "join", "", l.At, EventData{IP: l.Text, Pos: l.Extra})
		if l.Kind == "join" {
			s.bare = id
		}
		t.known[key], t.open[key] = l.Name, s
		if live(l.At) {
			r.snapshot(ctx, l.Server, l.Name, l.At)
		}
	case "lost", "leave":
		if s, on := t.open[key]; on {
			r.close(ctx, l.Server, t, s, l.Text, l.At, false)
		}
	case "boot":
		for _, s := range t.open { // plantage : personne n'a été annoncé parti
			r.close(ctx, l.Server, t, s, "", r.lastSeen(ctx, l.Server, s, l.At), true)
		}
	case "chat":
		if n := t.speaker(l.Name); n != "" {
			r.add(ctx, l.Server, n, "chat", l.Text, l.At, EventData{})
		}
	case "command":
		r.add(ctx, l.Server, l.Name, "command", l.Text, l.At, EventData{})
	case "me", "result":
		if known {
			r.add(ctx, l.Server, name, l.Kind, l.Text, l.At, EventData{})
		}
	case "advancement":
		if known {
			r.add(ctx, l.Server, name, l.Kind, l.Text, l.At, EventData{Level: l.Extra})
		}
	case "death":
		if !known {
			return
		}
		killer, isPlayer := t.known[strings.ToLower(l.Extra)]
		if killer == name {
			isPlayer = false
		}
		d := EventData{With: l.With}
		if isPlayer {
			d.Killer = killer
			r.add(ctx, l.Server, killer, "kill", name, l.At, EventData{With: l.With})
		}
		r.add(ctx, l.Server, name, "death", l.Text, l.At, d)
	}
}

func live(at int64) bool { return time.Since(time.UnixMilli(at)) < liveWindow }

// lastSeen : dernier signe de vie connu d'un joueur dont le départ n'a pas été annoncé.
func (r *recorder) lastSeen(ctx context.Context, srv string, s session, at int64) int64 {
	seen, _ := r.s.st.Players(ctx, srv)
	for _, p := range seen {
		if strings.EqualFold(p.Name, s.name) && p.LastSeen > s.since {
			return min(p.LastSeen, at)
		}
	}
	return s.since
}

// close termine une session (appelé sous r.mu) et lance son bilan.
func (r *recorder) close(ctx context.Context, srv string, t *track, s session, reason string, at int64, lost bool) {
	delete(t.open, strings.ToLower(s.name))
	d := EventData{Since: s.since, DurationMS: max(0, at-s.since), Lost: lost}
	id := r.add(ctx, srv, s.name, "leave", reason, at, d)
	base := r.s.st.PlayerSnapshot(ctx, srv, s.name)
	if id == 0 || lost {
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.report(ctx, srv, s.name, id, at, d, base)
	}()
}

// ---- fichiers du monde ----

// uuidOf : UUID que ce serveur donne au joueur.
func (s *Service) uuidOf(ctx context.Context, srv, name string) string {
	for _, e := range readList(s.mgr.ServerDir(srv), "usercache.json") {
		if strings.EqualFold(e.Name, name) && uuidRe.MatchString(strings.ToLower(e.UUID)) {
			return strings.ToLower(e.UUID)
		}
	}
	seen, _ := s.st.Players(ctx, srv)
	for _, p := range seen {
		if strings.EqualFold(p.Name, name) && uuidRe.MatchString(strings.ToLower(p.UUID)) {
			return strings.ToLower(p.UUID)
		}
	}
	return ""
}

// files : statistiques et état du joueur dans le monde, avec la date des statistiques.
func (s *Service) files(ctx context.Context, srv, name string) (stats []byte, at time.Time, end *EndState) {
	id := s.uuidOf(ctx, srv, name)
	if id == "" {
		return nil, time.Time{}, nil
	}
	read, done, err := worldFiles(s.mgr.ServerDir(srv))
	if err != nil {
		return nil, time.Time{}, nil
	}
	defer done()
	stats, at = read(statsFiles(id)...)
	if b, _ := read(dataFiles(id)...); b != nil {
		if f, err := nbt.Decode(b); err == nil {
			d := parseData(f.Root)
			end = &EndState{Pos: d.Pos, Dimension: d.Dimension, Health: d.Health, XPLevel: d.XPLevel, GameMode: d.GameMode}
		}
	}
	return stats, at, end
}

// snapshot garde les statistiques du début de session. Un nouveau joueur n'a pas encore de fichier : tout part de zéro.
func (r *recorder) snapshot(ctx context.Context, srv, name string, at int64) {
	b, _, _ := r.s.files(ctx, srv, name)
	if b == nil {
		b = []byte("{}")
	}
	if err := r.s.st.PutPlayerSnapshot(ctx, srv, name, at, b); err != nil && ctx.Err() == nil {
		r.s.log.Warn("statistiques d'un joueur", "err", err)
	}
}

// report complète le départ avec ce que le joueur a fait, dès que Minecraft a écrit ses fichiers.
func (r *recorder) report(ctx context.Context, srv, name string, id, at int64, d EventData, base []byte) {
	left := time.UnixMilli(at)
	for end := time.Now().Add(statsMaxDelay); ; {
		b, saved, state := r.s.files(ctx, srv, name)
		if saved.After(left.Add(2 * time.Minute)) {
			return // écrit par une session plus récente
		}
		if b != nil && !saved.Before(left.Add(-2*time.Second)) {
			if base != nil {
				d.Did = did(base, b)
			}
			d.End = state
			js, _ := json.Marshal(d)
			if err := r.s.st.SetPlayerEventData(ctx, id, js); err != nil && ctx.Err() == nil {
				r.s.log.Warn("bilan de session", "err", err)
			}
			r.mu.Lock()
			if _, back := r.by[srv].open[strings.ToLower(name)]; !back { // sert de départ si la prochaine arrivée échappe à Craftarr
				_ = r.s.st.PutPlayerSnapshot(ctx, srv, name, at, b)
			}
			r.mu.Unlock()
			return
		}
		if !live(at) || time.Now().After(end) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func rawStats(b []byte) map[string]map[string]int64 {
	var raw struct {
		Stats map[string]map[string]int64 `json:"stats"`
	}
	_ = json.Unmarshal(b, &raw)
	return raw.Stats
}

// compteurs montrés ailleurs, ou qui avancent tout seuls
var quiet = map[string]bool{"play_time": true, "play_one_minute": true, "total_world_time": true, "time_since_death": true, "time_since_rest": true,
	"sneak_time": true, "leave_game": true, "deaths": true, "mob_kills": true, "player_kills": true, "damage_dealt": true, "damage_taken": true, "drop": true}

// did : différence entre deux fichiers de statistiques (nil si rien n'a changé).
func did(before, after []byte) *Did {
	old, cur := rawStats(before), rawStats(after)
	diff := func(cat string) map[string]int64 {
		out := map[string]int64{}
		for k, v := range cur["minecraft:"+cat] {
			if n := v - old["minecraft:"+cat][k]; n > 0 {
				out[k] = n
			}
		}
		return out
	}
	any := false
	group := func(cat string) Group {
		m := diff(cat)
		any = any || len(m) > 0
		return Group{total(m), top(m, 24)}
	}
	d := &Did{Mined: group("mined"), Used: group("used"), Crafted: group("crafted"), PickedUp: group("picked_up"), Dropped: group("dropped"),
		Broken: group("broken"), Killed: group("killed"), KilledBy: group("killed_by")}
	c := diff("custom")
	d.Deaths, d.PlayerKills = c["minecraft:deaths"], c["minecraft:player_kills"]
	d.DamageDealt, d.DamageTaken = c["minecraft:damage_dealt"]/10, c["minecraft:damage_taken"]/10
	dist, other := map[string]int64{}, map[string]int64{}
	for k, v := range c {
		k = strings.TrimPrefix(k, "minecraft:")
		if m, ok := strings.CutSuffix(k, "_one_cm"); ok {
			if v >= 100 {
				dist[m] = v / 100
				if m != "fall" {
					d.Meters += v / 100
				}
			}
		} else if !quiet[k] && !strings.HasPrefix(k, "damage_") {
			other[k] = v
		}
	}
	d.Distances, d.Other = top(dist, 20), top(other, 30)
	if !any && len(dist)+len(other) == 0 && d.Deaths == 0 {
		return nil
	}
	return d
}

// ---- actions depuis Craftarr ----

func (r *recorder) admin(ctx context.Context, srv, actor, name, action, text string) {
	r.mu.Lock()
	if t := r.by[srv]; t != nil && t.known[strings.ToLower(name)] != "" {
		name = t.known[strings.ToLower(name)]
	}
	r.mu.Unlock()
	r.add(ctx, srv, name, "admin", text, time.Now().UnixMilli(), EventData{Action: action, By: actor})
}

// ---- lecture ----

// History : une page de l'historique, du plus récent au plus ancien.
func (s *Service) History(ctx context.Context, srvID, name string, f store.PlayerEventFilter) (*History, error) {
	if !validName.MatchString(name) {
		return nil, ErrBadName
	}
	n := f.Limit
	f.Limit++
	evs, err := s.st.PlayerEvents(ctx, srvID, name, f)
	if err != nil {
		return nil, err
	}
	h := &History{Events: []HistoryEvent{}, More: len(evs) > n}
	for _, e := range evs[:min(n, len(evs))] {
		x := HistoryEvent{ID: e.ID, At: e.At, Type: e.Type, Detail: e.Detail}
		_ = json.Unmarshal(e.Data, &x.Data)
		h.Events = append(h.Events, x)
	}
	if h.Counts, h.First, err = s.st.PlayerEventCounts(ctx, srvID, name); err != nil {
		return nil, err
	}
	s.hist.mu.Lock()
	var cur session
	if t, err := s.hist.track(ctx, srvID); err == nil {
		cur = t.open[strings.ToLower(name)]
	}
	s.hist.mu.Unlock()
	if st, err := s.mgr.Status(srvID); err != nil || st.State != servers.Running || cur.since == 0 {
		return h, nil
	}
	h.Current = &CurrentSession{Since: cur.since}
	if base := s.st.PlayerSnapshot(ctx, srvID, name); base != nil {
		if b, at, _ := s.files(ctx, srvID, name); b != nil && at.UnixMilli() > cur.since {
			h.Current.Did, h.Current.AsOf = did(base, b), at.UnixMilli()
		}
	}
	return h, nil
}
