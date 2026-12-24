package content

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
