package content

import (
	"context"
	"os"
	"testing"
	"time"
)

// Test contre l'API publique de Modrinth : CRAFTARR_LIVE=1 go test ./internal/content -run Live -v
func TestLiveModrinth(t *testing.T) {
	if os.Getenv("CRAFTARR_LIVE") == "" {
		t.Skip("CRAFTARR_LIVE non défini")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c, _ := newCAS(t)
	m := NewModrinth(c.pool)
	hits, total, err := m.Search(ctx, Query{Text: "fabulously optimized", Type: "modpack"})
	if err != nil || len(hits) == 0 {
		t.Fatal(hits, err)
	}
	t.Logf("%d résultats ; premier : %s (%s) mc %v %v", total, hits[0].Title, hits[0].ID, hits[0].MC, hits[0].Loaders)
	vs, err := m.Versions(ctx, hits[0].ID, "modpack", "", "")
	if err != nil || len(vs) == 0 {
		t.Fatal(err)
	}
	t.Logf("%d versions ; dernière %s mc %v", len(vs), vs[0].Number, vs[0].MC)
	tg, err := m.ResolvePack(ctx, c, hits[0].ID, vs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, f := range tg.Files {
		if f.Meta.ProjectID != "" {
			named++
		}
	}
	t.Logf("pack %s %s : mc %s, %s %s, %d fichiers (%d identifiés)", tg.Name, tg.VersionName, tg.MC, tg.Loader, tg.LoaderVersion, len(tg.Files), named)
	start := time.Now()
	var last int64
	if err := c.Prefetch(ctx, tg, func(d, tot int64) { last = tot }); err != nil {
		t.Fatal(err)
	}
	t.Logf("préchargé %d o en %s", last, time.Since(start))
	mods, err := m.ResolveMod(ctx, "lithium", "", tg.MC, "fabric")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("lithium : %+v", mods[0].Meta)
}
