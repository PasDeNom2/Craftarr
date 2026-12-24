package servers

import (
	"slices"
	"strconv"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/store"
)

func TestRing(t *testing.T) {
	r := newRing(3)
	if first, l := r.since(0); len(l) != 0 || first != 1 {
		t.Fatalf("vide : %d %v", first, l)
	}
	for i := 1; i <= 5; i++ {
		r.add("l" + strconv.Itoa(i))
	}
	first, l := r.since(0) // seules les 3 dernières restent
	if first != 3 || len(l) != 3 || l[0] != "l3" || l[2] != "l5" {
		t.Fatalf("since(0) = %d %v", first, l)
	}
	first, l = r.since(4)
	if first != 5 || len(l) != 1 || l[0] != "l5" {
		t.Fatalf("since(4) = %d %v", first, l)
	}
	if _, l = r.since(5); len(l) != 0 {
		t.Fatalf("since(5) = %v", l)
	}
	if _, l = r.since(99); len(l) != 0 { // numéro venu d'une autre époque
		t.Fatalf("since(99) = %v", l)
	}
}

func TestRequiredJava(t *testing.T) {
	for v, want := range map[string]int{
		"1.12.2": 8, "1.16.5": 8, "1.17.1": 16, "1.18.2": 17, "1.20.4": 17, "1.20.5": 21,
		"1.21.4": 21, "26.1": 25, "26.1.2": 25, "": 25, "LATEST": 25,
	} {
		if got := RequiredJava(v); got != want {
			t.Errorf("RequiredJava(%q) = %d, attendu %d", v, got, want)
		}
	}
	if Image(21, "") != "itzg/minecraft-server:java21" || Image(17, "2025.6.2") != "itzg/minecraft-server:2025.6.2-java17" {
		t.Error("tag d'image")
	}
}

func TestDoneLineAndANSI(t *testing.T) {
	l := cleanLine("\x1b[32m[12:00:01] [Server thread/INFO]: Done (12.345s)! For help, type \"help\"\x1b[0m")
	if !doneLine.MatchString(l) || l[0] != '[' {
		t.Fatalf("ligne « Done » non reconnue : %q", l)
	}
}

func TestHostServerDir(t *testing.T) {
	m := &Manager{opt: Options{HostDataDir: "/srv/craftarr/data"}}
	if got := m.hostServerDir("ab"); got != "/srv/craftarr/data/servers/ab/server" {
		t.Error(got)
	}
	m.opt.HostDataDir = `C:\Users\a\v2\data\`
	if got := m.hostServerDir("ab"); got != `C:\Users\a\v2\data\servers\ab\server` {
		t.Error(got)
	}
}

func TestPlayers(t *testing.T) {
	p := parseList("There are 2 of a max of 20 players online: Steve, Alex")
	if p == nil || p.Online != 2 || p.Max != 20 || len(p.Names) != 2 || p.Names[1] != "Alex" {
		t.Fatalf("list : %+v", p)
	}
	if p := parseList("§6There are §c0§6 out of maximum §c10§6 players online."); p == nil || p.Online != 0 || p.Max != 10 {
		t.Fatalf("list paper : %+v", p)
	}
	if m := joinLine.FindStringSubmatch("[12:00:01] [Server thread/INFO]: Steve joined the game"); m == nil || m[1] != "Steve" || m[2] != "joined" {
		t.Fatalf("join : %v", m)
	}
	if m := joinLine.FindStringSubmatch("[12:00:01] [Server thread/INFO]: .Steve joined the game"); m == nil || m[1] != ".Steve" {
		t.Fatal("joueur Bedrock non reconnu")
	}
	if m := joinLine.FindStringSubmatch("[18:37:05] [Server thread/INFO]: System chat: Steve joined the game"); m == nil || m[1] != "Steve" {
		t.Fatalf("join, Paper 26 : %v", m)
	}
	for _, l := range []string{"<Bob> Steve joined the game", "System chat: [Bob] Steve joined the game", "System chat: <Bob> Steve left the game"} {
		if joinLine.MatchString("[12:00:01] [Server thread/INFO]: " + l) {
			t.Fatalf("une ligne de chat ne doit pas compter : %s", l)
		}
	}
	a, b := &Players{Online: 2, Max: 20, Names: []string{"A", "B"}}, &Players{Online: 2, Max: 20, Names: []string{"B", "A"}}
	if !samePlayers(a, b) || samePlayers(a, nil) || samePlayers(a, &Players{Online: 2, Max: 20, Names: []string{"A", "C"}}) {
		t.Fatal("comparaison des listes de joueurs")
	}
}

func TestSettings(t *testing.T) {
	v, err := ValidateSettings(map[string]string{"max-players": " 020 ", "pvp": "false", "motd": "&6Salut"})
	if err != nil || v["max-players"] != "20" {
		t.Fatalf("%v %v", v, err)
	}
	for _, bad := range []map[string]string{{"max-players": "0"}, {"pvp": "oui"}, {"difficulty": "extreme"}, {"motd": "a\nb"}, {"rcon.password": "x"}} {
		if _, err := ValidateSettings(bad); err == nil {
			t.Fatalf("accepté : %v", bad)
		}
	}
	s := &store.Server{Name: "Survie", Settings: v}
	env := settingsEnv(s)
	if !slices.Contains(env, "MOTD=§6Salut") || !slices.Contains(env, "MAX_PLAYERS=20") || !slices.Contains(env, "PVP=false") {
		t.Fatalf("env : %v", env)
	}
	if e := settingsEnv(&store.Server{Name: "Survie"}); len(e) != 1 || e[0] != "MOTD=Survie" {
		t.Fatalf("MOTD par défaut : %v", e)
	}
	if configHash(env, "a") == configHash(env, "b") || configHash(env, "a") != configHash(slices.Clone(env), "a") {
		t.Fatal("empreinte")
	}
}

func TestFailedLine(t *testing.T) {
	if !failedLine.MatchString("[15:32:57] [main/ERROR]: Failed to start the minecraft server") || !failedLine.MatchString("[14:13:03] [main/ERROR] [minecraft/Main]: Failed to start the minecraft server") {
		t.Error("échec non reconnu")
	}
	if failedLine.MatchString("[15:32:57] [Server thread/INFO]: <Bob> Failed to start the minecraft server") {
		t.Error("une ligne de chat ne doit pas compter")
	}
}
