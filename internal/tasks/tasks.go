// Package tasks exécute les opérations longues (installation, mise à jour, ajout de mods) : une tâche à la
// fois par serveur, les suivantes en file ; progression publiée en direct, état enregistré en base.
package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/hub"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const (
	Queued    = "queued"
	Running   = "running"
	Succeeded = "succeeded"
	Failed    = "failed"
	Cancelled = "cancelled"
)

var ErrNotFound = errors.New("tâche introuvable")

// Func : le travail d'une tâche. ctx est annulé par Cancel.
type Func func(ctx context.Context, t *T) error

// Info : état publié d'une tâche (API et WebSocket).
type Info struct {
	ID         string          `json:"id"`
	ServerID   string          `json:"serverId"`
	Kind       string          `json:"kind"`
	Title      string          `json:"title"`
	State      string          `json:"state"`
	Phase      string          `json:"phase"`
	Done       int64           `json:"done"`
	Total      int64           `json:"total"`
	Rate       float64         `json:"rate"` // octets/s (moyenne glissante)
	Error      string          `json:"error,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	CreatedAt  int64           `json:"createdAt"`
	StartedAt  int64           `json:"startedAt,omitempty"`
	FinishedAt int64           `json:"finishedAt,omitempty"`
}

// T : une tâche en cours, vue par son travail.
type T struct {
	r      *Runner
	mu     sync.Mutex
	rec    store.Task
	fn     Func
	cancel context.CancelFunc
	rate   float64
	lastAt time.Time
	lastN  int64
	pubAt  time.Time
}

func (t *T) info() Info {
	i := Info{ID: t.rec.ID, ServerID: t.rec.ServerID, Kind: t.rec.Kind, Title: t.rec.Title, State: t.rec.State, Phase: t.rec.Phase,
		Done: t.rec.Done, Total: t.rec.Total, Rate: t.rate, Error: t.rec.Error, CreatedAt: t.rec.CreatedAt, StartedAt: t.rec.StartedAt, FinishedAt: t.rec.FinishedAt}
	if t.rec.Result != "" {
		i.Result = json.RawMessage(t.rec.Result)
	}
	return i
}

// Phase change l'étape affichée (et remet la progression à zéro).
func (t *T) Phase(name string) {
	t.mu.Lock()
	t.rec.Phase, t.rec.Done, t.rec.Total, t.rate, t.lastN = name, 0, 0, 0, 0
	t.lastAt = time.Now()
	rec := t.rec
	t.mu.Unlock()
	t.r.st.SaveTask(context.Background(), &rec)
	t.publish(true)
}

// Progress : octets (ou éléments) faits sur total ; publié au plus 4 fois par seconde.
func (t *T) Progress(done, total int64) {
	t.mu.Lock()
	now := time.Now()
	if dt := now.Sub(t.lastAt).Seconds(); dt >= 0.25 {
		inst := float64(done-t.lastN) / dt
		if t.rate == 0 {
			t.rate = inst
		} else {
			t.rate = t.rate*0.7 + inst*0.3
		}
		t.lastAt, t.lastN = now, done
	}
	t.rec.Done, t.rec.Total = done, total
	t.mu.Unlock()
	t.publish(false)
}

// SetResult : résultat consultable une fois la tâche finie (plan de mise à jour…).
func (t *T) SetResult(v any) {
	b, _ := json.Marshal(v)
	t.mu.Lock()
	t.rec.Result = string(b)
	t.mu.Unlock()
}

func (t *T) ID() string { return t.rec.ID }

func (t *T) publish(force bool) {
	t.mu.Lock()
	if !force && time.Since(t.pubAt) < 250*time.Millisecond {
		t.mu.Unlock()
		return
	}
	t.pubAt = time.Now()
	i := t.info()
	t.mu.Unlock()
	t.r.hub.Publish("fleet", i.ServerID, hub.Encode(map[string]any{"t": "task", "d": i}))
}

// Runner : file d'attente par serveur.
type Runner struct {
	st  *store.Store
	hub *hub.Hub
	log *slog.Logger
	ctx context.Context

	mu    sync.Mutex
	all   map[string]*T   // tâches en cours ou en file
	queue map[string][]*T // par serveur ; la première est celle qui tourne
}

func New(ctx context.Context, st *store.Store, h *hub.Hub, log *slog.Logger) *Runner {
	if n, err := st.AbortUnfinishedTasks(ctx, "interrompue par le redémarrage de Craftarr"); err == nil && n > 0 {
		log.Warn("tâches interrompues par le redémarrage", "nombre", n)
	}
	return &Runner{st: st, hub: h, log: log, ctx: ctx, all: map[string]*T{}, queue: map[string][]*T{}}
}

// Submit met la tâche en file pour le serveur ; elle démarre dès que la précédente est finie.
func (r *Runner) Submit(serverID, kind, title, by string, fn Func) (Info, error) {
	t := &T{r: r, fn: fn, rec: store.Task{ID: store.NewID(), ServerID: serverID, Kind: kind, Title: title, State: Queued,
		Phase: "En attente", CreatedBy: by, CreatedAt: store.Now()}}
	if err := r.st.InsertTask(r.ctx, &t.rec); err != nil {
		return Info{}, err
	}
	r.mu.Lock()
	r.all[t.rec.ID] = t
	r.queue[serverID] = append(r.queue[serverID], t)
	first := len(r.queue[serverID]) == 1
	r.mu.Unlock()
	t.publish(true)
	if first {
		go r.run(t)
	}
	t.mu.Lock() // elle a pu démarrer entre-temps
	defer t.mu.Unlock()
	return t.info(), nil
}

func (r *Runner) run(t *T) {
	ctx, cancel := context.WithCancel(r.ctx)
	t.mu.Lock()
	if t.rec.State == Cancelled { // annulée pendant qu'elle attendait
		t.mu.Unlock()
		cancel()
		r.next(t)
		return
	}
	t.cancel = cancel
	t.rec.State, t.rec.Phase, t.rec.StartedAt = Running, "Démarrage", store.Now()
	t.lastAt = time.Now()
	rec := t.rec
	t.mu.Unlock()
	r.st.SaveTask(r.ctx, &rec)
	t.publish(true)

	err := func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				r.log.Error("tâche : panique", "tâche", rec.ID, "panic", p)
				err = errors.New("erreur interne")
			}
		}()
		return t.fn(ctx, t)
	}()
	cancel()
	t.mu.Lock()
	switch {
	case err == nil:
		t.rec.State, t.rec.Phase = Succeeded, "Terminé"
	case ctx.Err() != nil && errors.Is(err, context.Canceled):
		t.rec.State, t.rec.Phase = Cancelled, "Annulée"
	default:
		t.rec.State, t.rec.Error = Failed, err.Error()
		r.log.Warn("tâche en échec", "tâche", rec.ID, "type", rec.Kind, "serveur", rec.ServerID, "err", err)
	}
	t.rec.FinishedAt = store.Now()
	t.rate = 0
	rec = t.rec
	t.mu.Unlock()
	r.st.SaveTask(context.Background(), &rec)
	t.publish(true)
	r.next(t)
}

func (r *Runner) next(t *T) {
	r.mu.Lock()
	delete(r.all, t.rec.ID)
	q := r.queue[t.rec.ServerID]
	for i, x := range q {
		if x == t {
			q = append(q[:i], q[i+1:]...)
			break
		}
	}
	var n *T
	if len(q) == 0 {
		delete(r.queue, t.rec.ServerID)
	} else {
		r.queue[t.rec.ServerID] = q
		n = q[0]
	}
	r.mu.Unlock()
	if n != nil {
		go r.run(n)
	}
}

// Cancel annule une tâche en cours (son contexte) ou la retire de la file.
func (r *Runner) Cancel(id string) error {
	r.mu.Lock()
	t := r.all[id]
	r.mu.Unlock()
	if t == nil {
		return ErrNotFound
	}
	t.mu.Lock()
	if t.cancel != nil {
		t.cancel()
		t.mu.Unlock()
		return nil
	}
	if t.rec.State != Queued {
		t.mu.Unlock()
		return nil
	}
	// encore en file : annulée tout de suite (enregistrée et publiée), retirée quand son tour vient
	t.rec.State, t.rec.Phase, t.rec.FinishedAt = Cancelled, "Annulée", store.Now()
	rec := t.rec
	t.mu.Unlock()
	r.st.SaveTask(context.Background(), &rec)
	t.publish(true)
	return nil
}

// Get : tâche en cours, ou finie (depuis la base).
func (r *Runner) Get(ctx context.Context, id string) (Info, error) {
	r.mu.Lock()
	t := r.all[id]
	r.mu.Unlock()
	if t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.info(), nil
	}
	rec, err := r.st.TaskByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Info{}, ErrNotFound
	}
	if err != nil {
		return Info{}, err
	}
	return (&T{rec: *rec}).info(), nil
}

// Recent : tâches récentes d'un serveur, celles en cours à jour.
func (r *Runner) Recent(ctx context.Context, serverID string, limit int) ([]Info, error) {
	recs, err := r.st.RecentTasks(ctx, serverID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Info, 0, len(recs))
	for _, rec := range recs {
		i, err := r.Get(ctx, rec.ID)
		if err != nil {
			i = (&T{rec: *rec}).info()
		}
		out = append(out, i)
	}
	return out, nil
}

// Active : tâches en cours ou en file (instantané envoyé aux nouveaux abonnés).
func (r *Runner) Active() []Info {
	r.mu.Lock()
	ts := make([]*T, 0, len(r.all))
	for _, t := range r.all {
		ts = append(ts, t)
	}
	r.mu.Unlock()
	out := make([]Info, 0, len(ts))
	for _, t := range ts {
		t.mu.Lock()
		out = append(out, t.info())
		t.mu.Unlock()
	}
	return out
}
