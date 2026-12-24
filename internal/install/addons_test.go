package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/store"
)

func TestSetYAML(t *testing.T) {
	in := "# tête\nbedrock:\n  # adresse\n  address: 0.0.0.0\n  port: 19133 # port UDP\nremote:\n  address: auto\n  auth-type: online\nother: 1\n"
	got := setYAML(setYAML(in, "bedrock", "port", "19132"), "remote", "auth-type", "floodgate")
	want := strings.NewReplacer("19133", "19132", "auth-type: online", "auth-type: floodgate").Replace(in)
	if got != want {
		t.Fatalf("%q", got)
	}
	if got := setYAML("", "a", "b", "1"); got != "a:\n  b: 1\n" {
		t.Fatalf("%q", got)
	}
	if got := setYAML("a: {}\nc: 2\n", "a", "b", "1"); got != "a: \n  b: 1\nc: 2\n" {
		t.Fatalf("%q", got)
	}
	if got := setYAML("a:\n    x: 1\n    y:\n      b: 9\n", "a", "b", "1"); got != "a:\n    b: 1\n    x: 1\n    y:\n      b: 9\n" {
		t.Fatalf("%q", got)
	}
}

func TestConfigureAddon(t *testing.T) {
	dir := t.TempDir()
	if err := configureAddon(dir, "paper", AddonMap, 8101, AddonSpec{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "plugins/BlueMap/core.conf")); string(b) != "accept-download: true\n" {
		t.Fatalf("%q", b)
	}
	p := filepath.Join(dir, "config/voicechat/voicechat-server.properties")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("# port\nport=24454\nmax_voice_distance=48.0\n"), 0o644)
	if err := configureAddon(dir, "fabric", AddonVoice, 24460, AddonSpec{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "# port\nport=24460\nmax_voice_distance=48.0\n" {
		t.Fatalf("%q", b)
	}
}

func TestSparkBuiltin(t *testing.T) {
	for v, want := range map[string]bool{"": true, "1.21.4": true, "1.20.6": false, "26.1": true} {
		if got := sparkBuiltin(&store.Server{Kind: "paper", MCVersion: v}); got != want {
			t.Errorf("%q : %v", v, got)
		}
	}
	if sparkBuiltin(&store.Server{Kind: "fabric", MCVersion: "1.21.4"}) {
		t.Error("fabric n'embarque pas spark")
	}
}

func TestSetHosts(t *testing.T) {
	const cfg = "bedrock:\n  port: 19132\n  signaling:\n    mode: builtin\n    advertise-addresses:%s\n    stun-discovery: true\n"
	want := strings.Replace(cfg, "%s", ` ["192.168.1.5", "jeu.exemple.fr"]`, 1)
	for _, old := range []string{" []", "\n      - a.b\n      - c.d"} {
		if got := setHosts(strings.Replace(cfg, "%s", old, 1), "192.168.1.5, jeu.exemple.fr"); got != want {
			t.Errorf("%q", got)
		}
	}
	if got := setHosts("bedrock:\n  port: 1\n", "10.0.0.2"); got != "bedrock:\n  signaling:\n    advertise-addresses: [\"10.0.0.2\"]\n  port: 1\n" {
		t.Errorf("%q", got)
	}
	for s, ok := range map[string]bool{"": true, "10.0.0.2": true, "a.fr:19132, [::1]": true, "a b": false, "a\"]": false, "a,,b": false} {
		if ValidHosts(s) != ok {
			t.Error(s)
		}
	}
}
