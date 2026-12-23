package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestFTBOfficialFiles(t *testing.T) {
	ctx := context.Background()
	c, _ := newCAS(t)
	x, _ := sums([]byte("jar-x"))
	y, _ := sums([]byte("jar-y"))
	cfSrv, _ := fakeCF(t, false, true) // y.jar bloqué ; pack « Mon pack », version « pack.zip »
	defer cfSrv.Close()
	client := "false"
	var ftb *httptest.Server
	ftb = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/20":
			w.Write([]byte(`{"packs":[1,2]}`))
		case "/1":
			w.Write([]byte(`{"name":"Autre pack","versions":[{"id":9,"name":"pack.zip"}]}`))
		case "/2":
			w.Write([]byte(`{"name":"Mon pack","versions":[{"id":7,"name":"1.0"},{"id":8,"name":"pack.zip"}]}`))
		case "/2/8":
			w.Write([]byte(`{"files":[{"sha1":"` + x + `","url":"http://ailleurs/x","clientonly":` + client + `},{"sha1":"` + y + `","url":"http://ailleurs/y","mirrors":["` + ftb.URL + `/y"]}]}`))
		case "/y":
			w.Write([]byte("jar-y"))
		default:
			t.Errorf("requête inattendue : %s", r.URL.Path)
		}
	}))
	defer ftb.Close()
	f := NewFTB(c.pool)
	f.Base, f.allowed = ftb.URL, func(u string) bool { return strings.HasPrefix(u, ftb.URL) }
	cf := NewCurseForge(c.pool, func(context.Context) string { return "k" })
	cf.Base = cfSrv.URL

	// modpack d'un autre éditeur : FTB n'est pas interrogé
	cf.Official = func(context.Context, string, string) map[string]OfficialFile { t.Error("éditeur"); return nil }
	if _, err := cf.ResolvePack(ctx, c, "1", "5"); err == nil {
		t.Fatal("y.jar aurait dû manquer")
	}
	cf.Official, cf.isOfficial = f.Files, func(*cfMod) bool { return true }
	tg, err := cf.ResolvePack(ctx, c, "1", "5")
	if err != nil || len(tg.Files) != 3 {
		t.Fatalf("%+v, %v", tg, err)
	}
	if err := c.Prefetch(ctx, tg, func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	// un mod réservé au client n'est pas posé sur le serveur
	client = "true"
	if tg, err = cf.ResolvePack(ctx, c, "1", "5"); err != nil || len(tg.Files) != 2 {
		t.Fatalf("client seulement : %+v, %v", tg, err)
	}
}

// Les onze fichiers que CurseForge ne donne pas pour FTB Evolution 2 1.13.2.
func TestFTBLive(t *testing.T) {
	if os.Getenv("CRAFTARR_LIVE") == "" {
		t.Skip("CRAFTARR_LIVE non défini")
	}
	ctx := context.Background()
	c, _ := newCAS(t)
	files := NewFTB(c.pool).Files(ctx, "FTB Evolution 2", "FTB Evolution 2 1.13.2")
	n := 0
	for sha, f := range files {
		if f.ClientOnly {
			n++
		}
		switch sha {
		case "52eb58c69116c22fbc97205d2e4fdafb46cae19b", "d90b905ab45ba4a9eaf3c76a3b4af406a7c978d5", "cb8b954231c1e3a3715589bc62d0a23b6d3f1151",
			"fa2b95ca2562546b4cf9f4e057fcc9f266c08948", "e8ebefc63a2013b3f954efb850f77880daefcb16":
			if _, err := c.Fetch(ctx, Want{URL: f.URL, SHA1: sha}, nil); err != nil {
				t.Error(err)
			}
		}
	}
	t.Logf("%d fichiers, %d réservés au client", len(files), n)
	if len(files) < 1000 || n == 0 {
		t.Fatal("liste incomplète")
	}
}
