package servers

import (
	"slices"
	"strings"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/store"
)

func TestParseTick(t *testing.T) {
	for _, c := range []struct {
		out       string
		tps, mspt float64 // -1 : inconnu
	}{
		{"§6TPS from last 1m, 5m, 15m: §a*20.0, §a20.0, §a20.0", 20, -1},
		{"Server tick times (avg/min/max) from last 5s, 10s, 1m:\n◴ 3.4/2.1/9.9, 3.5/2.0/9.9, 3.6/1.9/12.0", -1, 3.4},
		{"Dim minecraft:overworld (minecraft:overworld): Mean tick time: 1.1 ms. Mean TPS: 20.000\nOverall: Mean tick time: 61.500 ms. Mean TPS: 16.260", 16.26, 61.5},
		{"Overall: 20.000 TPS (2.345 ms/tick)", 20, 2.345},
		{"The game is running normallyTarget tick rate: 20.0 per second.\nAverage time per tick: 100.0ms (Target: 50.0ms)", 10, 100},
		{"Unknown or incomplete command", -1, -1},
	} {
		tps, mspt := parseTick(c.out)
		get := func(p *float64) float64 {
			if p == nil {
				return -1
			}
			return *p
		}
		if get(tps) != c.tps || get(mspt) != c.mspt {
			t.Errorf("%q : %v %v", c.out, get(tps), get(mspt))
		}
	}
}

func TestMotdCodes(t *testing.T) {
	env := settingsEnv(&store.Server{Settings: map[string]string{"motd": "&aMine & Craft &lici &z"}})
	if !slices.Contains(env, "MOTD=§aMine & Craft §lici &z") {
		t.Fatal(env)
	}
}

func TestModulesChangeConfig(t *testing.T) {
	m := &Manager{key: make([]byte, 32)}
	s := store.Server{ID: "x", Kind: "paper", MCVersion: "1.21.4", RAMMB: 2048, Port: 25565}
	base := m.wantCfg(&s)
	s.Port = 25570
	if m.wantCfg(&s) == base {
		t.Fatal("changer le port doit recréer le conteneur")
	}
	s.Port = 25565
	s.Extras.BedrockPort = 19140
	if p := portBindings(&s); p["19140/udp"][0].HostPort != "19140" || p["19140/tcp"][0].HostPort != "19140" || m.wantCfg(&s) == base {
		t.Fatal(p)
	}
	s.Extras = store.Extras{SleepMode: "pause", SleepMinutes: 10}
	if env := strings.Join(m.containerEnv(&s), " "); !strings.Contains(env, "ENABLE_AUTOPAUSE=TRUE") || !strings.Contains(env, "AUTOPAUSE_TIMEOUT_EST=600") {
		t.Fatal(env)
	}
}

func TestSleepLines(t *testing.T) {
	if !autostopLine.MatchString("[Autostop loop] No client connected since startup - stopping server") || autostopLine.MatchString("[Autostop loop] All clients disconnected - stopping in 600 seconds") {
		t.Fatal("arrêt de mise en veille mal reconnu")
	}
}

func TestOwnerEnv(t *testing.T) {
	if e := ownerEnv(1000, 1000); len(e) != 0 { // conteneurs existants inchangés
		t.Fatal(e)
	}
	if e := ownerEnv(-1, -1); len(e) != 0 {
		t.Fatal(e)
	}
	if e := ownerEnv(1234, 1001); !slices.Equal(e, []string{"UID=1234", "GID=1001"}) {
		t.Fatal(e)
	}
}
