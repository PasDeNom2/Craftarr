package automation

import (
	"context"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/store"
)

// Une échéance ignorée (condition sur les joueurs) compte comme traitée : une seule ligne d'historique, et
// pas de redémarrage surprise quand la condition devient vraie des heures plus tard.
func TestSkippedDueOnce(t *testing.T) {
	s, f, st, id, _, _ := setup(t)
	ctx := context.Background()
	a := &store.Automation{ServerID: id, Name: "Nuit", Action: "restart", Trigger: "daily", At: "04:00", Days: 127, Players: "empty", Enabled: true}
	if err := st.CreateAutomation(ctx, a); err != nil {
		t.Fatal(err)
	}
	st.DB.Exec(`UPDATE automations SET updated_at = ?, created_at = ?`, s.boot.UnixMilli(), s.boot.UnixMilli())
	f.online = 3
	s.sleep(ctx, 11*time.Minute)
	for range 20 {
		s.Tick(ctx)
		wait(t, s)
		s.sleep(ctx, 15*time.Second)
	}
	var n int
	st.DB.QueryRow(`SELECT count(*) FROM automation_runs`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d lignes d'historique, attendu 1", n)
	}
	s.sleep(ctx, 3*time.Hour)
	f.mu.Lock()
	f.online = 0
	f.mu.Unlock()
	s.Tick(ctx)
	wait(t, s)
	if acts, _ := f.snapshot(); len(acts) != 0 {
		t.Fatalf("action tardive : %v", acts)
	}
}

// Les changements d'heure ne doivent ni bloquer Next ni sauter un jour.
func TestCronDST(t *testing.T) {
	for _, c := range []struct {
		zone, expr string
		ref        [3]int
		want       string
	}{
		{"America/New_York", "30 4 * * *", [3]int{2026, 3, 8}, "2026-03-08 04:30"},
		{"Europe/Paris", "30 4 * * *", [3]int{2026, 3, 29}, "2026-03-29 04:30"},
		{"America/Santiago", "0 5 * * 1", [3]int{2026, 9, 5}, "2026-09-07 05:00"},
		{"America/Havana", "0 5 * * 1", [3]int{2026, 3, 7}, "2026-03-09 05:00"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		ch := make(chan time.Time, 1)
		go func() { ch <- cr.Next(time.Date(c.ref[0], time.Month(c.ref[1]), c.ref[2], 0, 0, 0, 0, loc), loc) }()
		select {
		case n := <-ch:
			if got := n.In(loc).Format("2006-01-02 15:04"); got != c.want {
				t.Errorf("%s %q : %s, attendu %s", c.zone, c.expr, got, c.want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s %q : Next ne se termine pas", c.zone, c.expr)
		}
	}
}
