package content

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Un mod désactivé par l'utilisateur le reste après une mise à jour, même si le fichier change de nom.
func TestDisabledStaysDisabled(t *testing.T) {
	ctx := context.Background()
	c, _ := newCAS(t)
	dir := t.TempDir()
	back := filepath.Join(dir, ".craftarr", "rollback")
	put := func(s string) string { h, _, _ := c.Put(ctx, strings.NewReader(s)); return h }
	v1 := &Target{Files: []TargetFile{
		{Path: "mods/x-1.jar", SHA256: put("x1"), Meta: Meta{Source: "modrinth", ProjectID: "X", Name: "X"}},
		{Path: "mods/y.jar", SHA256: put("y"), Meta: Meta{Source: "modrinth", ProjectID: "Y", Name: "Y"}}}}
	recs, err := c.Apply(ctx, dir, back, Diff(dir, nil, v1))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "mods/x-1.jar"), filepath.Join(dir, "mods/x-1.jar.disabled")); err != nil {
		t.Fatal(err)
	}
	for i := range recs {
		if recs[i].Path == "mods/x-1.jar" {
			recs[i].Path += ".disabled"
		}
	}
	v2 := &Target{Files: []TargetFile{{Path: "mods/x-2.jar", SHA256: put("x2"), Meta: Meta{Source: "modrinth", ProjectID: "X", Name: "X"}}, v1.Files[1]}}
	if _, err := c.Apply(ctx, dir, back, Diff(dir, recs, v2)); err != nil {
		t.Fatal(err)
	}
	var got []string
	es, _ := os.ReadDir(filepath.Join(dir, "mods"))
	for _, e := range es {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != "x-2.jar.disabled y.jar" {
		t.Fatalf("mods : %v", got)
	}
}

// Deux tâches qui demandent le même fichier ne le téléchargent qu'une fois, sans se gêner.
func TestConcurrentFetch(t *testing.T) {
	c, _ := newCAS(t)
	body := bytes.Repeat([]byte("craftarr-"), 50000)
	s1, s512 := sums(body)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		for i := range 10 {
			w.Write(body[i*45000 : (i+1)*45000])
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}))
	defer srv.Close()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := c.Fetch(context.Background(), Want{URL: srv.URL + "/a.jar", SHA1: s1, SHA512: s512, Size: int64(len(body))}, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if hits.Load() != 1 {
		t.Fatalf("%d téléchargements", hits.Load())
	}
}
