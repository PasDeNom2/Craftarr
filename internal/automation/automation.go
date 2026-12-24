// Package automation exécute les automatisations des serveurs.
//
// Déclencheurs : chaque jour à heure fixe, à intervalle, quand le serveur est vide depuis un moment,
// selon une expression cron, ou sur un événement (démarrage, plantage, arrivée d'un joueur…).
// Programme : une action simple (avec préavis aux joueurs avant un arrêt ou un redémarrage), ou une
// suite d'étapes (annonce, attente, commande, démarrer/arrêter/redémarrer, sauvegarde).
// Condition facultative sur les joueurs connectés, vérifiée au moment d'exécuter.
// Une échéance manquée pendant que Craftarr était arrêté n'est pas rattrapée.
package automation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/i18n"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

type Servers interface {
	Status(id string) (servers.Status, error)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Restart(ctx context.Context, id string) error
	Command(id, actor, cmd string) (string, error)
}

type Backups interface {
	Submit(srvID, trigger, note, by string) (tasks.Info, error)
}

// Tasks permet d'attendre la fin d'une sauvegarde avant l'étape suivante.
type Tasks interface {
	Get(ctx context.Context, id string) (tasks.Info, error)
}

// Actor : auteur des commandes et des entrées du journal.
const Actor = "automatisation"

// EventCooldown : délai minimal entre deux déclenchements d'une même automatisation par événement.
const EventCooldown = time.Minute

type Service struct {
	st   *store.Store
	mgr  Servers
	bk   Backups
	log  *slog.Logger
	loc  *time.Location
	boot time.Time

	Events events.Sink
	Tasks  Tasks
	now    func() time.Time
	sleep  func(ctx context.Context, d time.Duration) bool
	poll   time.Duration // attente d'un état ou d'une tâche
	queue  chan events.Event

	mu      sync.Mutex
	running map[string]bool      // automatisations en cours (préavis compris)
	empty   map[string]time.Time // serveur → vide depuis
	skipped map[string]time.Time // automatisation → dernier passage ignoré (condition non remplie)
	handled map[string]time.Time // dernière échéance lancée : jamais deux fois la même
	fired   map[string]time.Time // automatisation « empty » → période vide déjà traitée ; « event » → dernier déclenchement
}

func New(st *store.Store, mgr Servers, bk Backups, loc *time.Location, log *slog.Logger) *Service {
	if loc == nil {
		loc = time.Local
	}
	s := &Service{st: st, mgr: mgr, bk: bk, log: log, loc: loc, now: time.Now, poll: 2 * time.Second,
		queue: make(chan events.Event, 128), running: map[string]bool{}, empty: map[string]time.Time{}, fired: map[string]time.Time{}, skipped: map[string]time.Time{}, handled: map[string]time.Time{}}
	s.sleep = func(ctx context.Context, d time.Duration) bool {
		if d <= 0 {
			return ctx.Err() == nil
		}
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	s.boot = s.now()
	return s
}

func (s *Service) Location() *time.Location { return s.loc }

// ---- validation ----

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// TriggerEvents : événements qui peuvent déclencher une automatisation.
var TriggerEvents = []events.Kind{events.ServerStarted, events.ServerStopped, events.ServerCrashed,
	events.PlayerJoin, events.PlayerLeave, events.ServerEmpty}

const (
	MaxSteps    = 20
	MaxWaitStep = 3600            // secondes par attente
	MaxWaitAll  = 2 * time.Hour   // attentes cumulées
	MinCronGap  = 5 * time.Minute // cron plus fréquent refusé
)

func normCommand(c string) string {
	return strings.TrimPrefix(strings.Join(strings.Fields(c), " "), "/")
}

// Validate normalise et vérifie une définition.
func Validate(a *store.Automation) error {
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" || len([]rune(a.Name)) > 48 {
		return errors.New("le nom est obligatoire (48 caractères au plus)")
	}
	switch a.Action {
	case "restart", "stop", "start", "backup":
		a.Command, a.Steps = "", nil
	case "command":
		a.Command, a.Steps = normCommand(a.Command), nil
		if a.Command == "" || len(a.Command) > 200 {
			return errors.New("la commande est obligatoire (200 caractères au plus)")
		}
	case "steps":
		a.Command = ""
		if err := validateSteps(a.Steps); err != nil {
			return err
		}
	default:
		return errors.New("action inconnue")
	}
	switch a.Players {
	case "", "any":
		a.Players = "any"
	case "online", "empty":
	default:
		return errors.New("condition sur les joueurs inconnue")
	}
	a.Cron, a.Event = strings.Join(strings.Fields(a.Cron), " "), strings.TrimSpace(a.Event)
	switch a.Trigger {
	case "daily":
		if !hhmm.MatchString(a.At) {
			return errors.New("heure invalide (HH:MM)")
		}
		if a.Days <= 0 || a.Days > 127 {
			return errors.New("choisissez au moins un jour")
		}
		a.EveryMinutes = 0
	case "interval":
		if a.EveryMinutes < 15 || a.EveryMinutes > 7*24*60 {
			return errors.New("l'intervalle doit être compris entre 15 minutes et 7 jours")
		}
	case "empty":
		if a.EveryMinutes < 5 || a.EveryMinutes > 24*60 {
			return errors.New("la durée sans joueur doit être comprise entre 5 minutes et 24 heures")
		}
		if a.Action == "start" || a.Action == "restart" {
			return errors.New("un serveur vide peut être arrêté, sauvegardé ou recevoir une commande")
		}
		a.Players = "any" // par définition
	case "cron":
		c, err := ParseCron(a.Cron)
		if err != nil {
			return fmt.Errorf("expression cron : %w", err)
		}
		if c.Next(time.Now(), time.UTC).IsZero() {
			return errors.New("expression cron : aucune échéance")
		}
		if c.MinGap(time.Now(), time.UTC) < MinCronGap {
			return errors.New("expression cron trop fréquente (5 minutes d'écart au moins)")
		}
	case "event":
		ok := false
		for _, k := range TriggerEvents {
			ok = ok || string(k) == a.Event
		}
		if !ok {
			return errors.New("événement inconnu")
		}
		if loops(a) {
			return errors.New("cette automatisation se redéclencherait elle-même sans fin (un démarrage qui redémarre le serveur, par exemple)")
		}
	default:
		return errors.New("déclencheur inconnu")
	}
	if a.Trigger != "cron" {
		a.Cron = ""
	}
	if a.Trigger != "event" {
		a.Event = ""
	}
	if a.WarnMinutes < 0 || a.WarnMinutes > 30 {
		return errors.New("le préavis est de 30 minutes au plus")
	}
	if (a.Action != "restart" && a.Action != "stop") || a.Trigger == "empty" || a.Trigger == "event" {
		a.WarnMinutes = 0
	}
	if a.Trigger != "daily" {
		a.At, a.Days = "04:00", 127
	}
	if a.Trigger != "interval" && a.Trigger != "empty" {
		a.EveryMinutes = 0
	}
	return nil
}

func validateSteps(steps []store.Step) error {
	if len(steps) == 0 || len(steps) > MaxSteps {
		return fmt.Errorf("de 1 à %d étapes", MaxSteps)
	}
	var wait time.Duration
	for i := range steps {
		st := &steps[i]
		n := i + 1
		switch st.Type {
		case "say":
			st.Message = strings.Join(strings.Fields(st.Message), " ")
			if st.Message == "" || len(st.Message) > 200 {
				return fmt.Errorf("étape %d : message obligatoire (200 caractères au plus)", n)
			}
			*st = store.Step{Type: "say", Message: st.Message}
		case "wait":
			if st.Seconds < 1 || st.Seconds > MaxWaitStep {
				return fmt.Errorf("étape %d : attente de 1 seconde à 1 heure", n)
			}
			wait += time.Duration(st.Seconds) * time.Second
			*st = store.Step{Type: "wait", Seconds: st.Seconds}
		case "command":
			c := normCommand(st.Command)
			if c == "" || len(c) > 200 {
				return fmt.Errorf("étape %d : commande obligatoire (200 caractères au plus)", n)
			}
			*st = store.Step{Type: "command", Command: c}
		case "power":
			if st.Action != "start" && st.Action != "stop" && st.Action != "restart" {
				return fmt.Errorf("étape %d : démarrer, arrêter ou redémarrer", n)
			}
			*st = store.Step{Type: "power", Action: st.Action}
		case "backup":
			*st = store.Step{Type: "backup"}
		default:
			return fmt.Errorf("étape %d : type inconnu", n)
		}
	}
	if wait > MaxWaitAll {
		return errors.New("les attentes cumulées dépassent 2 heures")
	}
	return nil
}

// loops : l'action relancerait l'événement qui la déclenche.
func loops(a *store.Automation) bool {
	powers := map[string]bool{}
	if a.Action == "steps" {
		for _, st := range a.Steps {
			if st.Type == "power" {
				powers[st.Action] = true
			}
		}
	} else {
		powers[a.Action] = true
	}
	switch events.Kind(a.Event) {
	case events.ServerStarted:
		return powers["start"] || powers["restart"]
	case events.ServerStopped:
		return powers["stop"] && powers["start"] // arrêter puis démarrer : nouvel arrêt plus tard, etc.
	}
	return false
}

// ---- planning ----

// Next : prochaine échéance strictement après ref (daily, interval, cron) ; zéro sinon.
func Next(a store.Automation, ref time.Time, loc *time.Location) time.Time {
	switch a.Trigger {
	case "daily":
		var h, m int
		fmt.Sscanf(a.At, "%d:%d", &h, &m)
		r := ref.In(loc)
		for i := 0; i <= 8; i++ {
			d := r.AddDate(0, 0, i)
			t := time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, loc)
			wd := (int(t.Weekday()) + 6) % 7 // lundi = 0
			if t.After(ref) && a.Days&(1<<wd) != 0 {
				return t
			}
		}
	case "interval":
		every := time.Duration(a.EveryMinutes) * time.Minute
		if every <= 0 {
			return time.Time{}
		}
		base := time.UnixMilli(max(a.LastRunAt, a.UpdatedAt))
		n := base.Add(every)
		if !n.After(ref) { // échéances manquées : pas de rattrapage, on se cale sur la grille
			k := ref.Sub(base)/every + 1
			n = base.Add(k * every)
		}
		return n
	case "cron":
		if c, err := ParseCron(a.Cron); err == nil {
			return c.Next(ref, loc)
		}
	}
	return time.Time{}
}

// NextRun : prochaine exécution affichée (après la dernière exécution, la modification et le démarrage de Craftarr).
func (s *Service) NextRun(a store.Automation) time.Time {
	if !a.Enabled {
		return time.Time{}
	}
	// la référence ne bouge qu'après une exécution, un passage ignoré, une modification ou un redémarrage de Craftarr :
	// une échéance atteinte reste donc la même jusqu'à ce qu'elle soit exécutée
	ref := time.UnixMilli(max(a.LastRunAt, a.UpdatedAt))
	if s.boot.After(ref) {
		ref = s.boot
	}
	s.mu.Lock()
	if sk := s.skipped[a.ID]; sk.After(ref) {
		ref = sk
	}
	s.mu.Unlock()
	return Next(a, ref, s.loc)
}

// ---- déclenchement ----

// Run vérifie les échéances toutes les 15 s et traite les événements.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case e := <-s.queue:
			s.OnEvent(ctx, e)
			// vider les événements en attente avant la prochaine passe
			for len(s.queue) > 0 {
				s.OnEvent(ctx, <-s.queue)
			}
		}
	}
}

// Sink reçoit les événements de l'instance (non bloquant : un événement est perdu si la file est pleine).
func (s *Service) Sink(e events.Event) {
	select {
	case s.queue <- e:
	default:
	}
}

// OnEvent lance les automatisations « sur événement » correspondantes.
func (s *Service) OnEvent(ctx context.Context, e events.Event) {
	if e.Server == "" {
		return
	}
	list, err := s.st.Automations(ctx, e.Server)
	if err != nil {
		return
	}
	now := s.now()
	for _, a := range list {
		if !a.Enabled || a.Trigger != "event" || a.Event != string(e.Kind) {
			continue
		}
		s.mu.Lock()
		last := s.fired[a.ID]
		recent := !last.IsZero() && now.Sub(last) < EventCooldown
		if !recent {
			s.fired[a.ID] = now
		}
		s.mu.Unlock()
		if recent {
			continue
		}
		s.launch(ctx, a, now, "événement : "+eventLabel(e.Kind))
	}
}

func eventLabel(k events.Kind) string {
	for _, c := range events.Catalog {
		if c.Kind == k {
			return strings.ToLower(c.Label)
		}
	}
	return string(k)
}

// Tick : une passe du planificateur (appelée aussi par les tests).
func (s *Service) Tick(ctx context.Context) {
	all, err := s.st.AllAutomations(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("automatisations", "err", err)
		}
		return
	}
	s.tick(ctx, all)
}

func (s *Service) tick(ctx context.Context, all []store.Automation) {
	now := s.now()
	s.trackEmpty(all, now)
	for _, a := range all {
		if !a.Enabled {
			continue
		}
		switch a.Trigger {
		case "daily", "interval", "cron":
			due := s.NextRun(a)
			if due.IsZero() || now.Before(due.Add(-time.Duration(a.WarnMinutes)*time.Minute)) {
				continue
			}
			// a peut dater d'avant la fin de l'exécution précédente : l'échéance, elle, ne trompe pas
			s.mu.Lock()
			again := s.handled[a.ID].Equal(due)
			if !again && !s.running[a.ID] {
				s.handled[a.ID] = due
			}
			s.mu.Unlock()
			if again {
				continue
			}
			s.launch(ctx, a, due, map[string]string{"daily": "heure fixe", "interval": "intervalle", "cron": "cron"}[a.Trigger])
		case "empty":
			s.mu.Lock()
			since, isEmpty := s.empty[a.ServerID]
			done := s.fired[a.ID].Equal(since)
			s.mu.Unlock()
			if isEmpty && !done && now.Sub(since) >= time.Duration(a.EveryMinutes)*time.Minute {
				s.mu.Lock()
				s.fired[a.ID] = since
				s.mu.Unlock()
				s.launch(ctx, a, now, "serveur vide")
			}
		}
	}
}

// trackEmpty note depuis quand chaque serveur en marche n'a plus de joueur.
func (s *Service) trackEmpty(all []store.Automation, now time.Time) {
	seen := map[string]bool{}
	for _, a := range all {
		if a.Trigger != "empty" || seen[a.ServerID] {
			continue
		}
		seen[a.ServerID] = true
		st, err := s.mgr.Status(a.ServerID)
		s.mu.Lock()
		if err != nil || st.State != servers.Running || st.Players == nil || st.Players.Online > 0 {
			delete(s.empty, a.ServerID)
		} else if _, ok := s.empty[a.ServerID]; !ok {
			s.empty[a.ServerID] = now
		}
		s.mu.Unlock()
	}
}

func (s *Service) launch(ctx context.Context, a store.Automation, due time.Time, reason string) {
	s.mu.Lock()
	if s.running[a.ID] {
		s.mu.Unlock()
		return
	}
	s.running[a.ID] = true
	s.mu.Unlock()
	go func() {
		defer func() { s.mu.Lock(); delete(s.running, a.ID); s.mu.Unlock() }()
		s.warn(ctx, a, due)
		if ctx.Err() != nil {
			return
		}
		s.execute(ctx, a, reason)
	}()
}

// RunNow exécute tout de suite, sans préavis ni condition. Erreur si elle tourne déjà.
func (s *Service) RunNow(ctx context.Context, a store.Automation) error {
	s.mu.Lock()
	if s.running[a.ID] {
		s.mu.Unlock()
		return errors.New("cette automatisation est déjà en cours")
	}
	s.running[a.ID] = true
	s.mu.Unlock()
	go func() {
		defer func() { s.mu.Lock(); delete(s.running, a.ID); s.mu.Unlock() }()
		a.Players = "any"
		s.execute(ctx, a, "manuelle")
	}()
	return nil
}

// Running : l'automatisation est-elle en cours ?
func (s *Service) Running(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[id]
}

// warn prévient les joueurs (préavis, 1 min, 10 s) puis attend l'échéance. Mode simple uniquement.
func (s *Service) warn(ctx context.Context, a store.Automation, due time.Time) {
	verb := map[string]string{"restart": "Redémarrage", "stop": "Arrêt"}[a.Action]
	marks := []time.Duration{time.Duration(a.WarnMinutes) * time.Minute, time.Minute, 10 * time.Second}
	for i, d := range marks {
		if a.WarnMinutes == 0 || d > time.Duration(a.WarnMinutes)*time.Minute || (i > 0 && d == marks[0]) {
			continue
		}
		if s.now().After(due.Add(-d).Add(5 * time.Second)) { // annonce déjà dépassée : elle serait fausse
			continue
		}
		if !s.sleep(ctx, due.Add(-d).Sub(s.now())) {
			return
		}
		if s.online(a.ServerID) > 0 {
			s.mgr.Command(a.ServerID, Actor, "say "+i18n.T(verb+" du serveur dans "+human(d)+"."))
		}
	}
	s.sleep(ctx, due.Sub(s.now()))
}

// online : joueurs connectés (-1 si le serveur ne tourne pas ou si le nombre est inconnu).
func (s *Service) online(id string) int {
	st, err := s.mgr.Status(id)
	if err != nil || st.State != servers.Running || st.Players == nil {
		return -1
	}
	return st.Players.Online
}

func human(d time.Duration) string {
	if d >= time.Minute {
		n := int(d / time.Minute)
		if n == 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", n)
	}
	return fmt.Sprintf("%d secondes", int(d/time.Second))
}

// ---- exécution ----

// execute vérifie la condition, exécute, enregistre le résultat, l'historique, l'audit et l'événement.
func (s *Service) execute(ctx context.Context, a store.Automation, reason string) {
	bg := context.WithoutCancel(ctx)
	start := s.now()
	if why := s.condition(a); why != "" {
		// passage ignoré : noté dans l'historique seulement (pas de notification pour un non-événement)
		s.mu.Lock()
		s.skipped[a.ID] = start // échéance traitée : la suivante est la prochaine du planning
		s.mu.Unlock()
		s.st.AddAutomationRun(bg, a.ID, store.AutomationRun{At: start.UnixMilli(), Status: "skipped", Reason: reason, Detail: why})
		return
	}
	var ok bool
	var detail string
	if a.Action == "steps" {
		ok, detail = s.steps(ctx, a)
	} else {
		ok, detail = s.do(ctx, a)
	}
	end := s.now()
	ts := end.UnixMilli()
	if err := s.st.SetAutomationRun(bg, a.ID, ts, ok, detail); err != nil {
		s.log.Warn("automatisation", "err", err)
	}
	status := "ok"
	if !ok {
		status = "failed"
	}
	s.st.AddAutomationRun(bg, a.ID, store.AutomationRun{At: start.UnixMilli(), DurationMS: end.Sub(start).Milliseconds(), Status: status, Reason: reason, Detail: detail})
	name, slug := a.ServerID, a.ServerID
	if sv, err := s.st.ServerByID(bg, a.ServerID); err == nil {
		name, slug = sv.Name, sv.Slug
	}
	s.st.Audit(bg, store.AuditEntry{Actor: Actor + " · " + a.Name, Action: "automation." + a.Action, Target: slug, Detail: detail})
	if s.Events != nil {
		ev := events.Event{Kind: events.AutomationDone, Server: a.ServerID, ServerName: name, At: ts,
			Text: fmt.Sprintf("« %s » sur %s : %s", a.Name, name, firstLine(detail))}
		if !ok {
			ev.Kind, ev.Bad = events.AutomationFailed, true
		}
		s.Events(ev)
	}
}

// condition : raison de ne pas exécuter, ou "".
func (s *Service) condition(a store.Automation) string {
	if a.Players == "" || a.Players == "any" {
		return ""
	}
	n := s.online(a.ServerID)
	switch {
	case n < 0 && a.Players == "online":
		return "ignorée : serveur arrêté ou nombre de joueurs inconnu"
	case n < 0:
		st, err := s.mgr.Status(a.ServerID)
		if err == nil && st.State != servers.Running {
			return "" // serveur arrêté : personne n'est connecté
		}
		return "ignorée : nombre de joueurs inconnu"
	case a.Players == "online" && n == 0:
		return "ignorée : aucun joueur connecté"
	case a.Players == "empty" && n > 0:
		return fmt.Sprintf("ignorée : %d joueur(s) connecté(s)", n)
	}
	return ""
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func (s *Service) do(ctx context.Context, a store.Automation) (bool, string) {
	if _, err := s.mgr.Status(a.ServerID); err != nil {
		return false, "serveur introuvable"
	}
	switch a.Action {
	case "restart", "stop", "start":
		return s.power(context.WithoutCancel(ctx), a.ServerID, a.Action)
	case "backup":
		return s.backup(a)
	case "command":
		return s.command(a.ServerID, a.Command)
	}
	return false, "action inconnue"
}

func (s *Service) up(id string) bool {
	st, err := s.mgr.Status(id)
	return err == nil && (st.State == servers.Running || st.State == servers.Starting)
}

func (s *Service) power(ctx context.Context, id, action string) (bool, string) {
	up := s.up(id)
	switch action {
	case "restart":
		if !up {
			return true, "serveur arrêté : rien à redémarrer"
		}
		if err := s.mgr.Restart(ctx, id); err != nil {
			return false, "redémarrage impossible : " + err.Error()
		}
		return true, "redémarrage lancé"
	case "stop":
		if !up {
			return true, "serveur déjà arrêté"
		}
		if err := s.mgr.Stop(ctx, id); err != nil {
			return false, "arrêt impossible : " + err.Error()
		}
		return true, "arrêt lancé"
	case "start":
		if up {
			return true, "serveur déjà démarré"
		}
		if err := s.mgr.Start(ctx, id); err != nil {
			return false, "démarrage impossible : " + err.Error()
		}
		return true, "démarrage lancé"
	}
	return false, "action inconnue"
}

func (s *Service) backup(a store.Automation) (bool, string) {
	// « by » est un id de compte (clé étrangère vers users) : aucun pour une automatisation.
	if _, err := s.bk.Submit(a.ServerID, "planifiée", a.Name, ""); err != nil {
		return false, "sauvegarde impossible : " + err.Error()
	}
	return true, "sauvegarde lancée"
}

func (s *Service) command(id, cmd string) (bool, string) {
	st, err := s.mgr.Status(id)
	if err != nil || st.State != servers.Running {
		return true, "serveur arrêté : commande non envoyée"
	}
	out, err := s.mgr.Command(id, Actor, cmd)
	if err != nil {
		return false, "commande refusée : " + err.Error()
	}
	if out = strings.TrimSpace(out); out != "" {
		return true, "/" + cmd + " → " + truncate(out, 200)
	}
	return true, "/" + cmd + " envoyée"
}

// steps exécute la suite ; s'arrête à la première étape en échec. Le détail liste chaque étape.
func (s *Service) steps(ctx context.Context, a store.Automation) (bool, string) {
	bg := context.WithoutCancel(ctx)
	var log []string
	add := func(i int, line string) { log = append(log, fmt.Sprintf("%d. %s", i+1, line)) }
	summary := func(ok bool) (bool, string) {
		head := fmt.Sprintf("%d étape(s) exécutée(s)", len(log))
		if !ok {
			head = "arrêtée à l'étape " + fmt.Sprint(len(log))
		}
		return ok, head + "\n" + strings.Join(log, "\n")
	}
	for i, st := range a.Steps {
		switch st.Type {
		case "say":
			if s.online(a.ServerID) < 0 {
				add(i, "annonce non envoyée (serveur arrêté)")
				continue
			}
			if _, err := s.mgr.Command(a.ServerID, Actor, "say "+st.Message); err != nil {
				add(i, "annonce refusée : "+err.Error())
				return summary(false)
			}
			add(i, "annonce : "+truncate(st.Message, 80))
		case "wait":
			if !s.sleep(ctx, time.Duration(st.Seconds)*time.Second) {
				add(i, "interrompue (arrêt de Craftarr)")
				return summary(false)
			}
			add(i, "attente "+human(time.Duration(st.Seconds)*time.Second))
		case "command":
			ok, d := s.command(a.ServerID, st.Command)
			add(i, d)
			if !ok {
				return summary(false)
			}
		case "power":
			ok, d := s.power(bg, a.ServerID, st.Action)
			add(i, d)
			if !ok {
				return summary(false)
			}
			// la suite (commande, annonce, sauvegarde) a besoin d'un état stable
			if i < len(a.Steps)-1 && strings.HasSuffix(d, "lancé") {
				want := servers.Running
				if st.Action == "stop" {
					want = servers.Stopped
				}
				if !s.waitState(ctx, a.ServerID, want, 10*time.Minute) {
					add(i, "état attendu non atteint en 10 minutes")
					return summary(false)
				}
			}
		case "backup":
			info, err := s.bk.Submit(a.ServerID, "planifiée", a.Name, "")
			if err != nil {
				add(i, "sauvegarde impossible : "+err.Error())
				return summary(false)
			}
			if i < len(a.Steps)-1 && s.Tasks != nil && info.ID != "" {
				state, msg := s.waitTask(ctx, info.ID, 2*time.Hour)
				if state != "succeeded" {
					add(i, "sauvegarde "+msg)
					return summary(false)
				}
				add(i, "sauvegarde terminée")
			} else {
				add(i, "sauvegarde lancée")
			}
		}
	}
	return summary(true)
}

func (s *Service) waitState(ctx context.Context, id string, want servers.State, limit time.Duration) bool {
	end := s.now().Add(limit)
	for s.now().Before(end) {
		if st, err := s.mgr.Status(id); err == nil && st.State == want {
			return true
		}
		if !s.sleep(ctx, s.poll) {
			return false
		}
	}
	return false
}

func (s *Service) waitTask(ctx context.Context, id string, limit time.Duration) (string, string) {
	end := s.now().Add(limit)
	for s.now().Before(end) {
		info, err := s.Tasks.Get(context.WithoutCancel(ctx), id)
		if err != nil {
			return "failed", "introuvable"
		}
		switch info.State {
		case "succeeded":
			return info.State, "terminée"
		case "failed":
			return info.State, "en échec : " + info.Error
		case "cancelled":
			return info.State, "annulée"
		}
		if !s.sleep(ctx, s.poll) {
			return "cancelled", "interrompue (arrêt de Craftarr)"
		}
	}
	return "failed", "trop longue (plus de 2 heures)"
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
