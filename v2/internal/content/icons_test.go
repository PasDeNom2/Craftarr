package content

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const png1 = "\x89PNG\x0D\x0A\x1A\x0Afausse image"

type fakeIcons struct {
	calls atomic.Int32
	urls  map[string]string
}

func (f *fakeIcons) IconURLs(_ context.Context, ids []string) (map[string]string, error) {
	f.calls.Add(1)
	return f.urls, nil
}

func TestIcons(t *testing.T) {
	var hits atomic.Int32
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch {
		case down.Load():
			w.WriteHeader(500)
		case r.URL.Path == "/svg":
			w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
		case r.URL.Path == "/loin":
			http.Redirect(w, r, "http://192.0.2.1/x.png", http.StatusFound)
		default:
			w.Write([]byte(png1))
		}
	}))
	defer srv.Close()
	src := &fakeIcons{urls: map[string]string{"a": srv.URL + "/a", "b": srv.URL + "/b", "s": srv.URL + "/svg", "r": srv.URL + "/loin", "x": "http://169.254.169.254/x.png"}}
	dir := t.TempDir()
	ic := NewIcons(dir, map[string]IconSource{"modrinth": src})
	host, _ := url.Parse(srv.URL)
	ic.allowed = func(u *url.URL) bool { return u.Host == host.Host }
	ctx := context.Background()

	// une liste entière : une seule question au catalogue
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if b, typ, err := ic.Get(ctx, "modrinth", id); err != nil || typ != "image/png" || string(b) != png1 {
				t.Errorf("%s : %q %v", id, typ, err)
			}
		}()
	}
	wg.Wait()
	if src.calls.Load() != 1 {
		t.Fatalf("%d questions au catalogue", src.calls.Load())
	}
	// ensuite, le disque suffit ; et une icône périmée sert encore si le catalogue est en panne
	n := hits.Load()
	ic.Get(ctx, "modrinth", "a")
	if hits.Load() != n {
		t.Fatal("icône retéléchargée")
	}
	down.Store(true)
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		os.Chtimes(filepath.Join(dir, e.Name()), time.Now(), time.Now().Add(-2*iconTTL))
	}
	if _, _, err := ic.Get(ctx, "modrinth", "a"); err != nil {
		t.Fatal(err)
	}
	down.Store(false)
	// SVG, hôte interdit, projet inconnu, catalogue inconnu
	for _, k := range [][2]string{{"modrinth", "s"}, {"modrinth", "x"}, {"modrinth", "inconnu"}, {"src_1", "a"}} {
		if _, _, err := ic.Get(ctx, k[0], k[1]); !errors.Is(err, ErrNoIcon) {
			t.Errorf("%v : %v", k, err)
		}
	}
	if _, _, err := ic.Get(ctx, "modrinth", "r"); err == nil {
		t.Error("redirection hors catalogue suivie")
	}
}

func TestJarIcon(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"fabric":  {"fabric.mod.json": `{"id":"a","icon":"assets/a/icon.png"}`, "assets/a/icon.png": png1},
		"tailles": {"fabric.mod.json": `{"id":"a","icon":{"16":"p.png","128":"./g.png"}}`, "g.png": png1},
		"quilt":   {"quilt.mod.json": `{"quilt_loader":{"id":"a","metadata":{"icon":"i.png"}}}`, "i.png": png1},
		"forge":   {"META-INF/mods.toml": "[[mods]]\nmodId=\"a\"\nlogoFile=\"l.png\" # logo\n", "l.png": png1},
	} {
		p := filepath.Join(t.TempDir(), "m.jar")
		os.WriteFile(p, zipBytes(files), 0o644)
		if _, typ, err := JarIcon(p); err != nil || typ != "image/png" {
			t.Errorf("%s : %q %v", name, typ, err)
		}
	}
	p := filepath.Join(t.TempDir(), "m.jar")
	os.WriteFile(p, zipBytes(map[string]string{"plugin.yml": "name: A"}), 0o644)
	if _, _, err := JarIcon(p); !errors.Is(err, ErrNoIcon) {
		t.Error(err)
	}
}
