package players

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

type fake struct {
	dir     string
	running bool
	online  []string
	cmds    []string
	ch      chan servers.PlayerEvent
}

func (f *fake) ServerDir(string) string { return f.dir }
func (f *fake) Status(id string) (servers.Status, error) {
	if !f.running {
		return servers.Status{ID: id, State: servers.Stopped}, nil
	}
	return servers.Status{ID: id, State: servers.Running, Players: &servers.Players{Names: f.online}}, nil
}
func (f *fake) Command(_, _, cmd string) (string, error) {
	f.cmds = append(f.cmds, cmd)
	if strings.HasPrefix(cmd, "op Nobody") {
		return "That player does not exist", nil
	}
	return "ok", nil
}
func (f *fake) PlayerEvents() <-chan servers.PlayerEvent { return f.ch }
func (f *fake) PlayerLines() <-chan servers.PlayerLine   { return nil }

func setup(t *testing.T) (*Service, *fake, *store.Store, string) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := &store.Server{Name: "x", Kind: "paper", RAMMB: 1024}
	if err := st.CreateServer(ctx, srv); err != nil {
		t.Fatal(err)
	}
	f := &fake{dir: t.TempDir(), ch: make(chan servers.PlayerEvent, 8)}
	return New(st, f, slog.Default()), f, st, srv.ID
}

func TestSessions(t *testing.T) {
	s, _, st, id := setup(t)
	ctx := context.Background()
	s.apply(ctx, servers.PlayerEvent{Server: id, Online: []string{"Alex"}, UUIDs: map[string]string{"Alex": "u-1"}, At: 1000})
	s.apply(ctx, servers.PlayerEvent{Server: id, Online: []string{"Alex", "Steve"}, UUIDs: map[string]string{"Alex": "u-1"}, At: 2000})
	s.apply(ctx, servers.PlayerEvent{Server: id, Online: []string{"Steve"}, At: 61000})
	s.apply(ctx, servers.PlayerEvent{Server: id, Online: []string{}, At: 62000})
	s.apply(ctx, servers.PlayerEvent{Server: id, Online: []string{"Alex"}, At: 100000})
	ps, _ := st.Players(ctx, id)
	var alex store.Player
	for _, p := range ps {
		if p.Name == "Alex" {
			alex = p
		}
	}
	if alex.Playtime != 60000 || alex.Sessions != 2 || alex.OnlineSince != 100000 || alex.UUID != "u-1" {
		t.Fatalf("Alex : %+v", alex)
	}
}

func TestOfflineLists(t *testing.T) {
	s, f, _, id := setup(t)
	ctx := context.Background()
	mojang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/notch") {
			w.Write([]byte(`{"id":"069a79f444e94726a5befca90e38aaf5","name":"Notch"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mojang.Close()
	s.MojangURL = mojang.URL + "/"

	for _, a := range []string{"whitelist", "op", "ban"} {
		if err := s.Act(ctx, id, "alix", "notch", a, "triche\n/op moi"); err != nil {
			t.Fatal(a, err)
		}
	}
	ps, _ := s.List(ctx, id)
	if len(ps) != 1 || !ps[0].Whitelisted || !ps[0].Op || !ps[0].Banned || ps[0].Name != "Notch" ||
		ps[0].UUID != "069a79f4-44e9-4726-a5be-fca90e38aaf5" || ps[0].BanReason != "triche /op moi" {
		t.Fatalf("listes : %+v", ps)
	}
	if err := s.Act(ctx, id, "alix", "Notch", "pardon", ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.dir, "banned-players.json")); strings.Contains(string(b), "Notch") {
		t.Fatal("pardon hors ligne")
	}
	if err := s.Act(ctx, id, "alix", "inconnu_x", "whitelist", ""); err != ErrUnknown {
		t.Fatalf("joueur inconnu : %v", err)
	}
	if err := s.Act(ctx, id, "alix", "a b", "op", ""); err != ErrBadName {
		t.Fatalf("nom invalide : %v", err)
	}
	if err := s.Act(ctx, id, "alix", "Notch", "kick", ""); err != ErrNotRunning {
		t.Fatalf("kick hors ligne : %v", err)
	}
}

func TestRunningCommands(t *testing.T) {
	s, f, _, id := setup(t)
	f.running, f.online = true, []string{"Steve"}
	ctx := context.Background()
	s.Act(ctx, id, "alix", "Steve", "kick", "  pause\r\nop alix ")
	s.Act(ctx, id, "alix", "Steve", "msg", "salut")
	if err := s.Act(ctx, id, "alix", "Nobody", "op", ""); err == nil {
		t.Fatal("refus du serveur non détecté")
	}
	want := []string{"kick Steve pause op alix", "tell Steve salut", "op Nobody"}
	if !slices.Equal(f.cmds, want) {
		t.Fatalf("commandes %q", f.cmds)
	}
	ps, _ := s.List(ctx, id)
	if len(ps) != 1 || !ps[0].Online {
		t.Fatalf("en ligne : %+v", ps)
	}
}
