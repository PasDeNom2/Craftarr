package notify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/store"
)

func setup(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := New(st, make([]byte, 32), slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Backoff = []time.Duration{time.Millisecond, time.Millisecond}
	return s, st
}

func hook(t *testing.T, s *Service, st *store.Store, kind, raw string) store.Webhook {
	t.Helper()
	host, err := s.CheckURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	h := &store.Webhook{ID: store.NewID(), Name: "test", Kind: kind, Host: host, Enabled: true,
		Events: []string{string(events.ServerCrashed)}, Servers: []string{}}
	n, ct := s.Seal(h.ID, raw)
	if err := st.InsertWebhook(context.Background(), h, n, ct); err != nil {
		t.Fatal(err)
	}
	return *h
}

func TestDiscordWithRetries(t *testing.T) {
	s, st := setup(t)
	var hits int32
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch atomic.AddInt32(&hits, 1) {
		case 1:
			w.WriteHeader(500)
		case 2:
			w.Header().Set("Retry-After", "0.01")
			w.WriteHeader(429)
		default:
			body, _ = io.ReadAll(r.Body)
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	h := hook(t, s, st, "discord", srv.URL+"/api/webhooks/123/jeton-secret")
	e := events.Event{Kind: events.ServerCrashed, Server: "x", ServerName: "Survie", Text: "Survie a planté.", At: time.Now().UnixMilli(), Bad: true}
	if err := s.deliver(context.Background(), h, e); err != nil {
		t.Fatal(err)
	}
	if hits != 3 {
		t.Fatalf("tentatives = %d", hits)
	}
	var p struct {
		Username string
		Embeds   []struct {
			Description string
			Color       int
			Footer      struct{ Text string }
		}
	}
	json.Unmarshal(body, &p)
	if p.Username != "Craftarr" || len(p.Embeds) != 1 || p.Embeds[0].Color != 0xE5484D || p.Embeds[0].Footer.Text != "Survie" {
		t.Fatalf("charge Discord = %s", body)
	}
	got, _ := st.Webhook(context.Background(), h.ID)
	if !got.LastOK || got.LastAt == 0 || got.Host != strings.TrimPrefix(srv.URL, "http://") {
		t.Fatalf("résultat = %+v", got)
	}
}

func TestPermanentFailureAndSecrecy(t *testing.T) {
	s, st := setup(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.URL.Path == "/redir" {
			http.Redirect(w, r, "http://169.254.169.254/latest", http.StatusFound)
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	e := events.Event{Kind: events.ServerCrashed, Text: "x"}
	h := hook(t, s, st, "json", srv.URL+"/hooks/jeton-secret")
	if err := s.deliver(context.Background(), h, e); err == nil || hits != 1 {
		t.Fatalf("404 : err=%v, tentatives=%d (pas de reprise attendue)", err, hits)
	}
	r := hook(t, s, st, "json", srv.URL+"/redir")
	if err := s.deliver(context.Background(), r, e); err == nil || !strings.Contains(err.Error(), "redirection") {
		t.Fatalf("redirection suivie : %v", err)
	}
	// destinataire injoignable : le message d'erreur ne contient pas le jeton de l'URL
	dead := hook(t, s, st, "json", "http://127.0.0.1:1/hooks/jeton-secret")
	err := s.deliver(context.Background(), dead, e)
	got, _ := st.Webhook(context.Background(), dead.ID)
	if err == nil || strings.Contains(err.Error(), "jeton-secret") || strings.Contains(got.LastDetail, "jeton-secret") || got.LastOK {
		t.Fatalf("erreur = %v / %+v", err, got)
	}
	// la liste des webhooks ne contient jamais l'URL
	hs, _ := st.Webhooks(context.Background())
	b, _ := json.Marshal(hs)
	if strings.Contains(string(b), "jeton-secret") {
		t.Fatal("URL en clair en base")
	}
}

func TestCheckURLAndMatches(t *testing.T) {
	s, _ := setup(t)
	s.Blocked = []string{"docker-proxy"}
	for _, bad := range []string{"ftp://x/y", "notaurl", "http://user:pw@host/x", "http://docker-proxy:2375/containers/create", "https://"} {
		if _, err := s.CheckURL(bad); err == nil {
			t.Fatalf("accepté : %s", bad)
		}
	}
	if host, err := s.CheckURL(" https://discord.com/api/webhooks/1/abc "); err != nil || host != "discord.com" {
		t.Fatalf("%q %v", host, err)
	}
	h := store.Webhook{Enabled: true, Events: []string{"server.crashed"}, Servers: []string{"a"}}
	if !Matches(h, events.Event{Kind: events.ServerCrashed, Server: "a"}) ||
		Matches(h, events.Event{Kind: events.ServerCrashed, Server: "b"}) ||
		Matches(h, events.Event{Kind: events.ServerStarted, Server: "a"}) {
		t.Fatal("filtre")
	}
	h.Servers = nil
	if !Matches(h, events.Event{Kind: events.ServerCrashed, Server: "b"}) {
		t.Fatal("tous les serveurs")
	}
	h.Enabled = false
	if Matches(h, events.Event{Kind: events.ServerCrashed, Server: "b"}) {
		t.Fatal("désactivé")
	}
}

func TestRunDispatches(t *testing.T) {
	s, st := setup(t)
	got := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- string(b)
	}))
	defer srv.Close()
	hook(t, s, st, "json", srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	s.Sink(events.Event{Kind: events.ServerStarted, Text: "ignoré (non abonné)"})
	s.Sink(events.Event{Kind: events.ServerCrashed, Server: "srv", ServerName: "Survie", Text: "plantage"})
	select {
	case b := <-got:
		if !strings.Contains(b, `"event":"server.crashed"`) || !strings.Contains(b, `"name":"Survie"`) {
			t.Fatalf("charge JSON = %s", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("rien reçu")
	}
	select {
	case b := <-got:
		t.Fatalf("événement non abonné envoyé : %s", b)
	case <-time.After(200 * time.Millisecond):
	}
}
