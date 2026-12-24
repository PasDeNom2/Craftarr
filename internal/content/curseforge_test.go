package content

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func zipBytes(files map[string]string) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for n, body := range files {
		w, _ := zw.Create(n)
		w.Write([]byte(body))
	}
	zw.Close()
	return b.Bytes()
}

// Faux CurseForge : un pack (manifest + overrides), deux mods dont un à distribution interdite selon blocked.
func fakeCF(t *testing.T, withServerPack, blocked bool) (*httptest.Server, *[]string) {
	var keys []string
	pack := zipBytes(map[string]string{
		"manifest.json":           `{"minecraft":{"version":"1.20.1","modLoaders":[{"id":"forge-47.2.0","primary":true}]},"name":"P","version":"1.0","overrides":"overrides","files":[{"projectID":10,"fileID":100,"required":true},{"projectID":11,"fileID":110,"required":true}]}`,
		"overrides/config/a.toml": "a=1",
	})
	serverPack := zipBytes(map[string]string{
		"Server-1.0/mods/x.jar":        "x",
		"Server-1.0/config/a.toml":     "a=1",
		"Server-1.0/startserver.sh":    "#!/bin/sh",
		"Server-1.0/libraries/lib.jar": "lib",
	})
	mods := map[string][]byte{"x.jar": []byte("jar-x"), "y.jar": []byte("jar-y")}
	var srv *httptest.Server
	file := func(id, mod int, name string, body []byte, url bool) map[string]any {
		s1, _ := sums(body)
		f := map[string]any{"id": id, "modId": mod, "displayName": name, "fileName": name, "releaseType": 1, "fileDate": "2025-01-01T00:00:00Z",
			"fileLength": len(body), "hashes": []map[string]any{{"value": s1, "algo": 1}}, "gameVersions": []string{"1.20.1", "Forge"}}
		if url {
			f["downloadUrl"] = srv.URL + "/dl/" + name
		}
		return f
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("x-api-key"))
		enc := json.NewEncoder(w)
		switch {
		case r.URL.Path == "/v1/mods/1/files/5":
			f := file(5, 1, "pack.zip", pack, true)
			if withServerPack {
				f["serverPackFileId"] = 6
			}
			enc.Encode(map[string]any{"data": f})
		case r.URL.Path == "/v1/mods/1/files/6":
			enc.Encode(map[string]any{"data": file(6, 1, "server.zip", serverPack, true)})
		case r.URL.Path == "/v1/mods/1":
			enc.Encode(map[string]any{"data": map[string]any{"id": 1, "name": "Mon pack"}})
		case r.URL.Path == "/v1/mods/files" && r.Method == http.MethodPost:
			enc.Encode(map[string]any{"data": []any{file(100, 10, "x.jar", mods["x.jar"], true), file(110, 11, "y.jar", mods["y.jar"], !blocked)}})
		case r.URL.Path == "/v1/mods" && r.Method == http.MethodPost:
			enc.Encode(map[string]any{"data": []any{map[string]any{"id": 10, "name": "Mod X"}, map[string]any{"id": 11, "name": "Mod Y"}}})
		case strings.HasPrefix(r.URL.Path, "/dl/"):
			switch n := strings.TrimPrefix(r.URL.Path, "/dl/"); n {
			case "pack.zip":
				w.Write(pack)
			case "server.zip":
				w.Write(serverPack)
			default:
				w.Write(mods[n])
			}
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, &keys
}

func TestCurseForgeManifest(t *testing.T) {
	ctx := context.Background()
	c, _ := newCAS(t)
	srv, keys := fakeCF(t, false, false)
	defer srv.Close()
	cf := NewCurseForge(c.pool, func(context.Context) string { return "k" })
	cf.Base = srv.URL
	tg, err := cf.ResolvePack(ctx, c, "1", "5")
	if err != nil {
		t.Fatal(err)
	}
	if tg.MC != "1.20.1" || tg.Loader != "forge" || tg.LoaderVersion != "47.2.0" || len(tg.Files) != 3 {
		t.Fatalf("%+v", tg)
	}
	if err := c.Prefetch(ctx, tg, func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range tg.Files {
		got[f.Path] = f.Meta.Name
	}
	if got["mods/x.jar"] != "Mod X" || got["config/a.toml"] == "x" {
		t.Fatalf("%v", got)
	}
	if (*keys)[0] != "k" {
		t.Fatal("clé non envoyée")
	}
}

func TestCurseForgeServerPackAndManual(t *testing.T) {
	ctx := context.Background()
	c, _ := newCAS(t)
	srv, _ := fakeCF(t, true, false)
	defer srv.Close()
	cf := NewCurseForge(c.pool, func(context.Context) string { return "k" })
	cf.Base = srv.URL
	tg, err := cf.ResolvePack(ctx, c, "1", "5")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range tg.Files {
		paths = append(paths, f.Path)
	}
	if fmt.Sprint(paths) != "[config/a.toml mods/x.jar]" && fmt.Sprint(paths) != "[mods/x.jar config/a.toml]" {
		t.Fatalf("server pack : %v", paths)
	}

	srv2, _ := fakeCF(t, false, true)
	defer srv2.Close()
	cf.Base = srv2.URL
	_, err = cf.ResolvePack(ctx, c, "1", "5")
	var me *ErrManual
	if !errors.As(err, &me) || len(me.Files) != 1 || me.Files[0] != "y.jar" {
		t.Fatalf("attendu ErrManual(y.jar), obtenu %v", err)
	}

	// même mod et même version dans un autre fichier ; ou réservé au client : rien à demander
	cf.Twin = func(_ context.Context, name, _ string, _ []string, file, mc, loader string) (*TargetFile, bool) {
		if name != "Mod Y" || file != "y.jar" || mc != "1.20.1" || loader != "forge" {
			t.Errorf("jumeau : %s %s %s %s", name, file, mc, loader)
		}
		return &TargetFile{Path: "mods/y-modrinth.jar"}, false
	}
	if tg, err = cf.ResolvePack(ctx, c, "1", "5"); err != nil || len(tg.Files) != 3 {
		t.Fatalf("jumeau : %+v, %v", tg, err)
	}
	cf.Twin = func(context.Context, string, string, []string, string, string, string) (*TargetFile, bool) {
		return nil, true
	}
	if tg, err = cf.ResolvePack(ctx, c, "1", "5"); err != nil || len(tg.Files) != 2 {
		t.Fatalf("client seulement : %+v, %v", tg, err)
	}
	cf.Twin = nil
	// le même fichier, publié par son auteur sur Modrinth : pris là
	if len(me.Items) != 1 || me.Items[0].File != "y.jar" || me.Items[0].Name != "Mod Y" || me.Items[0].SHA1 == "" {
		t.Fatalf("fichier à demander : %+v", me.Items)
	}
	sum := me.Items[0].SHA1
	cf.Mirror = func(_ context.Context, s []string) map[string]string {
		if len(s) != 1 || s[0] != sum {
			t.Errorf("empreintes demandées : %v", s)
		}
		return map[string]string{sum: srv2.URL + "/dl/y.jar"}
	}
	if tg, err = cf.ResolvePack(ctx, c, "1", "5"); err != nil || len(tg.Files) != 3 {
		t.Fatalf("miroir : %+v, %v", tg, err)
	}
	// déposé à la main : reconnu à son empreinte, sans rien redemander
	cf.Mirror = func(context.Context, []string) map[string]string { return nil }
	if _, _, err := c.Put(ctx, strings.NewReader("autre version")); err != nil {
		t.Fatal(err)
	}
	if _, err = cf.ResolvePack(ctx, c, "1", "5"); !errors.As(err, &me) {
		t.Fatalf("mauvais fichier accepté : %v", err)
	}
	if _, _, err := c.Put(ctx, strings.NewReader("jar-y")); err != nil {
		t.Fatal(err)
	}
	if tg, err = cf.ResolvePack(ctx, c, "1", "5"); err != nil || len(tg.Files) != 3 {
		t.Fatalf("dépôt : %+v, %v", tg, err)
	}
	if err := c.Prefetch(ctx, tg, func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}

	cf.Key = func(context.Context) string { return "" }
	if _, _, err := cf.Search(ctx, Query{}); !errors.Is(err, ErrNoKey) {
		t.Fatal(err)
	}
}
