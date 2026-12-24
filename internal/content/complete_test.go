package content

import (
	"bytes"
	"context"
	"os"
	"testing"
)

func TestComplete(t *testing.T) {
	ctx := context.Background()
	c, _ := newCAS(t)
	put := func(name, meta string) TargetFile {
		sha, _, err := c.Put(ctx, bytes.NewReader(jar(t, map[string]string{"fabric.mod.json": meta})))
		if err != nil {
			t.Fatal(err)
		}
		return TargetFile{Path: "mods/" + name, SHA256: sha}
	}
	tg := &Target{Loader: "fabric", Files: []TargetFile{put("a.jar", `{"id":"a","depends":{"lib-one":"*","deco":"*"}}`)}, Skipped: []TargetFile{
		put("one.jar", `{"id":"lib_one","depends":{"two":"*"}}`), put("two.jar", `{"id":"two"}`),
		put("shader.jar", `{"id":"shader"}`), put("deco.jar", `{"id":"deco","environment":"client"}`)}}
	if err := c.Complete(ctx, tg); err != nil {
		t.Fatal(err)
	}
	if len(tg.Files) != 3 || tg.Files[1].Path != "mods/one.jar" || tg.Files[2].Path != "mods/two.jar" {
		t.Fatalf("%+v", tg.Files)
	}
	// rien ne manque : rien n'est téléchargé
	tg = &Target{Loader: "fabric", Files: []TargetFile{put("b.jar", `{"id":"b"}`)}, Skipped: []TargetFile{{Path: "mods/x.jar", Want: Want{URL: "http://127.0.0.1:1/x"}}}}
	if err := c.Complete(ctx, tg); err != nil || len(tg.Files) != 1 {
		t.Fatalf("%+v %v", tg.Files, err)
	}
}

func TestCobbleverseLive(t *testing.T) {
	if os.Getenv("CRAFTARR_LIVE") == "" {
		t.Skip("CRAFTARR_LIVE non défini")
	}
	ctx := context.Background()
	c, _ := newCAS(t)
	m := NewModrinth(c.pool)
	// homonymes : « athena » et « fusion » sont aussi les adresses d'autres projets
	for id, x := range map[string][2]string{"athena": {"cobblefurnies", "b1ZV3DIJ"}, "fusion": {"rechiseled", "p19vrgc2"}} {
		vs, err := m.versions(ctx, x[0], "1.21.1", "fabric")
		if err != nil || len(vs) == 0 {
			t.Fatal(err)
		}
		if p := m.Provider(ctx, c, id, []string{vs[0].ID}, "1.21.1", "fabric"); p == nil || p.ProjectID != x[1] {
			t.Errorf("%s : %+v", id, p)
		}
		if p := m.Provider(ctx, c, id, nil, "1.21.1", "fabric"); p != nil {
			t.Errorf("homonyme accepté pour %s : %+v", id, p)
		}
	}
	list, err := m.versions(ctx, "cobbleverse", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range list {
		if v.VersionNumber != "1.8.1" {
			continue
		}
		tg, err := m.ResolvePack(ctx, c, v.ProjectID, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		n := len(tg.Files)
		if err := c.Prefetch(ctx, tg, func(int64, int64) {}); err != nil {
			t.Fatal(err)
		}
		if err := c.Complete(ctx, tg); err != nil {
			t.Fatal(err)
		}
		for _, f := range tg.Files[n:] {
			t.Logf("remis : %s (%s)", f.Path, f.Meta.Name)
		}
		if len(tg.Files) != n+2 {
			t.Errorf("%d mods remis", len(tg.Files)-n)
		}
		return
	}
	t.Fatal("version absente")
}
