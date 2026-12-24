package players

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

const steveID = "11111111-2222-4333-8444-555555555555"

func statsOf(t *testing.T, dir, js string) {
	t.Helper()
	d := filepath.Join(dir, "world", "stats")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, steveID+".json"), []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHistory(t *testing.T) {
	s, f, st, id := setup(t)
	f.running = true
	ctx := context.Background()
	os.WriteFile(filepath.Join(f.dir, "usercache.json"), []byte(`[{"name":"Steve","uuid":"`+steveID+`"}]`), 0o644)
	statsOf(t, f.dir, `{"stats":{"minecraft:mined":{"minecraft:stone":10},"minecraft:custom":{"minecraft:walk_one_cm":1000}}}`)
	start := time.Now().Add(-10 * time.Second)
	n := 0
	at := func() time.Time { n++; return start.Add(time.Duration(n) * time.Second) }
	send := func(r *recorder, when time.Time, l servers.PlayerLine) {
		l.Server, l.At, l.Nano = id, when.UnixMilli(), when.UnixNano()
		r.line(ctx, l)
	}
	joined := at()
	send(s.hist, joined, servers.PlayerLine{Kind: "login", Name: "Steve", Text: "10.0.0.2", Extra: "1, 2, 3"})
	send(s.hist, at(), servers.PlayerLine{Kind: "join", Name: "Steve"})
	send(s.hist, at(), servers.PlayerLine{Kind: "login", Name: "Alex"})
	send(s.hist, at(), servers.PlayerLine{Kind: "chat", Name: "[VIP] Steve", Text: "100% prêt"})
	send(s.hist, at(), servers.PlayerLine{Kind: "death", Name: "Steve", Text: "was slain by Alex", Extra: "Alex"})
	send(s.hist, at(), servers.PlayerLine{Kind: "death", Name: "Villageois", Text: "died"}) // pas un joueur
	send(s.hist, joined, servers.PlayerLine{Kind: "chat", Name: "Steve", Text: "ligne relue"})
	if h, err := s.History(ctx, id, "steve", store.PlayerEventFilter{Limit: 10}); err != nil || h.Current == nil || h.Current.Since != joined.UnixMilli() {
		t.Fatalf("session en cours : %+v %v", h, err)
	}
	statsOf(t, f.dir, `{"stats":{"minecraft:mined":{"minecraft:stone":25,"minecraft:dirt":2},"minecraft:custom":{"minecraft:walk_one_cm":51000,"minecraft:open_chest":3,"minecraft:play_time":900}}}`)
	left := at()
	send(s.hist, left, servers.PlayerLine{Kind: "lost", Name: "Steve", Text: "Disconnected"})
	send(s.hist, at(), servers.PlayerLine{Kind: "leave", Name: "Steve"})
	s.hist.wg.Wait()
	if err := s.Act(ctx, id, "alix", "steve", "ban", "triche"); err != nil {
		t.Fatal(err)
	}

	h, err := s.History(ctx, id, "Steve", store.PlayerEventFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, e := range h.Events {
		types = append(types, e.Type)
	}
	if len(types) != 5 || types[0] != "admin" || types[1] != "leave" || types[2] != "death" || types[3] != "chat" || types[4] != "join" || h.More || h.Current != nil {
		t.Fatalf("événements : %v %+v", types, h)
	}
	if a := h.Events[0]; a.Data.By != "alix" || a.Data.Action != "ban" || a.Detail != "triche" {
		t.Fatalf("action : %+v", a)
	}
	l := h.Events[1]
	if l.Detail != "Disconnected" || l.Data.DurationMS != left.Sub(joined).Milliseconds() || l.Data.Did == nil {
		t.Fatalf("départ : %+v", l)
	}
	if d := l.Data.Did; d.Mined.Total != 17 || d.Mined.Top[0] != (Count{"minecraft:stone", 15}) || d.Meters != 500 || len(d.Other) != 1 || d.Other[0].Value != 3 {
		t.Fatalf("bilan : %+v", d)
	}
	if k, _ := s.History(ctx, id, "Alex", store.PlayerEventFilter{Types: []string{"kill"}, Limit: 10}); len(k.Events) != 1 || k.Events[0].Detail != "Steve" {
		t.Fatalf("victime : %+v", k)
	}
	if q, _ := s.History(ctx, id, "Steve", store.PlayerEventFilter{Query: "100%", Limit: 10}); len(q.Events) != 1 {
		t.Fatalf("recherche : %+v", q.Events)
	}
	p1, _ := s.History(ctx, id, "Steve", store.PlayerEventFilter{Limit: 2})
	last := p1.Events[1]
	p2, _ := s.History(ctx, id, "Steve", store.PlayerEventFilter{Limit: 10, Before: last.At, BeforeID: last.ID})
	if !p1.More || len(p2.Events) != 3 || p2.Events[0].Type != "death" {
		t.Fatalf("pages : %+v %+v", p1, p2)
	}

	// Paper annonce l'arrivée avant la connexion : une seule session, avec l'adresse
	send(s.hist, at(), servers.PlayerLine{Kind: "join", Name: "Paul"})
	send(s.hist, at(), servers.PlayerLine{Kind: "login", Name: "Paul", Text: "10.0.0.3"})
	if p, _ := s.History(ctx, id, "Paul", store.PlayerEventFilter{Limit: 10}); len(p.Events) != 1 || p.Events[0].Data.IP != "10.0.0.3" {
		t.Fatalf("Paul : %+v", p.Events)
	}

	// Craftarr redémarre : lignes relues ignorées, session d'Alex retrouvée, puis fermée par le plantage du serveur
	r := newRecorder(s)
	send(r, joined, servers.PlayerLine{Kind: "login", Name: "Steve"})
	send(r, at().Add(time.Minute), servers.PlayerLine{Kind: "boot"})
	a, _ := st.PlayerEvents(ctx, id, "Alex", store.PlayerEventFilter{Limit: 10})
	if len(a) != 3 || a[2].Type != "join" || (a[0].Type != "leave" && a[1].Type != "leave") {
		t.Fatalf("Alex : %+v", a)
	}
	if again, _ := s.History(ctx, id, "Steve", store.PlayerEventFilter{Limit: 10}); len(again.Events) != 5 {
		t.Fatalf("doublons : %+v", again.Events)
	}
}
