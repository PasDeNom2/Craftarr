package world

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

func TestWorldRoot(t *testing.T) {
	for _, c := range []struct {
		names []string
		root  string
		ok    bool
	}{
		{[]string{"level.dat", "region/r.0.0.mca"}, "", true},
		{[]string{"MonMonde/level.dat", "MonMonde/region/r.0.0.mca", "MonMonde_nether/DIM-1/region/r.mca"}, "MonMonde", true},
		{[]string{"export/survie/level.dat", "export/survie/data/x.dat", "export/survie/DIM1/level.dat"}, "export/survie", true},
		{[]string{"__MACOSX/level.dat", "readme.txt"}, "", false},
	} {
		root, ok := worldRoot(c.names)
		if root != c.root || ok != c.ok {
			t.Errorf("worldRoot(%v) = %q, %v", c.names, root, ok)
		}
	}
	place := placeWorld("export/survie")
	for in, want := range map[string]string{
		"export/survie/level.dat":            "world/level.dat",
		"export/survie_nether/DIM-1/r.mca":   "world_nether/DIM-1/r.mca",
		"export/survie_the_end/DIM1/r.mca":   "world_the_end/DIM1/r.mca",
		"export/autre/level.dat":             "",
		"export/survie.txt":                  "",
		"export/survie_nether_bis/level.dat": "",
	} {
		got, ok := place(in)
		if got != want || ok != (want != "") {
			t.Errorf("placeWorld(%q) = %q, %v", in, got, ok)
		}
	}
	if got, _ := placeWorld("")("region/r.0.0.mca"); got != "world/region/r.0.0.mca" {
		t.Errorf("racine : %q", got)
	}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSwapWorld(t *testing.T) {
	dir, stage := t.TempDir(), t.TempDir()
	write(t, filepath.Join(dir, "server.properties"), "level-name=survie\n")
	write(t, filepath.Join(dir, "survie", "level.dat"), "ancien")
	write(t, filepath.Join(dir, "survie_nether", "x"), "ancien nether")
	write(t, filepath.Join(dir, "mods", "a.jar"), "mod")
	write(t, filepath.Join(stage, "world", "level.dat"), "nouveau")
	if err := swapWorld(dir, stage); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "survie", "level.dat")); string(b) != "nouveau" {
		t.Fatalf("monde = %q", b)
	}
	// l'archive n'avait pas de Nether : l'ancien est retiré (il appartenait à l'ancien monde)
	if _, err := os.Stat(filepath.Join(dir, "survie_nether")); err == nil {
		t.Fatal("ancien Nether conservé")
	}
	if _, err := os.Stat(filepath.Join(dir, "mods", "a.jar")); err != nil {
		t.Fatal("fichier hors monde touché")
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".old") {
			t.Fatalf("reste %s", e.Name())
		}
	}
	// level-name refusé s'il sort du dossier
	write(t, filepath.Join(dir, "server.properties"), "level-name=../../etc\n")
	if LevelName(dir) != "world" {
		t.Fatal("level-name dangereux accepté")
	}
}

func TestParseProgress(t *testing.T) {
	pct, eta, ok := parseProgress("§a[Chunky] Task running for minecraft:overworld. Processed: 12,345 chunks (42.50%), ETA: 1:02:03, Rate: 120.5 cps")
	if !ok || pct != 42.5 || eta != "1:02:03" {
		t.Fatalf("= %v %q %v", pct, eta, ok)
	}
	if _, _, ok := parseProgress("[Chunky] No tasks are running."); ok {
		t.Fatal("aucune tâche lue comme une progression")
	}
}

func TestParseLive(t *testing.T) {
	l := parseLive("[Chunky] Task running for minecraft:overworld. Processed: 1406 chunks (1.00%), ETA: 0:10:00, Rate: 231.5 chunks/s, Current: 1, 2", 1)
	if l.Chunks != 1406 || l.Total != 140600 || l.Rate != 231.5 {
		t.Fatalf("= %+v", l)
	}
}

func TestPregenHelpers(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "plugins", "ChunkyBorder-1.2.jar"), "")
	if hasChunky(filepath.Join(dir, "plugins")) {
		t.Fatal("ChunkyBorder pris pour Chunky")
	}
	write(t, filepath.Join(dir, "plugins", "Chunky-Bukkit-1.4.28.jar"), "")
	if !hasChunky(filepath.Join(dir, "plugins")) {
		t.Fatal("Chunky non détecté")
	}
	if disablePauseWhenEmpty(dir) {
		t.Fatal("server.properties absent : rien à modifier")
	}
	write(t, filepath.Join(dir, "server.properties"), "motd=x\npause-when-empty-seconds=60\n")
	if !disablePauseWhenEmpty(dir) || disablePauseWhenEmpty(dir) {
		t.Fatal("pause-when-empty-seconds : une seule modification attendue")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "server.properties")); string(b) != "motd=x\npause-when-empty-seconds=0\n" {
		t.Fatalf("server.properties = %q", b)
	}
	if w, err := NormalizeWorlds([]string{"minecraft:the_end", "minecraft:overworld"}); err != nil || w != "minecraft:overworld,minecraft:the_end" {
		t.Fatalf("NormalizeWorlds = %q, %v", w, err)
	}
	if _, err := NormalizeWorlds([]string{"minecraft:overworld", "../x"}); err == nil {
		t.Fatal("dimension inconnue acceptée")
	}
}

// fakeChunky : serveur Paper en marche, avec un Chunky simulé derrière la console.
type fakeChunky struct {
	mu      sync.Mutex
	dir     string
	srv     store.Server
	loaded  bool   // Chunky chargé par le serveur
	task    string // dimension de la tâche en cours
	paused  string // dimension d'une tâche en pause
	world   string
	pct     float64
	players int
	started int64
	sent    []string
}

func (f *fakeChunky) Server(string) (store.Server, error) { return f.srv, nil }
func (f *fakeChunky) ServerDir(string) string             { return f.dir }
func (f *fakeChunky) Status(id string) (servers.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return servers.Status{ID: id, State: servers.Running, StartedAt: f.started, Players: &servers.Players{Online: f.players}}, nil
}

func (f *fakeChunky) Query(_, cmd string) (string, error) { return f.Command("", "", cmd) }

func (f *fakeChunky) Command(_, _, cmd string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, cmd)
	if !f.loaded {
		return "Unknown or incomplete command, see below for error", nil
	}
	arg, _ := strings.CutPrefix(cmd, "chunky ")
	switch {
	case arg == "progress":
		if f.task == "" {
			return "[Chunky] No tasks are running.", nil
		}
		return "[Chunky] Task running for " + f.task + ". Processed: 100 chunks (" + strconv.FormatFloat(f.pct, 'f', 2, 64) + "%), ETA: 0:05:00", nil
	case strings.HasPrefix(arg, "world "):
		f.world = strings.TrimPrefix(arg, "world ")
	case arg == "start":
		f.task, f.pct = f.world, 0
		return "[Chunky] Task started for " + f.world + ".", nil
	case arg == "pause":
		f.paused, f.task = f.task, ""
		return "[Chunky] Task paused.", nil
	case arg == "continue":
		if f.paused == "" {
			return "[Chunky] No tasks to continue.", nil
		}
		f.task, f.paused = f.paused, ""
		return "[Chunky] Task continuing for " + f.task + ".", nil
	case arg == "cancel":
		f.task, f.paused = "", ""
	}
	return "", nil
}

func (f *fakeChunky) set(fn func(f *fakeChunky)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func TestPregenCycle(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(data, "craftarr.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sv := &store.Server{Name: "Survie", Kind: "paper", RAMMB: 2048}
	if err := st.CreateServer(ctx, sv); err != nil {
		t.Fatal(err)
	}
	fc := &fakeChunky{dir: filepath.Join(data, "srv"), srv: *sv}
	os.MkdirAll(fc.dir, 0o755)
	installs := 0
	s := &Service{st: st, cmd: fc, data: data, pgBusy: map[string]bool{}, pgTried: map[string]time.Time{}, pgProps: map[string]int64{}, sizes: map[string]sized{}}
	s.addChunky = func(string) error {
		fc.set(func(*fakeChunky) { installs++ })
		write(t, filepath.Join(fc.dir, "plugins", "Chunky-Bukkit-1.4.28.jar"), "")
		return nil
	}
	state := func() store.Pregen {
		t.Helper()
		p, err := st.PregenOf(ctx, sv.ID)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	step := func(want string) store.Pregen {
		t.Helper()
		if err := s.tick(ctx, sv.ID); err != nil {
			t.Fatal(err)
		}
		p := state()
		if p.Status != want {
			t.Fatalf("état %q, attendu %q (%+v) ; commandes : %v", p.Status, want, p, fc.sent)
		}
		return p
	}

	// Vanilla : refusé
	vanilla := &store.Server{Name: "V", Kind: "vanilla", RAMMB: 1024}
	st.CreateServer(ctx, vanilla)
	fc.srv = *vanilla
	if _, err := s.SetPregen(ctx, vanilla.ID, true, 3000, "minecraft:overworld", true); err != ErrPregenUnsupported {
		t.Fatalf("vanilla : %v", err)
	}
	fc.srv = *sv

	// activation : la première passe (lancée par SetPregen) installe Chunky
	if _, err := s.SetPregen(ctx, sv.ID, true, 2000, "minecraft:overworld,minecraft:the_nether", true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for state().Status != PgInstalling {
		if time.Now().After(deadline) {
			t.Fatalf("installation non lancée : %+v", state())
		}
		time.Sleep(10 * time.Millisecond)
	}
	for {
		s.pgMu.Lock()
		busy := s.pgBusy[sv.ID]
		s.pgMu.Unlock()
		if !busy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// jar présent mais serveur démarré avant : redémarrage nécessaire
	step(PgNeedsRestart)
	// redémarré, mais un joueur est déjà là : en attente (et non « redémarrez »), puis départ quand il part
	fc.set(func(f *fakeChunky) { f.loaded, f.players = true, 1 })
	step(PgWaiting)
	step(PgWaiting)
	fc.set(func(f *fakeChunky) { f.players = 0 })
	step(PgRunning)
	if !strings.Contains(strings.Join(fc.sent, "|"), "chunky world minecraft:overworld|chunky spawn|chunky radius 2000|chunky start") {
		t.Fatalf("démarrage : %v", fc.sent)
	}
	fc.set(func(f *fakeChunky) { f.pct = 50 })
	if p := step(PgRunning); p.Progress != 25 || p.ETA != "0:05:00" {
		t.Fatalf("progression = %+v", p)
	}
	// un joueur arrive : pause ; il part : reprise
	fc.set(func(f *fakeChunky) { f.players = 1 })
	step(PgPaused)
	step(PgPaused)
	fc.set(func(f *fakeChunky) { f.players = 0 })
	step(PgRunning)
	// désactivée puis réactivée : la même tâche reprend, sans repartir de zéro
	settle := func() {
		time.Sleep(20 * time.Millisecond)
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			s.pgMu.Lock()
			busy := s.pgBusy[sv.ID]
			s.pgMu.Unlock()
			if !busy {
				return
			}
		}
	}
	const both = "minecraft:overworld,minecraft:the_nether"
	if p, err := s.SetPregen(ctx, sv.ID, false, 2000, both, true); err != nil || p.Status != PgIdle || p.Progress != 25 {
		t.Fatalf("désactivation : %+v, %v", p, err)
	}
	settle()
	fc.set(func(f *fakeChunky) {
		if f.task != "" || f.paused == "" {
			t.Fatalf("tâche non mise en pause : %v", f.sent)
		}
		f.sent = nil
	})
	if _, err := s.SetPregen(ctx, sv.ID, true, 2000, both, true); err != nil {
		t.Fatal(err)
	}
	settle()
	if p := step(PgRunning); p.Progress != 25 || strings.Contains(strings.Join(fc.sent, "|"), "chunky start") {
		t.Fatalf("réactivation : %+v ; %v", p, fc.sent)
	}
	// arrêt brutal : Chunky a perdu sa tâche, elle est relancée et non déclarée finie
	fc.set(func(f *fakeChunky) { f.task, f.paused, f.started, f.sent = "", "", 99, nil })
	if p := step(PgRunning); p.WorldIndex != 0 || !strings.Contains(strings.Join(fc.sent, "|"), "chunky start") {
		t.Fatalf("après un arrêt brutal : %+v ; %v", p, fc.sent)
	}
	// fin du monde principal : le Nether suit, centré sur 0,0
	fc.set(func(f *fakeChunky) { f.task = "" })
	fc.sent = nil
	if p := step(PgRunning); p.WorldIndex != 1 || p.Progress != 50 {
		t.Fatalf("dimension suivante = %+v", p)
	}
	if !strings.Contains(strings.Join(fc.sent, "|"), "chunky world minecraft:the_nether|chunky center 0 0") {
		t.Fatalf("Nether : %v", fc.sent)
	}
	fc.set(func(f *fakeChunky) { f.task = "" })
	if p := step(PgDone); p.Progress != 100 {
		t.Fatalf("fin = %+v", p)
	}
	step(PgDone)
	if installs != 1 {
		t.Fatalf("%d installations", installs)
	}

	// nouveau rayon : tout recommence
	p, err := s.SetPregen(ctx, sv.ID, false, 4000, "minecraft:overworld", true)
	if err != nil || p.Status != PgIdle || p.Progress != 0 || p.Enabled {
		t.Fatalf("après changement = %+v, %v", p, err)
	}
	// nouveau monde : remise à zéro
	p.Status, p.Progress = PgDone, 100
	st.SavePregen(ctx, &p)
	s.resetPregen(ctx, sv.ID)
	if p := state(); p.Status != PgIdle || p.Progress != 0 {
		t.Fatalf("après reset = %+v", p)
	}
}
