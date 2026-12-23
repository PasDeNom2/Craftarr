package automation

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

var paris, _ = time.LoadLocation("Europe/Paris")

func TestNextDaily(t *testing.T) {
	a := store.Automation{Trigger: "daily", At: "04:00", Days: 1 | 1<<2} // lundi et mercredi
	// mardi 15 décembre 2026, 10:00 → mercredi 16, 04:00
	ref := time.Date(2026, 12, 15, 10, 0, 0, 0, paris)
	if got := Next(a, ref, paris); !got.Equal(time.Date(2026, 12, 16, 4, 0, 0, 0, paris)) {
		t.Fatalf("next = %v", got)
	}
	// pile à l'échéance : strictement après → lundi suivant
	if got := Next(a, time.Date(2026, 12, 16, 4, 0, 0, 0, paris), paris); !got.Equal(time.Date(2026, 12, 21, 4, 0, 0, 0, paris)) {
		t.Fatalf("next = %v", got)
	}
	// passage à l'heure d'été (29 mars 2026) : 04:00 heure locale reste 04:00
	a.Days = 127
	if got := Next(a, time.Date(2026, 3, 28, 12, 0, 0, 0, paris), paris); got.Hour() != 4 || got.Day() != 29 {
		t.Fatalf("heure d'été : %v", got)
	}
}

func TestNextInterval(t *testing.T) {
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	a := store.Automation{Trigger: "interval", EveryMinutes: 60, UpdatedAt: base.UnixMilli()}
	if got := Next(a, base.Add(10*time.Minute), time.UTC); !got.Equal(base.Add(time.Hour)) {
		t.Fatalf("next = %v", got)
	}
	// Craftarr arrêté 3 h 20 : pas de rattrapage, prochaine case de la grille
	if got := Next(a, base.Add(3*time.Hour+20*time.Minute), time.UTC); !got.Equal(base.Add(4 * time.Hour)) {
		t.Fatalf("sans rattrapage : %v", got)
	}
}

func TestValidate(t *testing.T) {
	ok := []store.Automation{
		{Name: "Nuit", Action: "restart", Trigger: "daily", At: "04:30", Days: 127, WarnMinutes: 5},
		{Name: "Annonce", Action: "command", Command: "/say  bonjour   à tous", Trigger: "interval", EveryMinutes: 30},
		{Name: "Économie", Action: "stop", Trigger: "empty", EveryMinutes: 15, WarnMinutes: 5},
	}
	for _, a := range ok {
		if err := Validate(&a); err != nil {
			t.Fatalf("%s : %v", a.Name, err)
		}
		if a.Action == "command" && a.Command != "say bonjour à tous" {
			t.Fatalf("commande non normalisée : %q", a.Command)
		}
		if a.Trigger == "empty" && a.WarnMinutes != 0 {
			t.Fatal("pas de préavis sur un serveur vide")
		}
	}
	bad := []store.Automation{
		{Name: "", Action: "stop", Trigger: "daily", At: "04:00", Days: 1},
		{Name: "x", Action: "rm", Trigger: "daily", At: "04:00", Days: 1},
		{Name: "x", Action: "stop", Trigger: "daily", At: "25:00", Days: 1},
		{Name: "x", Action: "stop", Trigger: "daily", At: "04:00", Days: 0},
		{Name: "x", Action: "stop", Trigger: "interval", EveryMinutes: 5},
		{Name: "x", Action: "start", Trigger: "empty", EveryMinutes: 10},
		{Name: "x", Action: "command", Command: " ", Trigger: "interval", EveryMinutes: 60},
		{Name: "x", Action: "restart", Trigger: "daily", At: "04:00", Days: 1, WarnMinutes: 60},
	}
	for i, a := range bad {
		if Validate(&a) == nil {
			t.Fatalf("cas %d accepté : %+v", i, a)
		}
	}
}

// ---- planificateur ----

type fakeServers struct {
	mu      sync.Mutex
	state   servers.State
	online  int
	cmds    []string
	actions []string
}

func (f *fakeServers) Status(string) (servers.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return servers.Status{State: f.state, Players: &servers.Players{Online: f.online}}, nil
}
func (f *fakeServers) do(a string, st servers.State) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, a)
	f.state = st
	return nil
}
func (f *fakeServers) Start(context.Context, string) error   { return f.do("start", servers.Running) }
func (f *fakeServers) Stop(context.Context, string) error    { return f.do("stop", servers.Stopped) }
func (f *fakeServers) Restart(context.Context, string) error { return f.do("restart", servers.Running) }
func (f *fakeServers) Command(_, _, cmd string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	return "", nil
}
func (f *fakeServers) snapshot() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.actions...), append([]string{}, f.cmds...)
}

type fakeBackups struct {
	n  int
	by string
}

func (b *fakeBackups) Submit(_, _, _, by string) (tasks.Info, error) {
	b.n++
	b.by = by
	return tasks.Info{}, nil
}

func setup(t *testing.T) (*Service, *fakeServers, *store.Store, string, *time.Time, *[]events.Event) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sv := &store.Server{Name: "Survie", Kind: "paper", RAMMB: 1024}
	if err := st.CreateServer(ctx, sv); err != nil {
		t.Fatal(err)
	}
	f := &fakeServers{state: servers.Running}
	s := New(st, f, &fakeBackups{}, time.UTC, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 12, 15, 3, 50, 0, 0, time.UTC)
	var mu sync.Mutex
	s.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	s.boot = now.Add(-time.Hour)
	// le temps avance d'un coup jusqu'à la fin de chaque attente
	s.sleep = func(_ context.Context, d time.Duration) bool {
		if d > 0 {
			mu.Lock()
			now = now.Add(d)
			mu.Unlock()
		}
		return true
	}
	var evs []events.Event
	var emu sync.Mutex
	s.Events = func(e events.Event) { emu.Lock(); evs = append(evs, e); emu.Unlock() }
	return s, f, st, sv.ID, &now, &evs
}

// wait attend la fin des exécutions lancées en arrière-plan.
func wait(t *testing.T, s *Service) {
	t.Helper()
	for i := 0; i < 200; i++ {
		s.mu.Lock()
		n := len(s.running)
		s.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("exécution bloquée")
}

func TestDailyRestartWithWarning(t *testing.T) {
	s, f, st, id, _, evs := setup(t)
	ctx := context.Background()
	a := &store.Automation{ServerID: id, Name: "Nuit", Action: "restart", Trigger: "daily", At: "04:00", Days: 127, WarnMinutes: 5, Enabled: true}
	if err := st.CreateAutomation(ctx, a); err != nil {
		t.Fatal(err)
	}
	// créée « maintenant » (03:50 en temps réel du test : updated_at = horloge réelle) : on la recale
	st.DB.Exec(`UPDATE automations SET updated_at = ?, created_at = ?`, s.boot.UnixMilli(), s.boot.UnixMilli())

	f.online = 3
	s.Tick(ctx) // 03:50 : trop tôt (préavis à 03:55)
	wait(t, s)
	if acts, _ := f.snapshot(); len(acts) != 0 {
		t.Fatal("exécutée trop tôt")
	}
	s.sleep(ctx, 6*time.Minute) // 03:56
	s.Tick(ctx)
	s.Tick(ctx) // une seule exécution même si le planificateur repasse
	wait(t, s)
	acts, cmds := f.snapshot()
	if len(acts) != 1 || acts[0] != "restart" {
		t.Fatalf("actions = %v", acts)
	}
	if len(cmds) != 2 || !strings.Contains(cmds[0], "1 minute") || !strings.Contains(cmds[1], "10 secondes") {
		t.Fatalf("préavis = %v", cmds) // à 03:56 le préavis de 5 min est déjà passé : 1 min et 10 s restent
	}
	got, _ := st.Automation(ctx, id, a.ID)
	if got.LastRunAt == 0 || !got.LastOK || got.LastDetail != "redémarrage lancé" {
		t.Fatalf("résultat = %+v", got)
	}
	if n := s.NextRun(*got); n.Day() != 16 || n.Hour() != 4 {
		t.Fatalf("prochaine = %v", n)
	}
	if len(*evs) != 1 || (*evs)[0].Kind != events.AutomationDone || !strings.Contains((*evs)[0].Text, "Survie") {
		t.Fatalf("événements = %+v", *evs)
	}
	// tourne à nouveau : rien d'autre
	s.Tick(ctx)
	wait(t, s)
	if acts, _ := f.snapshot(); len(acts) != 1 {
		t.Fatal("double exécution")
	}
}

func TestEmptyStop(t *testing.T) {
	s, f, st, id, _, _ := setup(t)
	ctx := context.Background()
	a := &store.Automation{ServerID: id, Name: "Économie", Action: "stop", Trigger: "empty", EveryMinutes: 15, Enabled: true}
	st.CreateAutomation(ctx, a)

	f.online = 2
	s.Tick(ctx)
	f.online = 0
	s.Tick(ctx) // vide depuis maintenant
	s.sleep(ctx, 10*time.Minute)
	s.Tick(ctx)
	if acts, _ := f.snapshot(); len(acts) != 0 {
		t.Fatal("arrêté avant 15 min")
	}
	f.online = 1 // quelqu'un revient : le compteur repart
	s.Tick(ctx)
	f.online = 0
	s.Tick(ctx)
	s.sleep(ctx, 14*time.Minute)
	s.Tick(ctx)
	if acts, _ := f.snapshot(); len(acts) != 0 {
		t.Fatal("compteur non remis à zéro")
	}
	s.sleep(ctx, 2*time.Minute)
	s.Tick(ctx)
	wait(t, s)
	s.Tick(ctx)
	wait(t, s)
	if acts, _ := f.snapshot(); len(acts) != 1 || acts[0] != "stop" {
		t.Fatalf("actions = %v", acts)
	}
}

func TestRunNowSkipsWhenStopped(t *testing.T) {
	s, f, st, id, _, evs := setup(t)
	ctx := context.Background()
	a := &store.Automation{ServerID: id, Name: "Annonce", Action: "command", Command: "say hop", Trigger: "interval", EveryMinutes: 60, Enabled: true}
	st.CreateAutomation(ctx, a)
	f.state = servers.Stopped
	if err := s.RunNow(ctx, *a); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	if _, cmds := f.snapshot(); len(cmds) != 0 {
		t.Fatal("commande envoyée à un serveur arrêté")
	}
	got, _ := st.Automation(ctx, id, a.ID)
	if !got.LastOK || !strings.Contains(got.LastDetail, "non envoyée") || len(*evs) != 1 {
		t.Fatalf("résultat = %+v", got)
	}
}

func TestBackupAction(t *testing.T) {
	s, _, st, id, _, _ := setup(t)
	bk := &fakeBackups{}
	s.bk = bk
	ctx := context.Background()
	a := &store.Automation{ServerID: id, Name: "Soir", Action: "backup", Trigger: "daily", At: "22:00", Days: 127, Enabled: true}
	st.CreateAutomation(ctx, a)
	if err := s.RunNow(ctx, *a); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	// « by » référence la table users : un libellé ferait échouer la clé étrangère
	if bk.n != 1 || bk.by != "" {
		t.Fatalf("sauvegardes = %d, by = %q", bk.n, bk.by)
	}
}

// Une exécution qui finit entre la lecture de la base et le lancement ne doit pas être refaite.
func TestNoDoubleRunOnStaleRead(t *testing.T) {
	s, f, st, id, _, _ := setup(t)
	ctx := context.Background()
	a := &store.Automation{ServerID: id, Name: "Nuit", Action: "restart", Trigger: "daily", At: "04:00", Days: 127, WarnMinutes: 5, Enabled: true}
	if err := st.CreateAutomation(ctx, a); err != nil {
		t.Fatal(err)
	}
	st.DB.Exec(`UPDATE automations SET updated_at = ?, created_at = ?`, s.boot.UnixMilli(), s.boot.UnixMilli())
	s.sleep(ctx, 6*time.Minute)
	stale, err := st.AllAutomations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s.tick(ctx, stale)
		wait(t, s)
	}
	if acts, _ := f.snapshot(); len(acts) != 1 {
		t.Fatalf("actions = %v", acts)
	}
}
