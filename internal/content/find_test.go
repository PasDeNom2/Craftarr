package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

type fakeSource struct {
	Source
	hits []Hit
	slug map[string]Hit
}

func (f *fakeSource) Name() string { return "modrinth" }
func (f *fakeSource) Search(context.Context, Query) ([]Hit, int, error) {
	return append([]Hit{}, f.hits...), len(f.hits), nil
}
func (f *fakeSource) Slug(_ context.Context, _, s string) (*Hit, error) {
	if h, ok := f.slug[s]; ok {
		return &h, nil
	}
	return nil, nil
}

func TestFind(t *testing.T) {
	f := &fakeSource{
		hits: []Hit{{ID: "1", Title: "Cobbleverse"}, {ID: "2", Title: "All the Cobblemon"}, {ID: "3", Title: "Cobblemon Modpack"}},
		slug: map[string]Hit{"cobblemon": {ID: "9", Title: "Cobblemon!", Slug: "cobblemon"}},
	}
	ids := func(text string) string {
		h, _, err := Find(context.Background(), f, Query{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, x := range h {
			s += x.ID
		}
		return s
	}
	for text, want := range map[string]string{
		"Cobblemon": "9312", // nom exact absent de la première page, puis début du nom, puis l'ordre du catalogue
		"":          "123",
		"https://modrinth.com/modpack/cobblemon?version=1":        "9",
		"modrinth.com/modpack/cobblemon/versions":                 "9",
		"https://modrinth.com/modpack/inconnu":                    "",
		"https://www.curseforge.com/minecraft/modpacks/cobblemon": "",
	} {
		if got := ids(text); got != want {
			t.Errorf("%q : %q, attendu %q", text, got, want)
		}
	}
	if p := plain("Better MC [FORGE] – BMC4"); p != "better-mc-forge-bmc4" {
		t.Error(p)
	}
}

// Un modpack inutile sur un serveur (Sodium Plus, Fabulously Optimized) n'est proposé ni par la recherche, qui en laisse
// passer, ni par son nom exact, ni par son lien.
func TestClientOnlyPacks(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			io.WriteString(w, `{"total_hits":2,"hits":[{"project_id":"S","slug":"sodiumplus","title":"Sodium Plus","server_side":"unsupported"},{"project_id":"C","slug":"cobble","title":"Cobble","server_side":"required"}]}`)
		case "/project/fabulously-optimized":
			io.WriteString(w, `{"id":"F","slug":"fabulously-optimized","title":"Fabulously Optimized","project_type":"modpack","server_side":"unsupported"}`)
		case "/project/cobblemon":
			io.WriteString(w, `{"id":"9","slug":"cobblemon","title":"Cobblemon","project_type":"modpack","server_side":"required"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	m := &Modrinth{Pool: NewPool(), Base: ts.URL}
	for text, want := range map[string]string{
		"fabulously optimized": "C",
		"cobblemon":            "9C",
		"https://modrinth.com/modpack/fabulously-optimized": "",
		"https://modrinth.com/modpack/cobblemon":            "9",
	} {
		hits, _, err := Find(context.Background(), m, Query{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, h := range hits {
			got += h.ID
		}
		if got != want {
			t.Errorf("%q : %q, attendu %q", text, got, want)
		}
	}
}

func TestReleases(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{[]string{"1.20.1", "1.21.11", "1.9.4", "1.21.8", "26w14a", "1.21"}, []string{"1.21.11", "1.21.8", "1.21"}}, // ordre de Modrinth
		{[]string{"1.21", "26.4.1", "26.4-rc-3", "26.4"}, []string{"26.4.1", "26.4", "1.21"}},
		{[]string{"26w13a", "26w14a"}, []string{"26w14a", "26w13a"}}, // rien que des versions d'essai
		{nil, []string{}},
	} {
		if got := lastN(releases(c.in), 3); !slices.Equal(got, c.want) {
			t.Errorf("%v : %v, attendu %v", c.in, got, c.want)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id":"A","slug":"a","project_type":"modpack","title":"A","server_side":"optional","game_versions":["1.21.1","1.20.1","1.20.4","1.21","1.20.6","1.19.2","1.18.2"]}`)
	}))
	defer srv.Close()
	h, err := (&Modrinth{Pool: NewPool(), Base: srv.URL}).Slug(context.Background(), "modpack", "a")
	if err != nil || h == nil || !slices.Equal(h.MC, []string{"1.21.1", "1.21", "1.20.6"}) {
		t.Errorf("recherche par nom exact : %+v %v", h, err)
	}
}
