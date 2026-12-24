package content

import (
	"context"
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
