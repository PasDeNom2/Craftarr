package world

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/install"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// Prégénération avec Chunky (mod ou plugin, installé depuis Modrinth à l'activation). Toutes les 5 s, sur
// chaque serveur en marche où elle est active : démarrage de la tâche, pause dès qu'un joueur se connecte
// (pas de lag en jeu), reprise quand le serveur est vide, suivi de la progression, dimension suivante, fin.

// Dimensions prégénérables, dans l'ordre de génération.
var Dimensions = []string{"minecraft:overworld", "minecraft:the_nether", "minecraft:the_end"}

const (
	pregenTick  = 5 * time.Second
	pregenActor = "prégénération"
)

// États de la prégénération.
const (
	PgIdle         = ""
	PgInstalling   = "installing"
	PgNeedsRestart = "needs_restart"
	PgWaiting      = "waiting" // prête, jamais commencée : des joueurs sont connectés
	PgRunning      = "running"
	PgPaused       = "paused"
	PgDone         = "done"
	PgError        = "error"
	PgUnsupported  = "unsupported"
)

var (
	ErrPregenUnsupported = errors.New("la prégénération demande un serveur Paper, Purpur, Fabric, Forge, NeoForge ou Quilt : Chunky est un mod ou un plugin")
	ErrBadPregen         = errors.New("réglages de prégénération invalides")
)

// worldsOf : dimensions choisies, dans l'ordre de Dimensions (le monde principal par défaut).
func worldsOf(p *store.Pregen) []string {
	want := strings.Split(p.Worlds, ",")
	var out []string
	for _, d := range Dimensions {
		if slices.Contains(want, d) {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		out = Dimensions[:1]
	}
	return out
}

// NormalizeWorlds valide une liste de dimensions et la remet dans l'ordre.
func NormalizeWorlds(list []string) (string, error) {
	for _, w := range list {
		if !slices.Contains(Dimensions, w) {
			return "", ErrBadPregen
		}
	}
	p := store.Pregen{Worlds: strings.Join(list, ",")}
	return strings.Join(worldsOf(&p), ","), nil
}

// overall : progression totale, dimensions terminées comprises.
func overall(p *store.Pregen, percent float64) float64 {
	n := len(worldsOf(p))
	i := min(p.WorldIndex, n-1)
	return math.Round((float64(i)*100+percent)/float64(n)*10) / 10
}

var (
	colorCodes = regexp.MustCompile(`[§&][0-9a-fk-or]`)
	reUnknown  = regexp.MustCompile(`(?i)unknown (or incomplete )?command|incorrect argument`)
	reProgress = regexp.MustCompile(`(?i)Processed:\s*([\d,.]+)\s*chunks\s*\(([\d.,]+)%\)(?:,\s*ETA:\s*([\d:]+))?`)
	reNoTask   = regexp.MustCompile(`(?i)no tasks?`)
)

func strip(s string) string { return colorCodes.ReplaceAllString(s, "") }

// parseProgress lit la réponse de « chunky progress » (ok = false : aucune tâche en cours).
func parseProgress(text string) (percent float64, eta string, ok bool) {
	m := reProgress.FindStringSubmatch(strip(text))
	if m == nil {
		return 0, "", false
	}
	v, err := strconv.ParseFloat(strings.Replace(m[2], ",", ".", 1), 64)
	if err != nil {
		return 0, "", false
	}
	return v, m[3], true
}

// PregenLive : détail du dernier relevé, pour l'affichage (non enregistré).
type PregenLive struct {
	Chunks, Total int64
	Rate          float64 // tronçons par seconde
}

var reRate = regexp.MustCompile(`(?i)Rate:\s*([\d.,]+)`)

func parseLive(text string, percent float64) (l PregenLive) {
	text = strip(text)
	if m := reProgress.FindStringSubmatch(text); m != nil {
		l.Chunks, _ = strconv.ParseInt(strings.NewReplacer(",", "", ".", "").Replace(m[1]), 10, 64)
	}
	if percent > 0 {
		l.Total = int64(math.Round(float64(l.Chunks) * 100 / percent))
	}
	if m := reRate.FindStringSubmatch(text); m != nil {
		l.Rate, _ = strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
	}
	return l
}

func (s *Service) setLive(srvID string, l PregenLive) {
	s.pgMu.Lock()
	defer s.pgMu.Unlock()
	if s.pgLive == nil {
		s.pgLive = map[string]PregenLive{}
	}
	s.pgLive[srvID] = l
}

// Live : dernier relevé connu d'un serveur.
func (s *Service) Live(srvID string) PregenLive {
	s.pgMu.Lock()
	defer s.pgMu.Unlock()
	return s.pgLive[srvID]
}

func (s *Service) pregenChanged(srvID string) {
	if s.OnPregen != nil {
		s.OnPregen(srvID)
	}
}

var chunkyJar = regexp.MustCompile(`(?i)^chunky[-_.].*\.jar$`)

// hasChunky : le jar de Chunky (pas ChunkyBorder) est-il dans le dossier des mods ou des plugins ?
func hasChunky(dir string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		n := e.Name()
		if chunkyJar.MatchString(n) && !strings.HasPrefix(strings.ToLower(n), "chunkyborder") {
			return true
		}
	}
	return false
}

// disablePauseWhenEmpty : un serveur 1.21.2+ vide met le jeu en pause, et ne générerait plus rien.
// Renvoie true si server.properties a été modifié (effectif au prochain démarrage).
func disablePauseWhenEmpty(dir string) bool {
	p := filepath.Join(dir, "server.properties")
	b, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	re := regexp.MustCompile(`(?m)^pause-when-empty-seconds=.*$`)
	s := string(b)
	switch {
	case regexp.MustCompile(`(?m)^pause-when-empty-seconds=0\s*$`).MatchString(s):
		return false
	case re.MatchString(s):
		s = re.ReplaceAllString(s, "pause-when-empty-seconds=0")
	default:
		s = strings.TrimRight(s, "\n") + "\npause-when-empty-seconds=0\n"
	}
	return os.WriteFile(p, []byte(s), 0o644) == nil
}

// PregenSupported : Chunky existe-t-il pour ce serveur (mod ou plugin) ?
func PregenSupported(srv *store.Server) bool { return install.Loader(srv) != "" }

// SetPregen enregistre les réglages. Changer le rayon ou les dimensions recommence la prégénération ;
// la désactiver met la tâche en pause : la réactiver reprend où elle en était.
func (s *Service) SetPregen(ctx context.Context, srvID string, enabled bool, radius int, worlds string, pausePlayers bool) (store.Pregen, error) {
	if radius < 100 || radius > 50000 {
		return store.Pregen{}, ErrBadPregen
	}
	srv, err := s.cmd.Server(srvID)
	if err != nil {
		return store.Pregen{}, err
	}
	if enabled && !PregenSupported(&srv) {
		return store.Pregen{}, ErrPregenUnsupported
	}
	s.pgMu.Lock()
	defer s.pgMu.Unlock()
	p, err := s.st.PregenOf(ctx, srvID)
	if err != nil {
		return p, err
	}
	changed := p.Radius != radius || p.Worlds != worlds
	if changed && (p.Status == PgRunning || p.Status == PgPaused || p.Progress > 0) {
		s.cancelTask(srvID)
	}
	pause := !changed && !enabled && p.Status == PgRunning
	if changed || p.Status == PgError || p.Status == PgUnsupported {
		p.Status, p.Progress, p.WorldIndex, p.ETA, p.Message = PgIdle, 0, 0, "", ""
	}
	if !enabled && p.Status != PgDone {
		p.Status, p.ETA, p.Message = PgIdle, "", ""
	}
	p.Enabled, p.Radius, p.Worlds, p.PausePlayers = enabled, radius, worlds, pausePlayers
	if err := s.st.SavePregen(ctx, &p); err != nil {
		return p, err
	}
	s.pregenChanged(srvID)
	if pause { // sans attendre la réponse d'un serveur chargé
		go s.pauseTask(srvID)
	}
	if enabled {
		go s.tickOne(context.WithoutCancel(ctx), srvID)
	}
	return p, nil
}

// resetPregen : nouveau monde (import, changement de profil) : la prégénération recommence.
func (s *Service) resetPregen(ctx context.Context, srvID string) {
	s.pgMu.Lock()
	defer s.pgMu.Unlock()
	p, err := s.st.PregenOf(ctx, srvID)
	if err != nil || (p.Status == PgIdle && p.Progress == 0) {
		return
	}
	p.Status, p.Progress, p.WorldIndex, p.ETA, p.Message = PgIdle, 0, 0, "", ""
	s.st.SavePregen(ctx, &p)
	s.pregenChanged(srvID)
}

func (s *Service) cancelTask(srvID string) {
	if st, err := s.cmd.Status(srvID); err != nil || st.State != servers.Running {
		return
	}
	s.cmd.Command(srvID, pregenActor, "chunky cancel")
	s.cmd.Command(srvID, pregenActor, "chunky confirm")
}

func (s *Service) pauseTask(srvID string) {
	if st, err := s.cmd.Status(srvID); err == nil && st.State == servers.Running {
		s.cmd.Command(srvID, pregenActor, "chunky pause")
	}
}

// markRun retient qu'une tâche tourne depuis ce démarrage du serveur (StartedAt) : si elle disparaît ensuite sans
// redémarrage, c'est qu'elle est finie ; sinon, elle a été perdue (arrêt brutal).
func (s *Service) markRun(srvID string, startedAt int64) {
	s.pgMu.Lock()
	defer s.pgMu.Unlock()
	if s.pgRun == nil {
		s.pgRun = map[string]int64{}
	}
	s.pgRun[srvID] = startedAt
}

func (s *Service) sameRun(srvID string, startedAt int64) bool {
	s.pgMu.Lock()
	defer s.pgMu.Unlock()
	at, ok := s.pgRun[srvID]
	return ok && at == startedAt
}

// RunPregen : boucle de la prégénération.
func (s *Service) RunPregen(ctx context.Context) {
	t := time.NewTicker(pregenTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		list, err := s.st.PregenEnabled(ctx)
		if err != nil {
			continue
		}
		for _, p := range list {
			s.tickOne(ctx, p.ServerID)
		}
	}
}

func (s *Service) tickOne(ctx context.Context, srvID string) {
	s.pgMu.Lock()
	if s.pgBusy[srvID] {
		s.pgMu.Unlock()
		return
	}
	s.pgBusy[srvID] = true
	s.pgMu.Unlock()
	defer func() {
		s.pgMu.Lock()
		delete(s.pgBusy, srvID)
		s.pgMu.Unlock()
	}()
	if err := s.tick(ctx, srvID); err != nil && s.log != nil {
		s.log.Debug("prégénération", "serveur", srvID, "err", err)
	}
}

func (s *Service) save(ctx context.Context, p *store.Pregen) error {
	s.pgMu.Lock()
	defer s.pgMu.Unlock()
	// la configuration a pu changer pendant le tour (désactivation, nouveau rayon) : elle prime
	cur, err := s.st.PregenOf(ctx, p.ServerID)
	if err == nil && !cur.Enabled && p.Status == PgRunning { // désactivée pendant que ce tour relançait la tâche
		go s.pauseTask(p.ServerID)
	}
	if err == nil && (!cur.Enabled || cur.Radius != p.Radius || cur.Worlds != p.Worlds || cur.PausePlayers != p.PausePlayers) {
		return nil
	}
	if err := s.st.SavePregen(ctx, p); err != nil {
		return err
	}
	s.pregenChanged(p.ServerID)
	return nil
}

// tick : un tour de pilotage d'un serveur.
func (s *Service) tick(ctx context.Context, srvID string) error {
	p, err := s.st.PregenOf(ctx, srvID)
	if err != nil || !p.Enabled || p.Status == PgDone || p.Status == PgUnsupported {
		return err
	}
	if p.Status == PgError && time.Since(time.UnixMilli(p.UpdatedAt)) < time.Minute { // nouvel essai chaque minute
		return nil
	}
	st, err := s.cmd.Status(srvID)
	if err != nil || st.State != servers.Running {
		return err
	}
	srv, err := s.cmd.Server(srvID)
	if err != nil {
		return err
	}
	loader := install.Loader(&srv)
	if loader == "" {
		p.Status, p.Message = PgUnsupported, ErrPregenUnsupported.Error()
		return s.save(ctx, &p)
	}
	dir := s.cmd.ServerDir(srvID)
	// Chunky absent (activation, ou mise à jour du modpack qui a remplacé les mods) : installation
	if !hasChunky(filepath.Join(dir, content.ModDir(loader))) {
		s.pgMu.Lock()
		tried, ok := s.pgTried[srvID]
		s.pgMu.Unlock()
		if ok && time.Since(tried) < 10*time.Minute {
			if p.Status != PgInstalling && p.Status != PgError {
				p.Status = PgInstalling
				return s.save(ctx, &p)
			}
			return nil
		}
		if ok && p.Status == PgInstalling {
			p.Status, p.Message = PgError, "Chunky n'a pas pu être installé : aucune version pour "+loader+" "+srv.MCVersion+" sur Modrinth ?"
			s.pgMu.Lock()
			delete(s.pgTried, srvID)
			s.pgMu.Unlock()
			return s.save(ctx, &p)
		}
		s.pgMu.Lock()
		s.pgTried[srvID] = time.Now()
		s.pgMu.Unlock()
		p.Status, p.Message = PgInstalling, ""
		if err := s.addChunky(srvID); err != nil {
			p.Status, p.Message = PgError, "Installation de Chunky impossible : "+err.Error()
		}
		return s.save(ctx, &p)
	}
	s.pgMu.Lock()
	delete(s.pgTried, srvID)
	s.pgMu.Unlock()
	// server.properties n'est lu qu'au démarrage : tant que le serveur n'a pas redémarré depuis la
	// modification, Chunky s'arrêterait dès qu'il se vide
	changed := disablePauseWhenEmpty(dir)
	s.pgMu.Lock()
	if changed {
		s.pgProps[srvID] = st.StartedAt
	}
	at, waiting := s.pgProps[srvID]
	restart := waiting && at == st.StartedAt
	if waiting && !restart {
		delete(s.pgProps, srvID)
	}
	s.pgMu.Unlock()

	probe, err := s.cmd.Query(srvID, "chunky progress")
	if err != nil {
		return err // RCON pas encore prêt
	}
	probe = strip(probe)
	if reUnknown.MatchString(probe) || restart {
		// jar présent mais pas chargé : le serveur a démarré avant l'installation
		if p.Status != PgNeedsRestart {
			p.Status, p.Message = PgNeedsRestart, ""
			return s.save(ctx, &p)
		}
		return nil
	}
	players := 0
	if st.Players != nil {
		players = st.Players.Online
	}
	pause := p.PausePlayers && players > 0
	if pct, eta, ok := parseProgress(probe); ok {
		s.setLive(srvID, parseLive(probe, pct))
		s.markRun(srvID, st.StartedAt)
		p.Progress = overall(&p, pct)
		if pause {
			s.cmd.Command(srvID, pregenActor, "chunky pause")
			p.Status, p.ETA, p.Message = PgPaused, "", "players"
		} else {
			p.Status, p.ETA, p.Message = PgRunning, eta, ""
		}
		return s.save(ctx, &p)
	}
	// aucune tâche en cours
	if pause {
		switch p.Status {
		case PgPaused, PgWaiting:
			return nil
		case PgRunning:
			p.Status, p.ETA, p.Message = PgPaused, "", "players"
		default: // rien n'a commencé : le dire, au lieu de garder l'état précédent (« redémarrez le serveur »)
			p.Status, p.ETA, p.Message = PgWaiting, "", ""
		}
		return s.save(ctx, &p)
	}
	switch p.Status {
	case PgIdle, PgInstalling, PgNeedsRestart, PgError, PgWaiting:
		if p.Progress > 0 {
			// reprise après un redémarrage
			if out, err := s.cmd.Command(srvID, pregenActor, "chunky continue"); err == nil && !reNoTask.MatchString(strip(out)) {
				s.markRun(srvID, st.StartedAt)
				p.Status, p.Message = PgRunning, ""
				return s.save(ctx, &p)
			}
		}
		return s.startWorld(ctx, srvID, st.StartedAt, &p)
	}
	// en cours ou en pause sans tâche active : dimension terminée, ou tâche interrompue
	out, err := s.cmd.Command(srvID, pregenActor, "chunky continue")
	if err != nil {
		return err
	}
	if !reNoTask.MatchString(strip(out)) {
		s.markRun(srvID, st.StartedAt)
		p.Status, p.Message = PgRunning, ""
		return s.save(ctx, &p)
	}
	if !s.sameRun(srvID, st.StartedAt) {
		// serveur ou machine arrêtés brutalement : Chunky a oublié sa tâche. Elle est relancée (les tronçons déjà
		// générés sont passés rapidement), au lieu d'être déclarée terminée.
		return s.startWorld(ctx, srvID, st.StartedAt, &p)
	}
	if next := p.WorldIndex + 1; next < len(worldsOf(&p)) {
		p.WorldIndex = next
		p.Progress, p.ETA = overall(&p, 0), ""
		return s.startWorld(ctx, srvID, st.StartedAt, &p)
	}
	p.Status, p.Progress, p.ETA, p.Message = PgDone, 100, "", ""
	return s.save(ctx, &p)
}

// startWorld démarre la tâche de la dimension en cours. Le monde principal est centré sur le point
// d'apparition, le Nether et l'End sur 0,0 (portails, île principale).
func (s *Service) startWorld(ctx context.Context, srvID string, startedAt int64, p *store.Pregen) error {
	s.setLive(srvID, PregenLive{})
	worlds := worldsOf(p)
	w := worlds[min(p.WorldIndex, len(worlds)-1)]
	send := func(c string) string {
		out, _ := s.cmd.Command(srvID, pregenActor, c)
		return strip(out)
	}
	send("chunky quiet 60") // une ligne de progression par minute dans la console, au lieu d'une par seconde
	send("chunky world " + w)
	if w == Dimensions[0] {
		send("chunky spawn")
	} else {
		send("chunky center 0 0")
	}
	send("chunky radius " + strconv.Itoa(p.Radius))
	out := send("chunky start")
	if regexp.MustCompile(`(?i)already (started|running)|to start a new task`).MatchString(out) {
		out = send("chunky confirm")
	}
	if regexp.MustCompile(`(?i)task started|continuing|started`).MatchString(out) {
		s.markRun(srvID, startedAt)
		p.Status, p.Message = PgRunning, ""
	} else {
		p.Status, p.Message = PgError, firstLine(out, "Réponse inattendue de Chunky")
	}
	return s.save(ctx, p)
}

func firstLine(s, fallback string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return fallback
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// Pregenerating : une pré-génération est en cours ou en attente ; le serveur ne doit pas se mettre en veille.
func (s *Service) Pregenerating(srvID string) bool {
	p, err := s.st.PregenOf(context.Background(), srvID)
	return err == nil && p.Enabled && p.Status != PgDone
}
