package install

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/content"
	"github.com/craftarr/craftarr/v2/internal/diag"
)

func TestIdentifyAndRemovable(t *testing.T) {
	dir := t.TempDir()
	for name, entry := range map[string]string{"java.jar": "com/foo/Bar.class", "bloc.jar": "assets/bloc/blockstates/x.json"} {
		f, _ := os.Create(filepath.Join(dir, name))
		z := zip.NewWriter(f)
		z.Create(entry)
		z.Close()
		f.Close()
	}
	jars := map[string]*content.JarInfo{
		"shaders.jar": {IDs: []string{"shaders-x"}, Name: "Shaders"},
		"lib.jar":     {IDs: []string{"lib"}, Name: "Lib"},
		"gros.jar":    {IDs: []string{"gros", "lib_interne"}, Name: "Gros", Requires: []string{"lib"}},
		"a.jar":       {IDs: []string{"a"}, Requires: []string{"b"}},
		"b.jar":       {IDs: []string{"b"}},
		"hud.jar":     {IDs: []string{"hud"}, ClientOnly: true, Requires: []string{"shaders_x"}},
		"java.jar":    {},
	}
	for in, want := range map[diag.ModRef]diag.ModRef{
		{ID: "shaders_x"}:                  {ID: "shaders_x", Name: "Shaders", File: "shaders.jar"},
		{ID: "lib_interne"}:                {ID: "lib_interne", Name: "Gros", File: "gros.jar"},
		{ID: "inconnu", File: "parti.jar"}: {ID: "inconnu"},
		{Class: "com/foo/Bar"}:             {Class: "com/foo/Bar", File: "java.jar"},
	} {
		got := in
		if identify(&got, dir, jars); got != want {
			t.Errorf("%+v : %+v", in, got)
		}
	}
	files := func(l []diag.ModRef) (s string) {
		for _, m := range l {
			s += m.File + " "
		}
		return
	}
	no := func(string) bool { return false }
	ref := func(f ...string) (l []diag.ModRef) {
		for _, x := range f {
			l = append(l, diag.ModRef{File: x})
		}
		return
	}
	// lib est exigé par un mod qui reste, a et b partent ensemble
	if got := files(removable(ref("shaders.jar", "lib.jar", "a.jar", "b.jar", "absent.jar", "a.jar"), jars, no)); got != "shaders.jar a.jar b.jar " {
		t.Error(got)
	}
	if got := files(removable(ref("b.jar"), jars, no)); got != "" {
		t.Error(got)
	}
	if got := files(removable(ref("shaders.jar"), jars, func(string) bool { return true })); got != "" {
		t.Error(got)
	}
	if !addsContent(filepath.Join(dir, "bloc.jar")) || addsContent(filepath.Join(dir, "java.jar")) {
		t.Error("contenu")
	}
}
