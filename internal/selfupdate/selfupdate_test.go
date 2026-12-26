package selfupdate

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/docker"
)

func TestVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"2.14.0", "3.0.0", true}, {"3.0.0", "v3.0.1", true}, {"3.10.0", "3.9.9", false}, {"3.0.0", "3.0.0", false}, {"", "3.0.0", true}} {
		if Less(c.a, c.b) != c.want {
			t.Errorf("Less(%s, %s) = %v", c.a, c.b, !c.want)
		}
	}
}

// fakeDocker imite les quelques appels employés, avec un conteneur installé par Compose sous labels.
func fakeDocker(t *testing.T, labels map[string]string, created *docker.CreateSpec) *docker.Client {
	t.Helper()
	host, _ := os.Hostname()
	mux := http.NewServeMux()
	out := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) { out(w, map[string]string{"ApiVersion": "1.47"}) })
	mux.HandleFunc("GET /v1.43/containers/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "proxy" {
			out(w, map[string]any{"Id": "proxy", "Mounts": []map[string]string{{"Source": "/run/user/1000/docker.sock", "Destination": "/var/run/docker.sock"}}})
		} else if r.PathValue("id") == host {
			out(w, map[string]any{"Id": host, "Config": map[string]any{"Labels": labels}, "Mounts": []map[string]string{{"Source": "/srv/craftarr/craftarr-data", "Destination": "/data"}, {"Source": "/srv/craftarr/data", "Destination": "/v1"}}})
		} else {
			http.Error(w, "{}", http.StatusNotFound)
		}
	})
	mux.HandleFunc("GET /v1.43/containers/json", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, helperLabel) {
			out(w, []any{})
			return
		}
		out(w, []map[string]any{{"Id": "proxy", "Labels": map[string]string{"com.docker.compose.service": "docker-proxy"}}})
	})
	mux.HandleFunc("GET /v1.43/images/{rest...}", func(w http.ResponseWriter, _ *http.Request) { out(w, map[string]string{}) })
	mux.HandleFunc("DELETE /v1.43/containers/{id}", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "{}", http.StatusNotFound) })
	mux.HandleFunc("POST /v1.43/containers/create", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(created)
		out(w, map[string]string{"Id": "helper"})
	})
	mux.HandleFunc("POST /v1.43/containers/helper/start", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	c, err := docker.New("tcp://" + strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// La page peut être quittée pendant la première recherche : celle-ci va au bout, au lieu de passer pour un échec.
func TestFirstCheckOutlivesThePage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"tag_name":"3.1.0"}`) }))
	defer ts.Close()
	var spec docker.CreateSpec
	s := New("3.0.0", t.TempDir(), fakeDocker(t, map[string]string{}, &spec), content.NewPool(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.API = ts.URL
	gone, leave := context.WithCancel(context.Background())
	leave()
	s.Status(gone)
	if st := s.Status(context.Background()); st.CheckFailed || st.Latest != "3.1.0" {
		t.Fatalf("état : %+v", st)
	}
}

func TestStart(t *testing.T) {
	gh := http.NewServeMux()
	answer := `{"tag_name":"3.1.0","body":"nouveautés\r\n","published_at":"2026-12-24T00:00:00Z","html_url":"https://exemple/3.1.0"}`
	gh.HandleFunc("GET /releases/latest", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, answer) })
	ts := httptest.NewServer(gh)
	defer ts.Close()
	labels := map[string]string{"com.docker.compose.project": "craftarr", "com.docker.compose.service": "craftarr",
		"com.docker.compose.project.working_dir": "/srv/craftarr", "com.docker.compose.project.config_files": "/srv/craftarr/docker-compose.yml"}
	var spec docker.CreateSpec
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New("3.0.0", dir, fakeDocker(t, labels, &spec), content.NewPool(), log)
	s.API, s.data = ts.URL, "/data"
	ctx := context.Background()

	st := s.Status(ctx)
	if !st.Available || st.Latest != "3.1.0" || st.Notes != "nouveautés" || st.URL != "https://exemple/3.1.0" || st.Unsupported != "" || st.Job != nil {
		t.Fatalf("état : %+v", st)
	}
	// release illisible : l'échec est signalé, la réponse précédente reste
	good := answer
	answer = `{"tag_name":"nightly"}`
	s.Check(ctx)
	if st := s.Status(ctx); !st.CheckFailed || st.Latest != "3.1.0" {
		t.Fatalf("release illisible : %+v", st)
	}
	answer = good
	if _, err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx); err != ErrRunning && s.running() {
		t.Fatalf("deuxième lancement : %v", err)
	}
	for s.running() {
	}
	env := strings.Join(spec.Env, "\n")
	if spec.Image != helperImage || !strings.Contains(env, "UPD_TAG=3.1.0") || !strings.Contains(env, "UPD_DIR=/srv/craftarr\n") || !spec.HostConfig.AutoRemove {
		t.Errorf("conteneur : %+v", spec)
	}
	if m := spec.HostConfig.Mounts; len(m) != 3 || m[1].Source != "/srv/craftarr/craftarr-data" || m[2].Source != "/run/user/1000/docker.sock" {
		t.Errorf("montages : %+v", spec.HostConfig.Mounts)
	}
	// conteneur disparu en route : échec signalé
	if j := s.Status(ctx).Job; j == nil || j.State != "failed" || j.Code != "interrupted" {
		t.Errorf("mise à jour interrompue : %+v", j)
	}

	labels["com.docker.compose.project.config_files"] = "/srv/craftarr/prod.yml"
	if st := s.Status(ctx); st.Unsupported == "" {
		t.Error("fichiers Compose personnalisés acceptés")
	}
}

func (s *Service) running() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.starting }
