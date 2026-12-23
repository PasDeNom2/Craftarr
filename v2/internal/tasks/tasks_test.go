package tasks

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/hub"
	"github.com/craftarr/craftarr/v2/internal/store"
)

func wait(t *testing.T, r *Runner, id, state string) Info {
	t.Helper()
	for i := 0; i < 200; i++ {
		inf, err := r.Get(context.Background(), id)
		if err == nil && inf.State == state {
			return inf
		}
		time.Sleep(10 * time.Millisecond)
	}
	inf, _ := r.Get(context.Background(), id)
	t.Fatalf("%s : attendu %s, état %s", id, state, inf.State)
	return inf
}

func TestQueueAndCancel(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// les tâches font référence à un serveur
	srv := &store.Server{Name: "x", Kind: "vanilla", RAMMB: 1024}
	if err := st.CreateServer(ctx, srv); err != nil {
		t.Fatal(err)
	}
	r := New(ctx, st, hub.New(), slog.Default())

	block := make(chan struct{})
	first, _ := r.Submit(srv.ID, "a", "A", "", func(ctx context.Context, tk *T) error {
		tk.Phase("travail")
		select {
		case <-block:
			tk.SetResult(map[string]int{"n": 1})
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	ran := make(chan struct{}, 1)
	second, _ := r.Submit(srv.ID, "b", "B", "", func(ctx context.Context, tk *T) error { ran <- struct{}{}; return errors.New("raté") })
	third, _ := r.Submit(srv.ID, "c", "C", "", func(ctx context.Context, tk *T) error { t.Error("tâche annulée exécutée"); return nil })

	wait(t, r, first.ID, Running)
	if inf, _ := r.Get(ctx, second.ID); inf.State != Queued {
		t.Fatalf("la deuxième aurait dû attendre : %s", inf.State)
	}
	r.Cancel(third.ID)
	close(block)
	inf := wait(t, r, first.ID, Succeeded)
	if string(inf.Result) != `{"n":1}` {
		t.Fatalf("résultat : %s", inf.Result)
	}
	<-ran
	if inf := wait(t, r, second.ID, Failed); inf.Error != "raté" {
		t.Fatal(inf.Error)
	}
	wait(t, r, third.ID, Cancelled)

	// annulation d'une tâche en cours
	long, _ := r.Submit(srv.ID, "d", "D", "", func(ctx context.Context, tk *T) error { <-ctx.Done(); return ctx.Err() })
	wait(t, r, long.ID, Running)
	r.Cancel(long.ID)
	wait(t, r, long.ID, Cancelled)

	// redémarrage : rien ne reste « en cours »
	stuck, _ := r.Submit(srv.ID, "e", "E", "", func(ctx context.Context, tk *T) error { <-ctx.Done(); return ctx.Err() })
	wait(t, r, stuck.ID, Running)
	New(ctx, st, hub.New(), slog.Default())
	rec, _ := st.TaskByID(ctx, stuck.ID)
	if rec.State != Failed {
		t.Fatalf("après redémarrage : %s", rec.State)
	}
	r.Cancel(stuck.ID)
}
