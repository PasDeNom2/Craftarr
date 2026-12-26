package install

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/hub"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
)

func jar(files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, c := range files {
		w, _ := z.Create(n)
		w.Write([]byte(c))
	}
	z.Close()
	return b.Bytes()
}

// labo : un service d'installation et un serveur Fabric sur le disque, sans Docker ni catalogue.
func labo(t *testing.T) (s *Service, srv *store.Server, mods string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr, err := servers.New(servers.Options{DataDir: t.TempDir(), Name: "t"}, st, nil, hub.New(), log)
	if err != nil {
		t.Fatal(err)
	}
	pool := content.NewPool()
	cas, err := content.NewCAS(filepath.Join(t.TempDir(), "cache"), st, pool)
	if err != nil {
		t.Fatal(err)
	}
	srv = &store.Server{Name: "Labo", Kind: "fabric", MCVersion: "1.21.1", RAMMB: 1024, Port: 25999}
	if err := st.CreateServer(ctx, srv); err != nil {
		t.Fatal(err)
	}
	mgr.Register(srv)
	return New(st, cas, pool, mgr, nil, make([]byte, 32), "", log), srv, filepath.Join(mgr.ServerDir(srv.ID), "mods")
}

// Un mod effacé dans l'explorateur de fichiers se rajoute depuis le catalogue, avec ses dépendances.
func TestAddDeletedMod(t *testing.T) {
	s, srv, dir := labo(t)
	ctx := context.Background()
	var tg content.Target
	for _, n := range []string{"sodium", "fabric-api"} {
		sha, size, err := s.cas.Put(ctx, bytes.NewReader(jar(map[string]string{"nom": n})))
		if err != nil {
			t.Fatal(err)
		}
		tg.Files = append(tg.Files, content.TargetFile{Path: "mods/" + n + ".jar", SHA256: sha, Size: size, Meta: content.Meta{Source: "modrinth", ProjectID: n, Name: n}})
	}
	add := func(want ...string) {
		t.Helper()
		got, err := s.place(ctx, srv.ID, &tg, "sodium")
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("ajoutés : %q %v, attendu %q", got, err, want)
		}
		for _, f := range tg.Files {
			if _, err := os.Stat(filepath.Join(dir, filepath.Base(f.Path))); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("sodium", "fabric-api")
	add() // rien à faire
	os.Remove(filepath.Join(dir, "sodium.jar"))
	add("sodium")
	if err := s.SetEnabled(ctx, srv.ID, "fabric-api.jar", false); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "fabric-api.jar.disabled"))
	add("fabric-api")
	if inst, _ := s.st.InstalledFiles(ctx, srv.ID); len(inst) != 2 {
		t.Errorf("fichiers retenus : %+v", inst)
	}
	if n := s.Title(ctx, "modrinth", "fabric-api"); n != "fabric-api" {
		t.Error(n)
	}
	if n := s.Title(ctx, "modrinth", "inconnu"); n != "modrinth:inconnu" {
		t.Error(n)
	}
}

// Un mod déposé à la main porte le nom écrit dans son jar.
func TestManualModName(t *testing.T) {
	s, srv, dir := labo(t)
	os.MkdirAll(dir, 0o755)
	for n, b := range map[string][]byte{
		"carte-1.2.jar":       jar(map[string]string{"fabric.mod.json": `{"id":"carte","name":"Ma carte","version":"1.2.0"}`}),
		"muet.jar":            jar(map[string]string{"x": ""}),
		"off-3.jar.disabled":  jar(map[string]string{"fabric.mod.json": `{"id":"off","name":"Éteint","version":"3"}`}),
		"pas-une-archive.jar": []byte("x"),
	} {
		os.WriteFile(filepath.Join(dir, n), b, 0o644)
	}
	names := func() (out []string) {
		_, mods, err := s.Mods(context.Background(), srv.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range mods {
			out = append(out, m.Name+" "+m.Version+"|"+m.File)
		}
		slices.Sort(out)
		return out
	}
	want := []string{"Ma carte 1.2.0|carte-1.2.jar", "muet |muet.jar", "pas-une-archive |pas-une-archive.jar", "Éteint 3|off-3.jar"}
	if got := names(); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if got := names(); !slices.Equal(got, want) { // retenus
		t.Errorf("%q", got)
	}
}
