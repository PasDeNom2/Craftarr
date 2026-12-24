package content

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/store"
)

func newCAS(t *testing.T) (*CAS, *store.Store) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := NewCAS(filepath.Join(t.TempDir(), "cache"), st, NewPool())
	if err != nil {
		t.Fatal(err)
	}
	return c, st
}

func sums(b []byte) (string, string) {
	a := sha1.Sum(b)
	c := sha512.Sum512(b)
	return hex.EncodeToString(a[:]), hex.EncodeToString(c[:])
}

// Serveur qui coupe la première réponse à mi-chemin puis honore les reprises Range.
func flakyServer(body []byte, hits *int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(hits, 1)
		start := 0
		if rg := r.Header.Get("Range"); rg != "" {
			start, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", "bytes "+strconv.Itoa(start)+"-"+strconv.Itoa(len(body)-1)+"/"+strconv.Itoa(len(body)))
			w.WriteHeader(http.StatusPartialContent)
		}
		if n == 1 { // coupure : la moitié seulement, puis connexion fermée
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:len(body)/2])
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, _ := hj.Hijack()
				conn.Close()
			}
			return
		}
		w.Write(body[start:])
	}))
}

func TestFetchResumesAndVerifies(t *testing.T) {
	c, _ := newCAS(t)
	body := bytes.Repeat([]byte("craftarr-"), 50000)
	var hits int32
	srv := flakyServer(body, &hits)
	defer srv.Close()
	s1, s512 := sums(body)
	var got int64
	sha, err := c.Fetch(context.Background(), Want{URL: srv.URL + "/a.jar", SHA1: s1, SHA512: s512, Size: int64(len(body))}, func(n int64) { got += n })
	if err != nil {
		t.Fatal(err)
	}
	if hits < 2 {
		t.Fatalf("attendu une reprise, %d requête(s)", hits)
	}
	b, _ := os.ReadFile(c.Path(sha))
	if !bytes.Equal(b, body) {
		t.Fatal("contenu différent")
	}
	// deuxième demande : servie par le cache, sans requête
	before := atomic.LoadInt32(&hits)
	if _, err := c.Fetch(context.Background(), Want{URL: srv.URL + "/a.jar", SHA1: s1}, nil); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&hits) != before {
		t.Fatal("le cache n'a pas servi le fichier")
	}
}

func TestFetchRejectsBadHash(t *testing.T) {
	c, _ := newCAS(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("contenu piégé")) }))
	defer srv.Close()
	s1, _ := sums([]byte("autre chose"))
	_, err := c.Fetch(context.Background(), Want{URL: srv.URL, SHA1: s1}, nil)
	if !errors.Is(err, ErrHash) {
		t.Fatalf("attendu ErrHash, obtenu %v", err)
	}
	if _, err := c.Fetch(context.Background(), Want{URL: srv.URL}, nil); err == nil {
		t.Fatal("un fichier sans empreinte a été accepté")
	}
}

func makeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()
	return p
}

func TestExtractRefusesTraversal(t *testing.T) {
	c, _ := newCAS(t)
	for _, bad := range []string{"overrides/../../etc/passwd", "overrides/C:/x", "overrides//abs"} {
		z := makeZip(t, map[string]string{bad: "x"})
		if _, err := ExtractToCAS(context.Background(), c, z, []string{"overrides/"}, nil); !errors.Is(err, ErrUnsafeArchive) {
			t.Fatalf("%q : attendu un refus, obtenu %v", bad, err)
		}
	}
	z := makeZip(t, map[string]string{"overrides/config/a.toml": "a=1", "overrides/mods/x.jar": "jar", "autre/b": "b"})
	es, err := ExtractToCAS(context.Background(), c, z, []string{"overrides/"}, nil)
	if err != nil || len(es) != 2 {
		t.Fatalf("%v %v", es, err)
	}
}

func TestDiffAndApply(t *testing.T) {
	ctx := context.Background()
	c, _ := newCAS(t)
	dir := t.TempDir()
	put := func(s string) string {
		sha, _, err := c.Put(ctx, strings.NewReader(s))
		if err != nil {
			t.Fatal(err)
		}
		return sha
	}
	v1 := &Target{Files: []TargetFile{
		{Path: "mods/a-1.jar", SHA256: put("a1"), Meta: Meta{Name: "A", Version: "1"}},
		{Path: "mods/b-1.jar", SHA256: put("b1"), Meta: Meta{Name: "B", Version: "1"}},
		{Path: "config/a.toml", SHA256: put("x=1"), Config: true},
		{Path: "config/b.toml", SHA256: put("y=1"), Config: true},
	}}
	p := Diff(dir, nil, v1)
	if p.Add != 4 {
		t.Fatalf("installation : %+v", p)
	}
	recs, err := c.Apply(ctx, dir, filepath.Join(dir, ".craftarr", "rollback"), p)
	if err != nil || len(recs) != 4 {
		t.Fatal(recs, err)
	}
	// l'utilisateur modifie une config et ajoute un mod à la main
	os.WriteFile(filepath.Join(dir, "config", "a.toml"), []byte("x=42"), 0o644)
	os.WriteFile(filepath.Join(dir, "mods", "perso.jar"), []byte("perso"), 0o644)

	v2 := &Target{Files: []TargetFile{
		{Path: "mods/a-2.jar", SHA256: put("a2"), Meta: Meta{Name: "A", Version: "2"}}, // A mis à jour (nouveau nom)
		{Path: "mods/c-1.jar", SHA256: put("c1"), Meta: Meta{Name: "C", Version: "1"}}, // ajouté ; B retiré
		{Path: "config/a.toml", SHA256: put("x=2"), Config: true},                      // modifiée : conservée
		{Path: "config/b.toml", SHA256: put("y=2"), Config: true},                      // intacte : remplacée
	}}
	p = Diff(dir, recs, v2)
	if p.Add != 2 || p.Remove != 2 || p.Replace != 1 || len(p.Kept) != 1 || p.Kept[0] != "config/a.toml" {
		t.Fatalf("plan : add %d remove %d replace %d kept %v", p.Add, p.Remove, p.Replace, p.Kept)
	}
	if _, err := c.Apply(ctx, dir, filepath.Join(dir, ".craftarr", "rollback"), p); err != nil {
		t.Fatal(err)
	}
	read := func(rel string) string { b, _ := os.ReadFile(filepath.Join(dir, rel)); return string(b) }
	if read("config/a.toml") != "x=42" || read("config/b.toml") != "y=2" || read("mods/perso.jar") != "perso" || read("mods/c-1.jar") != "c1" {
		t.Fatal("résultat inattendu")
	}
	if _, err := os.Stat(filepath.Join(dir, "mods", "b-1.jar")); !os.IsNotExist(err) {
		t.Fatal("B aurait dû être retiré")
	}
}

func TestApplyRollsBack(t *testing.T) {
	ctx := context.Background()
	c, _ := newCAS(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "mods"), 0o755)
	os.WriteFile(filepath.Join(dir, "mods", "old.jar"), []byte("old"), 0o644)
	sha, _, _ := c.Put(ctx, strings.NewReader("new"))
	p := &Plan{
		Target: Target{Files: []TargetFile{{Path: "mods/new.jar", SHA256: sha}, {Path: "mods/missing.jar", SHA256: strings.Repeat("0", 64)}}},
		Del:    []string{"mods/old.jar"},
		Write:  []string{"mods/new.jar", "mods/missing.jar"},
	}
	if err := p.Begin(dir, filepath.Join(dir, ".rb"), nil, store.Server{}); err != nil {
		t.Fatal(err)
	}
	_, err := c.Apply(ctx, dir, filepath.Join(dir, ".rb"), p)
	if _, e := Recover(filepath.Join(dir, ".rb")); e != nil {
		t.Fatal(e)
	}
	if err == nil {
		t.Fatal("attendu un échec")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "mods", "old.jar")); string(b) != "old" {
		t.Fatal("old.jar non restauré")
	}
	if _, err := os.Stat(filepath.Join(dir, "mods", "new.jar")); !os.IsNotExist(err) {
		t.Fatal("new.jar aurait dû être retiré")
	}
}

func TestServerPackSkip(t *testing.T) {
	for p, skip := range map[string]bool{"startserver.sh": true, "forge-1.20.1-installer.jar": true, "libraries/x.jar": true, "eula.txt": true,
		"mods/a.jar": false, "config/x.toml": false, "kubejs/server_scripts/a.js": false, "world/level.dat": true, "defaultconfigs/a": false} {
		if serverPackSkip(p) != skip {
			t.Errorf("%s : attendu %v", p, skip)
		}
	}
}
