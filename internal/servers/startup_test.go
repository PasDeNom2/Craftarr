package servers

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/diag"
	"github.com/craftarr/craftarr/v2/internal/docker"
	"github.com/craftarr/craftarr/v2/internal/events"
	"github.com/craftarr/craftarr/v2/internal/hub"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// lab : un serveur Fabric supervisé par un vrai Manager, face à un faux démon Docker.
type lab struct {
	t  *testing.T
	m  *Manager
	st *store.Store
	id string

	mu    sync.Mutex
	logs  []string // console du conteneur
	calls []string // demandes de Craftarr au conteneur
	told  []string // plantages annoncés
	stop  chan struct{}

	published int // port publié par un conteneur de Craftarr
}

type fakeDoctor struct{ l *lab }

func (d fakeDoctor) Identify(_ string, mods []diag.ModRef) []diag.ModRef {
	out := slices.Clone(mods)
	for i := range out {
		if out[i].File = out[i].ID + ".jar"; out[i].Name == "" {
			out[i].Name = strings.ToUpper(out[i].ID)
		}
	}
	return out
}
func (d fakeDoctor) Removable(_ string, mods []diag.ModRef) []diag.ModRef {
	return slices.DeleteFunc(slices.Clone(mods), func(m diag.ModRef) bool { return m.ID == "utile" })
}
func (d fakeDoctor) Disable(_ context.Context, _ string, mods []diag.ModRef) []diag.ModRef {
	d.l.call("désactive " + mods[0].File)
	return mods
}
func (d fakeDoctor) KnowsClass(_, class string) (bool, bool) {
	return class == "net/minecraft/class_310", true
}

func (l *lab) call(s string) { l.mu.Lock(); l.calls = append(l.calls, s); l.mu.Unlock() }

func newLab(t *testing.T) *lab {
	l := &lab{t: t, stop: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
		switch p {
		case "version":
			io.WriteString(w, `{"ApiVersion":"1.43"}`)
		case "json":
			if strings.HasSuffix(r.URL.Path, "/containers/json") {
				fmt.Fprintf(w, `[{"Id":"c1","Ports":[{"PublicPort":%d}]}]`, l.published)
				return
			}
			io.WriteString(w, `{"Id":"c1","State":{"Status":"exited","Running":false}}`)
		case "logs":
			l.mu.Lock()
			defer l.mu.Unlock()
			for _, x := range l.logs {
				line := time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano) + " " + x + "\n"
				h := make([]byte, 8)
				binary.BigEndian.PutUint32(h[4:], uint32(len(line)))
				w.Write(append(h, line...))
			}
		case "start", "stop", "kill":
			l.call(p)
			if p == "stop" {
				<-l.stop // Docker répond quand le conteneur est arrêté
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	dk, err := docker.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if l.m, err = New(Options{DataDir: t.TempDir(), Name: "t"}, st, dk, hub.New(), log); err != nil {
		t.Fatal(err)
	}
	l.m.ctx, l.m.Doctor, l.st = ctx, fakeDoctor{l}, st
	l.m.Events = func(e events.Event) {
		if e.Kind == events.ServerCrashed {
			l.mu.Lock()
			l.told = append(l.told, e.Text)
			l.mu.Unlock()
		}
	}
	s := &store.Server{Name: "Labo", Kind: "fabric", MCVersion: "1.21.1", RAMMB: 1024, Port: 25999}
	if err := st.CreateServer(ctx, s); err != nil {
		t.Fatal(err)
	}
	l.id = s.ID
	r := l.m.newRuntime(*s, Stopped)
	r.container, r.cfg = "c1", l.m.wantCfg(s)
	l.m.rt[s.ID] = r
	return l
}

func (l *lab) event(action, code string) {
	var e docker.Event
	e.Action, e.TimeNano = action, time.Now().UnixNano()
	e.Actor.ID, e.Actor.Attributes = "c1", map[string]string{label: l.id, "exitCode": code}
	l.m.onEvent(e)
}

// launch : Docker lance le conteneur, qui affiche ces lignes.
func (l *lab) launch(lines ...string) {
	l.mu.Lock()
	l.logs = append([]string{"[init] Starting the Minecraft server..."}, lines...)
	l.mu.Unlock()
	l.event("start", "")
	r, _ := l.m.get(l.id)
	l.until("Java lancé", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.jvm })
}

func (l *lab) until(what string, ok func() bool) {
	l.t.Helper()
	for range 300 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s, _ := l.m.Status(l.id)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.t.Fatalf("%s : toujours pas (%s « %s », %v)", what, s.State, s.Detail, l.calls)
}

func (l *lab) state(st State, detail string) {
	l.t.Helper()
	l.until(fmt.Sprintf("%s « %s »", st, detail), func() bool { s, _ := l.m.Status(l.id); return s.State == st && s.Detail == detail })
}

func (l *lab) count(call string) (n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (l *lab) desired() bool {
	s, err := l.st.ServerByID(context.Background(), l.id)
	return err == nil && s.DesiredRunning
}

const missing = "\t - Mod 'Beau' (beau) 1.0 requires any version of fabric-api, which is missing!"

// Un mod obligatoire manque : un seul essai, et ce que Docker relance ou tue ensuite ne change pas le message.
func TestGiveUpAtFirstCertainFailure(t *testing.T) {
	l := newLab(t)
	if err := l.m.Start(l.m.ctx, l.id); err != nil {
		t.Fatal(err)
	}
	l.launch(missing)
	l.event("die", "1")
	l.event("start", "") // Docker le relance avant même que la console soit relue
	const want = "Le serveur n'a pas pu démarrer : FABRIC-API manque, ou n'est pas dans la bonne version. Demandé par Beau."
	l.state(Crashed, want)
	l.until("arrêt demandé à Docker", func() bool { return l.count("stop") == 1 })
	l.event("die", "137") // tué par cet arrêt : ni un plantage, ni un manque de mémoire
	l.event("start", "")
	l.state(Crashed, want)
	if l.desired() {
		t.Error("il repartirait avec Craftarr")
	}
	if len(l.told) != 1 || !strings.HasSuffix(l.told[0], want) {
		t.Errorf("annonces : %q", l.told)
	}

	// « Démarrer » pendant que Docker l'arrête encore : attend, puis repart pour de bon
	done := make(chan error)
	go func() { done <- l.m.Start(l.m.ctx, l.id) }()
	time.Sleep(50 * time.Millisecond)
	if l.count("start") != 1 {
		t.Fatal("relancé avant la fin de l'arrêt")
	}
	close(l.stop)
	if err := <-done; err != nil || l.count("start") != 2 {
		t.Fatal(err, l.calls)
	}
	l.event("die", "137") // événement en retard
	l.state(Starting, "")
	l.launch()
	l.event("health_status: healthy", "")
	l.state(Running, "")
	if !l.desired() {
		t.Error("démarrage non retenu")
	}
}

// Un mod en panne peut venir d'un incident passager : Docker réessaie, puis Craftarr renonce, sans parler de mémoire.
func TestRetriesNameTheMod(t *testing.T) {
	l := newLab(t)
	close(l.stop)
	l.m.Start(l.m.ctx, l.id)
	const why, trace = "Le serveur n'a pas pu démarrer. En cause : FEU.", "java.lang.RuntimeException: Could not execute entrypoint stage 'main' due to errors, provided by 'feu' at 'a.Feu'!"
	for range crashLimit - 1 {
		l.launch(trace)
		l.event("die", "1")
		l.state(Crashed, why+" Redémarrage automatique…")
	}
	l.launch(trace)
	l.event("die", "1")
	last := why + " 3 plantages en 10 min : redémarrage automatique suspendu, consultez la console."
	l.state(Crashed, last)
	l.event("start", "")
	l.event("die", "137")
	l.state(Crashed, last)
	if len(l.told) != crashLimit {
		t.Errorf("annonces : %q", l.told)
	}
}

// Une classe du jeu demandée par un mod Fabric : il est désactivé et le serveur repart. Utile à d'autres, il est nommé.
func TestFabricClientMod(t *testing.T) {
	trace := func(id string) []string {
		return []string{"java.lang.RuntimeException: Could not execute entrypoint stage 'main' due to errors, provided by '" + id + "' at 'a.X'!", "Caused by: java.lang.NoClassDefFoundError: net/minecraft/class_310"}
	}
	l := newLab(t)
	close(l.stop)
	l.m.Start(l.m.ctx, l.id)
	l.launch(trace("hud")...)
	l.event("die", "1")
	l.until("mod désactivé et serveur relancé", func() bool { return l.count("désactive hud.jar") == 1 && l.count("start") == 2 })
	l.launch(trace("utile")...)
	l.event("die", "1")
	l.state(Crashed, "Le serveur n'a pas pu démarrer : UTILE ne fonctionne que dans le jeu.")
	if s, _ := l.m.Status(l.id); len(s.Issues) != 2 || s.Issues[0].Kind != diag.Disabled || s.Issues[1].Kind != diag.Client {
		t.Errorf("%+v", s.Issues)
	}
}

// Un serveur en ligne qui plante est relancé par Docker ; arrêté par l'utilisateur à ce moment, il le reste.
func TestCrashThenStop(t *testing.T) {
	l := newLab(t)
	close(l.stop)
	l.m.Start(l.m.ctx, l.id)
	l.launch()
	l.event("health_status: healthy", "")
	l.event("die", "1")
	l.state(Crashed, "Arrêt inattendu (code 1). Redémarrage automatique…")
	l.m.Stop(l.m.ctx, l.id)
	l.event("start", "") // relancé juste avant que l'arrêt n'agisse
	l.event("die", "137")
	l.state(Stopped, "")
}

// Arrêté ou tué hors de Craftarr (Docker Desktop…) : Docker ne le relance pas, ce n'est donc pas un plantage.
func TestStoppedFromOutside(t *testing.T) {
	defer func(d time.Duration) { stopGrace = d }(stopGrace)
	stopGrace = 50 * time.Millisecond
	l := newLab(t)
	close(l.stop)
	l.m.Start(l.m.ctx, l.id)
	for _, code := range []string{"137", "1"} { // tué, ou planté en s'arrêtant ; puis relancé aussitôt : docker restart
		l.launch()
		l.event("health_status: healthy", "")
		l.event("kill", "")
		l.event("die", code)
		l.state(Stopped, "")
	}
	l.launch()
	time.Sleep(4 * stopGrace)
	if !l.desired() {
		t.Error("relancé hors de Craftarr : il ne repartirait plus avec la machine")
	}
	l.event("kill", "")
	l.event("die", "137")
	l.state(Stopped, "")
	l.until("arrêt retenu", func() bool { return !l.desired() })
	if len(l.told) != 0 {
		t.Errorf("annonces : %q", l.told)
	}
	// le même code sans demande d'arrêt reste un plantage
	l.launch()
	l.event("health_status: healthy", "")
	l.event("die", "137")
	l.state(Crashed, "Le serveur a été tué (code 137), le plus souvent parce que la machine manque de mémoire. Redémarrage automatique…")
}

// Installation d'un modpack annulée puis relancée : l'ancienne erreur disparaît dès le nouvel essai, et après lui.
func TestInstallAgain(t *testing.T) {
	l := newLab(t)
	close(l.stop)
	s := &store.Server{Name: "Pack", Kind: "modpack", RAMMB: 2048, Port: 25998}
	if err := l.st.CreateServer(l.m.ctx, s); err != nil {
		t.Fatal(err)
	}
	l.id = s.ID
	l.m.Register(s)
	l.m.Reserve(s.ID) // premier essai : déjà réservé
	for range 2 {
		l.m.Abandon(s.ID, "Installation annulée.")
		l.state(Error, "Installation annulée.")
		l.m.Reserve(s.ID)
		l.state(Provisioning, "")
	}
	_, release, err := l.m.Hold(l.m.ctx, s.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	release(false)
	l.state(Stopped, "")
	// erreur d'un serveur déjà installé : elle ne survit pas à un changement d'installation
	l.m.Abandon(s.ID, "Préparation impossible.")
	if err := l.m.Reconfigure(l.m.ctx, s.ID, func(sv *store.Server) { sv.MCVersion = "26.3" }); err != nil {
		t.Fatal(err)
	}
	l.state(Stopped, "")
}

func TestBlameText(t *testing.T) {
	ref := func(names ...string) (l []diag.ModRef) {
		for _, n := range names {
			l = append(l, diag.ModRef{Name: n})
		}
		return
	}
	for _, c := range []struct {
		issues []diag.Issue
		want   string
		sure   bool
	}{
		{nil, "", false},
		{[]diag.Issue{{Kind: diag.Failed, Mods: ref("A", "B", "A")}}, ". En cause : A, B.", false},
		{[]diag.Issue{{Kind: diag.Missing, Mods: ref("A", "B"), Needs: []diag.ModRef{{ID: "minecraft"}}}}, " : A, B ne sont pas faits pour cette version de Minecraft.", true},
		{[]diag.Issue{{Kind: diag.Missing, Mods: ref("A"), Needs: []diag.ModRef{{ID: "neoforge"}}}, {Kind: diag.Failed, Mods: ref("Z")}}, " : A n'est pas fait pour cette version de NeoForge.", true},
		{[]diag.Issue{{Kind: diag.Missing, Mods: ref("A"), Needs: ref("X")}, {Kind: diag.Missing, Mods: ref("B"), Needs: ref("Y")}}, ". Des mods manquent, ou ne sont pas dans la bonne version : X, Y.", true},
		{[]diag.Issue{{Kind: diag.Duplicate, Mods: ref("A", "A")}}, ". Mod présent en double : A.", true},
		{[]diag.Issue{{Kind: diag.Conflict, Mods: ref("A", "B")}}, ". Mods incompatibles entre eux : A, B.", true},
		{[]diag.Issue{{Kind: diag.Java, Java: 25, Mods: ref("A")}}, " : A demande Java 25.", true},
		{[]diag.Issue{{Kind: diag.Java, Java: 25, Mods: []diag.ModRef{{Class: "a/B"}}}}, " : un mod demande Java 25.", true},
	} {
		want := c.want
		if want != "" {
			want = "Le serveur n'a pas pu démarrer" + want
		}
		if got, sure := blameText(c.issues); got != want || sure != c.sure {
			t.Errorf("%q %v, attendu %q", got, sure, want)
		}
	}
}
