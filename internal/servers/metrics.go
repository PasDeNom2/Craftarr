package servers

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/craftarr/craftarr/v2/internal/docker"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// Relevé des mesures : une fois par minute et par serveur en marche. Le processeur est la moyenne de la
// minute écoulée ; le TPS vient du serveur lui-même, quand il sait le donner.

type meter struct {
	docker docker.Meter
	noTPS  bool // le serveur ne connaît aucune des commandes de mesure
}

// Disk : taille et place libre du disque des données (zéros si inconnues).
func (m *Manager) Disk() (total, free int64) { return DiskUsage(m.opt.DataDir) }

// RunMetrics relève les mesures à chaque minute, jusqu'à l'annulation.
func (m *Manager) RunMetrics(ctx context.Context) {
	for ctx.Err() == nil {
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		m.measure(ctx, next.Add(-time.Minute).UnixMilli())
		if next.Minute() == 0 {
			if err := m.st.RollMetrics(ctx, next.UnixMilli()); err != nil {
				m.log.Warn("mesures par heure", "err", err)
			}
		}
	}
}

func (m *Manager) measure(ctx context.Context, at int64) {
	players := false
	for _, r := range m.runtimes() {
		r.mu.Lock()
		cid, state, p := r.container, r.status.State, r.status.Players
		if state == Running {
			r.setAsleep(r.frozen()) // au cas où la ligne de console aurait été manquée
		}
		asleep := r.status.Asleep
		r.mu.Unlock()
		if cid == "" || (state != Running && state != Starting) {
			continue
		}
		if state == Running && !asleep {
			r.refreshPlayers(1)
			r.mu.Lock()
			p = r.status.Players
			r.mu.Unlock()
		}
		row := store.Metric{At: at}
		if s, ok, err := r.meter.docker.Read(ctx, m.dk, cid); err != nil {
			m.log.Debug("mesures", "serveur", r.srv.ID, "err", err)
		} else if ok {
			row.CPU, row.Mem = &s.CPU, &s.Mem
		}
		if p != nil {
			n := float64(p.Online)
			row.Players = &n
			players = players || p.Online > 0
		}
		if state == Running && !asleep {
			row.TPS, row.MSPT = r.tickRate()
		} else if state == Starting {
			r.meter.noTPS = false
		}
		if row.CPU == nil && row.Players == nil && row.TPS == nil {
			continue
		}
		if err := m.st.PutMetric(ctx, r.srv.ID, row); err != nil {
			m.log.Warn("enregistrement des mesures", "err", err)
		}
	}
	if players {
		m.st.TouchSessions(ctx, now())
	}
}

var (
	paperTPS  = regexp.MustCompile(`TPS from last[^:]*: \*?([\d.]+)`)
	forgeTPS  = regexp.MustCompile(`(?m)^Overall.*?Mean tick time: ([\d.]+) ?ms.*?Mean TPS: ([\d.]+)`)
	forgeTPS2 = regexp.MustCompile(`(?m)^Overall: ([\d.]+) TPS \(([\d.]+) ?ms/tick\)`)
	tickQuery = regexp.MustCompile(`Average time per tick: ([\d.]+) ?ms`)
	paperMSPT = regexp.MustCompile(`◴?\s*([\d.]+)/[\d.]+/[\d.]+`)
)

func (r *runtime) tickRate() (tps, mspt *float64) {
	if r.meter.noTPS {
		return nil, nil
	}
	r.mu.Lock()
	srv := r.srv
	r.mu.Unlock()
	cmds := tickCommands(&srv)
	answered := len(cmds) == 0
	for _, c := range cmds {
		out, err := r.rcon().Command(c)
		if err != nil {
			return nil, nil
		}
		answered = true
		t, ms := parseTick(out)
		if tps == nil {
			tps = t
		}
		if mspt == nil {
			mspt = ms
		}
		if tps != nil && mspt != nil {
			break
		}
	}
	r.meter.noTPS = answered && tps == nil && mspt == nil
	return tps, mspt
}

// tickCommands : commandes de mesure du type de serveur, de la plus complète à la plus simple.
func tickCommands(s *store.Server) []string {
	switch {
	case s.Kind == "paper" || s.Kind == "purpur":
		return []string{"tps", "mspt"}
	case serverType(s) == "NEOFORGE":
		return []string{"neoforge tps", "forge tps"}
	case serverType(s) == "FORGE":
		return []string{"forge tps"}
	}
	return []string{"tick query"} // Minecraft 1.20.3 et suivants
}

func parseTick(out string) (tps, mspt *float64) {
	out = mcFormat.ReplaceAllString(out, "")
	num := func(s string) *float64 {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil
		}
		return &f
	}
	if m := forgeTPS.FindStringSubmatch(out); m != nil {
		return num(m[2]), num(m[1])
	}
	if m := forgeTPS2.FindStringSubmatch(out); m != nil {
		return num(m[1]), num(m[2])
	}
	if m := tickQuery.FindStringSubmatch(out); m != nil {
		if mspt = num(m[1]); mspt != nil {
			t := 20.0
			if *mspt > 50 {
				t = 1000 / *mspt
			}
			tps = &t
		}
		return tps, mspt
	}
	if m := paperTPS.FindStringSubmatch(out); m != nil {
		if tps = num(m[1]); tps != nil && *tps > 20 {
			*tps = 20
		}
		return tps, nil
	}
	if strings.Contains(out, "tick times") {
		if m := paperMSPT.FindStringSubmatch(out); m != nil {
			return nil, num(m[1])
		}
	}
	return nil, nil
}
