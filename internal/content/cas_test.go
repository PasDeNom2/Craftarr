package content

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Des mods réécrivent leur jar : il doit être modifiable, et un cache abîmé doit se voir.
func TestLinkedJarWritable(t *testing.T) {
	c, st := newCAS(t)
	ctx := context.Background()
	sha, _, err := c.Put(ctx, strings.NewReader("contenu du jar"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.BlobByHash(ctx, "", "", sha)
	if err != nil {
		t.Fatal(err)
	}
	w := Want{SHA1: b.SHA1}
	os.Chmod(c.Path(sha), 0o444) // posé par une ancienne version
	os.Chtimes(c.Path(sha), stamp("ffffff"), stamp("ffffff"))
	dst := filepath.Join(t.TempDir(), "mods", "a.jar")
	if err := c.Link(sha, dst); err != nil {
		t.Fatal(err)
	}
	c.unlock()
	if fi, _ := os.Stat(dst); fi.Mode().Perm() != 0o644 {
		t.Fatal(fi.Mode())
	}
	if _, ok := c.Lookup(ctx, w); !ok {
		t.Fatal("ancien fichier intact refusé")
	}
	if fi, _ := os.Stat(c.Path(sha)); !fi.ModTime().Equal(stamp(sha)) {
		t.Fatal("date non posée")
	}
	os.WriteFile(dst, []byte("contenu modif."), 0o644) // écriture directe, à travers le lien
	if _, ok := c.Lookup(ctx, w); ok {
		t.Fatal("fichier abîmé accepté")
	}
	if _, err := os.Stat(c.Path(sha)); err == nil {
		t.Fatal("fichier abîmé gardé")
	}
}

// Un mod qui écrit dans son propre jar n'abîme que le sien : un fichier du cache n'est lié qu'à un seul serveur.
func TestLinkedOnce(t *testing.T) {
	c, _ := newCAS(t)
	ctx := context.Background()
	body := strings.Repeat("jar", 20<<10)
	sha, size, err := c.Put(ctx, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	at := func(srv string) string { return filepath.Join(dir, srv, "mods", "a.jar") }
	var wg sync.WaitGroup
	for _, srv := range []string{"1", "2", "3", "4"} {
		wg.Go(func() {
			if err := c.Link(sha, at(srv)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if fi, _ := os.Stat(c.Path(sha)); links(fi) != 2 {
		t.Errorf("%d liens", links(fi))
	}
	if saved, err := c.Saved(ctx); err != nil || saved != size {
		t.Errorf("place économisée : %d %v", saved, err)
	}
	for _, srv := range []string{"1", "2", "3", "4"} {
		os.WriteFile(at(srv), []byte("abîmé par "+srv), 0o644)
		for _, other := range []string{"1", "2", "3", "4"} {
			if b, _ := os.ReadFile(at(other)); other > srv && string(b) != body {
				t.Fatalf("serveur %s abîmé par le %s", other, srv)
			}
		}
	}
	os.WriteFile(c.Path(sha), []byte(body), 0o644)
	os.Remove(at("1"))
	os.Remove(at("2"))
	os.Remove(at("3"))
	os.Remove(at("4"))
	cfg := filepath.Join(dir, "1", "config", "a.toml")
	if err := c.Link(sha, cfg); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(cfg); links(fi) != 1 {
		t.Error("réglage lié au cache")
	}
}
