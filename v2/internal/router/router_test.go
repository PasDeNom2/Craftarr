package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/store"
)

func TestNames(t *testing.T) {
	for d, ok := range map[string]bool{"mc.lan": true, "jeu.exemple.fr": true, "lan": false, "a..fr": false, "Mc.fr": false, "-a.fr": false, "10.0.0.1": false} {
		if ValidDomain(d) != ok {
			t.Errorf("domaine %q", d)
		}
	}
	for h, ok := range map[string]bool{"survie": true, "a-b": true, "-a": false, "a.b": false, "": false, strings.Repeat("a", 64): false} {
		if ValidHost(h) != ok {
			t.Errorf("sous-domaine %q", h)
		}
	}
	s := &store.Server{Slug: "survie"}
	if a := Address(store.RouterConfig{Enabled: true, Domain: "mc.lan", Port: 25565}, s); a != "survie.mc.lan" {
		t.Error(a)
	}
	s.Extras.Subdomain = "x"
	if a := Address(store.RouterConfig{Enabled: true, Domain: "mc.lan", Port: 25570}, s); a != "x.mc.lan:25570" {
		t.Error(a)
	}
}

func TestRoutes(t *testing.T) {
	table := map[string]map[string]string{"vieux.mc.lan": {"backend": "a:1"}, "survie.mc.lan": {"backend": "avant:25565"}, "ok.mc.lan": {"backend": "ok:25565"}}
	writes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode(table)
		case http.MethodDelete:
			writes++
			delete(table, strings.TrimPrefix(r.URL.Path, "/routes/"))
		case http.MethodPost:
			writes++
			var b struct{ ServerAddress, Backend string }
			json.NewDecoder(r.Body).Decode(&b)
			table[b.ServerAddress] = map[string]string{"backend": b.Backend}
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer srv.Close()
	s := &Service{http: srv.Client()}
	want := map[string]string{"survie.mc.lan": "craftarr-survie:25565", "ok.mc.lan": "ok:25565"}
	if err := s.routes(context.Background(), srv.URL, want); err != nil {
		t.Fatal(err)
	}
	if len(table) != 2 || table["survie.mc.lan"]["backend"] != "craftarr-survie:25565" || writes != 3 {
		t.Fatalf("%v (%d écritures)", table, writes)
	}
	if err := s.routes(context.Background(), srv.URL, want); err != nil || writes != 3 {
		t.Fatalf("rien ne devait changer : %v %d", err, writes)
	}
}
