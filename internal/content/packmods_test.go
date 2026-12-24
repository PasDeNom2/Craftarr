package content

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPackMods(t *testing.T) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	add := func(n string, c []byte) {
		f, _ := w.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Store})
		f.Write(c)
	}
	add("overrides/config/gros.bin", make([]byte, 3<<20)) // ne doit pas être téléchargé
	add("modrinth.index.json", []byte(`{"files":[{"path":"mods/sodium.jar","hashes":{"sha1":"aa"},"env":{"server":"unsupported"}},{"path":"mods/lithium.jar","hashes":{"sha1":"bb"}},{"path":"resourcepacks/x.zip","hashes":{"sha1":"cc"}}]}`))
	add("overrides/mods/Maison.jar", []byte("x"))
	w.Close()
	served := 0
	mux := http.NewServeMux()
	ts := httptest.NewServer(mux)
	defer ts.Close()
	mux.HandleFunc("GET /pack", func(rw http.ResponseWriter, r *http.Request) {
		served++
		http.ServeContent(rw, r, "pack", time.Time{}, bytes.NewReader(b.Bytes()))
	})
	mux.HandleFunc("GET /version/v1", func(rw http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(rw).Encode(map[string]any{"id": "v1", "files": []any{map[string]any{"url": ts.URL + "/pack", "primary": true, "size": b.Len()}}})
	})
	mux.HandleFunc("POST /version_files", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Write([]byte(`{"bb":{"id":"x","project_id":"P1"}}`))
	})
	mux.HandleFunc("GET /projects", func(rw http.ResponseWriter, _ *http.Request) { rw.Write([]byte(`[{"id":"P1","title":"Lithium"}]`)) })
	m := &Modrinth{Pool: NewPool(), Base: ts.URL}
	mods, err := m.PackMods(context.Background(), "", "v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(mods) != 3 || mods[0].Name != "Lithium" || mods[0].URL == "" || mods[1].Name != "Maison" || !mods[2].ClientOnly {
		t.Errorf("mods : %+v", mods)
	}
	if served > 3 {
		t.Errorf("%d requêtes : l'archive entière a été lue", served)
	}
}
