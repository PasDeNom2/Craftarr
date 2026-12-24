package servers

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/store"
)

func TestNeoforgeMC(t *testing.T) {
	for n, want := range map[string]string{"20.2.86": "1.20.2", "20.2.3-beta": "", "21.0.167": "1.21", "21.1.77": "1.21.1", "26.3.0.41": "26.3",
		"26.1.2.5": "26.1.2", "26.4.1.5-beta": "", "0.25w14craftmine.3-beta": "", "26.1.0.0-alpha.1+snapshot-1": "", "x": ""} {
		if got := neoforgeMC(n); got != want {
			t.Errorf("%s : %q, attendu %q", n, got, want)
		}
	}
}

func TestResolve(t *testing.T) {
	v := NewVersions()
	v.list, v.fetched = []Version{{ID: "26.5"}, {ID: "26.4.1"}, {ID: "1.21.1"}, {ID: "1.7.10"}, {ID: "1.7.9"}}, time.Now()
	v.loaders = map[string]loaderList{"forge": {map[string]bool{"26.4.1": true, "1.21.1": true, "1.7.9": true}, time.Now()}}
	ctx := context.Background()
	for _, c := range []struct{ kind, mc, want string }{{"forge", "", "26.4.1"}, {"forge", "1.21.1", "1.21.1"}, {"paper", "", ""}, {"paper", "26.5", "26.5"}} {
		if got, err := v.Resolve(ctx, c.kind, c.mc); err != nil || got != c.want {
			t.Errorf("%v : %q %v", c, got, err)
		}
	}
	for _, mc := range []string{"26.5", "1.7.9"} {
		if _, err := v.Resolve(ctx, "forge", mc); !errors.Is(err, ErrNoLoaderVersion) {
			t.Errorf("forge %s accepté : %v", mc, err)
		}
	}
	for _, l := range []string{"[init] Starting the Minecraft server...", "[init] Using Forge supplied run.sh script..."} {
		if !launchLine.MatchString(l) {
			t.Errorf("lancement non reconnu : %s", l)
		}
	}
	if serverType(&store.Server{Kind: "neoforge"}) != "NEOFORGE" || tickCommands(&store.Server{Kind: "forge"})[0] != "forge tps" {
		t.Error("type forge ou neoforge mal reconnu")
	}
}
