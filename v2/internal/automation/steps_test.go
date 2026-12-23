package automation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

func TestCronParse(t *testing.T) {
	paris, _ := time.LoadLocation("Europe/Paris")
	ref := time.Date(2026, 12, 15, 10, 7, 0, 0, paris) // mardi
	cases := []struct{ expr, want string }{
		{"30 4 * * *", "2026-12-16 04:30"},
		{"*/20 * * * *", "2026-12-15 10:20"},
		{"0 9-17/4 * * 1-5", "2026-12-15 13:00"},
		{"0 0 1 * *", "2027-01-01 00:00"},
		{"0 12 * * 0", "2026-12-20 12:00"},  // dimanche
		{"0 12 * * 7", "2026-12-20 12:00"},  // 7 = dimanche aussi
		{"0 8 25 12 *", "2026-12-25 08:00"}, // Noël
		{"0 8 13 * 5", "2026-12-18 08:00"},  // le 13 OU un vendredi
		{"0 0 29 2 *", "2028-02-29 00:00"},
	}
	for _, c := range cases {
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Fatalf("%s : %v", c.expr, err)
		}
		if got := cr.Next(ref, paris).Format("2006-01-02 15:04"); got != c.want {
			t.Errorf("%s → %s, attendu %s", c.expr, got, c.want)
		}
	}
	for _, bad := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "a * * * *", "*/0 * * * *", "5-1 * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("%q accepté", bad)
		}
	}
	// heure d'été : 02:30 n'existe pas le 29 mars 2026 à Paris ; l'échéance suivante est le lendemain
	cr, _ := ParseCron("30 2 * * *")
	if got := cr.Next(time.Date(2026, 3, 28, 12, 0, 0, 0, paris), paris); got.Day() == 29 && got.Hour() == 2 {
		t.Fatalf("heure inexistante : %v", got)
	}
}

func TestValidateAdvanced(t *testing.T) {
	ok := []store.Automation{
		{Name: "Cron", Action: "backup", Trigger: "cron", Cron: " 0  */6 * * * "},
		{Name: "Plantage", Action: "restart", Trigger: "event", Event: "server.crashed"},
		{Name: "Bienvenue", Action: "command", Command: "say Bienvenue", Trigger: "event", Event: "player.join", Players: "online"},
		{Name: "Suite", Action: "steps", Trigger: "daily", At: "04:00", Days: 127, Steps: []store.Step{
			{Type: "say", Message: "  Redémarrage   bientôt "}, {Type: "wait", Seconds: 60}, {Type: "backup"},
			{Type: "power", Action: "restart"}, {Type: "command", Command: "/time set day", Message: "ignoré"}}},
	}
	for _, a := range ok {
		if err := Validate(&a); err != nil {
			t.Fatalf("%s : %v", a.Name, err)
		}
		if a.Name == "Cron" && a.Cron != "0 */6 * * *" {
			t.Fatalf("cron non normalisé : %q", a.Cron)
		}
		if a.Name == "Suite" && (a.Steps[0].Message != "Redémarrage bientôt" || a.Steps[4].Command != "time set day" || a.Steps[4].Message != "") {
			t.Fatalf("étapes non normalisées : %+v", a.Steps)
		}
	}
	long := make([]store.Step, 21)
	for i := range long {
		long[i] = store.Step{Type: "backup"}
	}
	bad := []store.Automation{
		{Name: "x", Action: "backup", Trigger: "cron", Cron: "* * * * *"},  // trop fréquent
		{Name: "x", Action: "backup", Trigger: "cron", Cron: "0 4 31 2 *"}, // jamais
		{Name: "x", Action: "backup", Trigger: "event", Event: "backup.done"},
		{Name: "x", Action: "restart", Trigger: "event", Event: "server.started"}, // boucle
		{Name: "x", Action: "steps", Trigger: "event", Event: "server.stopped", Steps: []store.Step{{Type: "power", Action: "start"}, {Type: "power", Action: "stop"}}},
		{Name: "x", Action: "steps", Trigger: "interval", EveryMinutes: 60},
		{Name: "x", Action: "steps", Trigger: "interval", EveryMinutes: 60, Steps: long},
		{Name: "x", Action: "steps", Trigger: "interval", EveryMinutes: 60, Steps: []store.Step{{Type: "wait", Seconds: 3600}, {Type: "wait", Seconds: 3600}, {Type: "wait", Seconds: 60}}},
		{Name: "x", Action: "steps", Trigger: "interval", EveryMinutes: 60, Steps: []store.Step{{Type: "power", Action: "kill"}}},
		{Name: "x", Action: "steps", Trigger: "interval", EveryMinutes: 60, Steps: []store.Step{{Type: "rm"}}},
		{Name: "x", Action: "backup", Trigger: "interval", EveryMinutes: 60, Players: "parfois"},
	}
	for i, a := range bad {
		if Validate(&a) == nil {
			t.Errorf("cas %d accepté : %+v", i, a)
		}
	}
}

type fakeTasks struct{ state string }

func (f *fakeTasks) Get(context.Context, string) (tasks.Info, error) {
	return tasks.Info{State: f.state, Error: "disque plein"}, nil
}

type taskBackups struct{ n int }

func (b *taskBackups) Submit(string, string, string, string) (tasks.Info, error) {
	b.n++
	return tasks.Info{ID: "t1", State: "queued"}, nil
}

func TestStepsRun(t *testing.T) {
	s, f, st, id, _, evs := setup(t)
	ctx := context.Background()
	bk := &taskBackups{}
	s.bk, s.Tasks = bk, &fakeTasks{state: "succeeded"}
	f.online = 2
	a := &store.Automation{ServerID: id, Name: "Maintenance", Action: "steps", Trigger: "daily", At: "05:00", Days: 127, Enabled: true,
		Steps: []store.Step{{Type: "say", Message: "Maintenance dans 1 minute"}, {Type: "wait", Seconds: 60}, {Type: "backup"},
			{Type: "power", Action: "restart"}, {Type: "command", Command: "time set day"}}}
	if err := Validate(a); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAutomation(ctx, a); err != nil {
		t.Fatal(err)
	}
	t0 := s.now()
	s.RunNow(ctx, *a)
	wait(t, s)
	acts, cmds := f.snapshot()
	if bk.n != 1 || len(acts) != 1 || acts[0] != "restart" || len(cmds) != 2 || cmds[0] != "say Maintenance dans 1 minute" || cmds[1] != "time set day" {
		t.Fatalf("sauvegardes %d, actions %v, commandes %v", bk.n, acts, cmds)
	}
	if s.now().Sub(t0) < time.Minute {
		t.Fatal("l'attente n'a pas eu lieu")
	}
	got, _ := st.Automation(ctx, id, a.ID)
	if !got.LastOK || !strings.HasPrefix(got.LastDetail, "5 étape(s)") || !strings.Contains(got.LastDetail, "3. sauvegarde terminée") {
		t.Fatalf("détail = %q", got.LastDetail)
	}
	runs, _ := st.AutomationRuns(ctx, a.ID)
	if len(runs) != 1 || runs[0].Status != "ok" || runs[0].Reason != "manuelle" || runs[0].DurationMS < 60_000 {
		t.Fatalf("historique = %+v", runs)
	}
	if len(*evs) != 1 || strings.Contains((*evs)[0].Text, "\n") {
		t.Fatalf("événement = %+v", *evs)
	}

	// sauvegarde en échec : la suite s'arrête avant le redémarrage
	s.Tasks = &fakeTasks{state: "failed"}
	s.RunNow(ctx, *a)
	wait(t, s)
	acts, _ = f.snapshot()
	got, _ = st.Automation(ctx, id, a.ID)
	if len(acts) != 1 || got.LastOK || !strings.Contains(got.LastDetail, "arrêtée à l'étape 3") || !strings.Contains(got.LastDetail, "disque plein") {
		t.Fatalf("échec : actions %v, détail %q", acts, got.LastDetail)
	}
}

func TestStepsWaitForState(t *testing.T) {
	s, f, st, id, _, _ := setup(t)
	ctx := context.Background()
	f.state = servers.Stopped
	a := &store.Automation{ServerID: id, Name: "Réveil", Action: "steps", Trigger: "interval", EveryMinutes: 60, Enabled: true,
		Steps: []store.Step{{Type: "say", Message: "personne"}, {Type: "power", Action: "start"}, {Type: "command", Command: "say Bonjour"}}}
	Validate(a)
	st.CreateAutomation(ctx, a)
	s.RunNow(ctx, *a)
	wait(t, s)
	acts, cmds := f.snapshot()
	got, _ := st.Automation(ctx, id, a.ID)
	// l'annonce est sautée (serveur arrêté), le démarrage attend l'état « en marche », la commande part
	if len(acts) != 1 || acts[0] != "start" || len(cmds) != 1 || cmds[0] != "say Bonjour" || !got.LastOK ||
		!strings.Contains(got.LastDetail, "1. annonce non envoyée") {
		t.Fatalf("actions %v, commandes %v, détail %q", acts, cmds, got.LastDetail)
	}
}

func TestPlayersCondition(t *testing.T) {
	s, f, st, id, _, evs := setup(t)
	ctx := context.Background()
	a := &store.Automation{ServerID: id, Name: "Si vide", Action: "restart", Trigger: "interval", EveryMinutes: 60, Players: "empty", Enabled: true}
	Validate(a)
	st.CreateAutomation(ctx, a)
	st.DB.Exec(`UPDATE automations SET updated_at = ?`, s.boot.Add(-2*time.Hour).UnixMilli())
	f.online = 3
	s.Tick(ctx)
	wait(t, s)
	if acts, _ := f.snapshot(); len(acts) != 0 {
		t.Fatal("exécutée malgré les joueurs")
	}
	runs, _ := st.AutomationRuns(ctx, a.ID)
	if len(runs) != 1 || runs[0].Status != "skipped" || !strings.Contains(runs[0].Detail, "3 joueur(s)") || len(*evs) != 0 {
		t.Fatalf("passage ignoré mal noté : %+v", runs)
	}
	// « Exécuter maintenant » ignore la condition
	s.RunNow(ctx, *a)
	wait(t, s)
	if acts, _ := f.snapshot(); len(acts) != 1 {
		t.Fatal("exécution manuelle bloquée par la condition")
	}
}

func TestEventTrigger(t *testing.T) {
	s, f, st, id, _, _ := setup(t)
	ctx := context.Background()
	a := &store.Automation{ServerID: id, Name: "Bienvenue", Action: "command", Command: "say Salut", Trigger: "event", Event: "player.join", Enabled: true}
	if err := Validate(a); err != nil {
		t.Fatal(err)
	}
	st.CreateAutomation(ctx, a)
	other := &store.Automation{ServerID: id, Name: "Plantage", Action: "restart", Trigger: "event", Event: "server.crashed", Enabled: true}
	Validate(other)
	st.CreateAutomation(ctx, other)

	s.OnEvent(ctx, events.Event{Kind: events.PlayerJoin, Server: id})
	wait(t, s)
	s.OnEvent(ctx, events.Event{Kind: events.PlayerJoin, Server: id}) // dans la minute : ignoré
	wait(t, s)
	s.OnEvent(ctx, events.Event{Kind: events.PlayerJoin, Server: "autre"})
	wait(t, s)
	if _, cmds := f.snapshot(); len(cmds) != 1 || cmds[0] != "say Salut" {
		t.Fatalf("commandes = %v", cmds)
	}
	s.sleep(ctx, 2*time.Minute)
	s.OnEvent(ctx, events.Event{Kind: events.PlayerJoin, Server: id})
	wait(t, s)
	if _, cmds := f.snapshot(); len(cmds) != 2 {
		t.Fatalf("pas redéclenchée après le délai : %v", cmds)
	}
	if acts, _ := f.snapshot(); len(acts) != 0 {
		t.Fatal("la mauvaise automatisation a été déclenchée")
	}
	runs, _ := st.AutomationRuns(ctx, a.ID)
	if len(runs) != 2 || runs[0].Reason != "événement : arrivée d'un joueur" {
		t.Fatalf("historique = %+v", runs)
	}
	// le Sink ne bloque jamais, même file pleine
	for i := 0; i < 500; i++ {
		s.Sink(events.Event{Kind: events.PlayerLeave, Server: id})
	}
}

func TestCronTick(t *testing.T) {
	s, f, st, id, _, _ := setup(t) // horloge : 15/12/2026 03:50 UTC
	ctx := context.Background()
	a := &store.Automation{ServerID: id, Name: "Toutes les 10", Action: "backup", Trigger: "cron", Cron: "*/10 * * * *", Enabled: true}
	if err := Validate(a); err != nil {
		t.Fatal(err)
	}
	st.CreateAutomation(ctx, a)
	st.DB.Exec(`UPDATE automations SET updated_at = ?`, s.boot.UnixMilli())
	bk := &fakeBackups{}
	s.bk = bk
	if n := s.NextRun(*mustGet(t, st, id, a.ID)); n.Minute() != 0 || n.Hour() != 3 {
		// boot = 02:50 → première échéance 03:00, déjà passée : exécutée au premier passage
		t.Fatalf("prochaine = %v", n)
	}
	s.Tick(ctx)
	wait(t, s)
	s.Tick(ctx)
	wait(t, s)
	if bk.n != 1 {
		t.Fatalf("sauvegardes = %d", bk.n)
	}
	if n := s.NextRun(*mustGet(t, st, id, a.ID)); n.Format("15:04") != "04:00" {
		t.Fatalf("suivante = %v", n)
	}
	_ = f
}

func mustGet(t *testing.T, st *store.Store, srv, id string) *store.Automation {
	t.Helper()
	a, err := st.Automation(context.Background(), srv, id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
