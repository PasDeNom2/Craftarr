package content

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/store"
)

// TestJournal : une installation coupée en plein milieu, ou refusée par la base, est annulée fichier par fichier.
func TestJournal(t *testing.T) {
	c, _ := newCAS(t)
	ctx := context.Background()
	root := t.TempDir()
	dir, rb := filepath.Join(root, "server"), filepath.Join(root, "rollback")
	write := func(rel, s string) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(rel string) string { b, _ := os.ReadFile(filepath.Join(dir, rel)); return string(b) }
	put := func(s string) string {
		h, _, err := c.Put(ctx, bytes.NewReader([]byte(s)))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	write("mods/a.jar", "a1")
	write("mods/b.jar", "b1")
	inst := []store.InstalledFile{{Path: "mods/a.jar", SHA256: put("a1"), Origin: "pack"}, {Path: "mods/b.jar", SHA256: put("b1"), Origin: "pack"}}
	tg := &Target{Files: []TargetFile{{Path: "mods/a.jar", SHA256: put("a2")}, {Path: "mods/c.jar", SHA256: put("c1")}}}
	p := Diff(dir, inst, tg)
	if err := p.Begin(dir, rb, inst, store.Server{MCVersion: "1.20.1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(ctx, dir, rb, p); err != nil {
		t.Fatal(err)
	}
	if read("mods/a.jar") != "a2" || read("mods/b.jar") != "" || read("mods/c.jar") != "c1" {
		t.Fatal("plan non appliqué")
	}
	j, err := Recover(rb)
	if err != nil || j == nil || j.Server.MCVersion != "1.20.1" || len(j.Installed) != 2 {
		t.Fatalf("journal : %+v %v", j, err)
	}
	if read("mods/a.jar") != "a1" || read("mods/b.jar") != "b1" || read("mods/c.jar") != "" {
		t.Fatal("retour arrière incomplet")
	}
	// interrompu avant le moindre changement : rien ne bouge
	if _, err := Recover(rb); err != nil || read("mods/a.jar") != "a1" {
		t.Fatal("un second retour arrière doit être sans effet", err)
	}
	if err := Commit(rb); err != nil {
		t.Fatal(err)
	}
	if j, err := Recover(rb); j != nil || err != nil {
		t.Fatal("journal effacé attendu")
	}
}

func TestWithout(t *testing.T) {
	tg := Target{Files: []TargetFile{{Path: "mods/x-1.jar", Meta: Meta{Source: "modrinth", ProjectID: "X"}}, {Path: "mods/y.jar"}, {Path: "config/z.toml"}}}
	got := tg.Without([]string{"modrinth/X", "mods/y.jar"})
	if len(got.Files) != 1 || got.Files[0].Path != "config/z.toml" || len(tg.Files) != 3 {
		t.Fatalf("%+v", got.Files)
	}
}

func jar(t *testing.T, files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range files {
		w, _ := z.Create(n)
		w.Write([]byte(s))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestJarInfo(t *testing.T) {
	d := t.TempDir()
	save := func(name string, b []byte) string {
		p := filepath.Join(d, name)
		os.WriteFile(p, b, 0o644)
		return p
	}
	inner := jar(t, map[string]string{"fabric.mod.json": `{"id":"lib-in","version":"1"}`})
	fab := ReadJar(save("a.jar", jar(t, map[string]string{"META-INF/jars/lib.jar": string(inner),
		"fabric.mod.json": `{ // commentaire
		"id":"alpha","name":"Alpha","depends":{"minecraft":">=1.20","fabric-api":"*","lib_in":"*","cloth-config":"*",},"jars":[{"file":"META-INF/jars/lib.jar"}]}`})), "fabric")
	if fab == nil || fab.Name != "Alpha" || len(fab.IDs) != 2 || len(fab.Requires) != 4 {
		t.Fatalf("%+v", fab)
	}
	forge := ReadJar(save("b.jar", jar(t, map[string]string{"META-INF/mods.toml": "modLoader=\"javafml\"\n[[mods]]\nmodId=\"beta\"\ndisplayName='Beta'\ndescription='''\nmodId=\"faux\"\n'''\n[[dependencies.beta]]\nmodId=\"curios\"\nmandatory=true\nside=\"BOTH\"\n[[dependencies.beta]]\nmodId=\"jei\"\nmandatory=false\n[[dependencies.beta]]\nmodId=\"sodium\"\nmandatory=true\nside=\"CLIENT\"\n"})), "forge")
	if forge == nil || forge.Name != "Beta" || len(forge.IDs) != 1 || len(forge.Requires) != 1 || forge.Requires[0] != "curios" {
		t.Fatalf("%+v", forge)
	}
	miss := MissingDeps(map[string]*JarInfo{"a.jar": fab, "api.jar": {IDs: []string{"fabric-api"}}})
	if len(miss) != 1 || miss[0].ID != "cloth-config" || miss[0].NeededBy[0] != "Alpha" {
		t.Fatalf("%+v", miss)
	}
	// Iris, réservé au jeu : le loader du serveur l'ignore, avec le Sodium qu'il demande
	if m := MissingDeps(map[string]*JarInfo{"iris.jar": {IDs: []string{"iris"}, Requires: []string{"sodium"}, ClientOnly: true}}); len(m) != 0 {
		t.Fatalf("%+v", m)
	}
	// jar universel, fiche condensée : celle de Quilt ne compte pas
	quilt := `{"quilt_loader":{"id":"multi","depends":[{"id":"quilt_resource_loader","unless":"fabric-resource-loader-v0"}]}}`
	multi := ReadJar(save("d.jar", jar(t, map[string]string{"quilt.mod.json": quilt,
		"META-INF/neoforge.mods.toml": "mods = [\n { modId = 'multi', version = '1', displayName = 'Multi' },\n]\n[dependencies]\n\"multi\" = [\n { modId = \"neoforge\", type = \"required\" },\n { modId = \"lib\", type = \"required\", mc-publish = { ignore = true } },\n { modId = \"jei\", type = \"optional\" },\n]\n"})), "neoforge")
	if multi == nil || multi.Name != "Multi" || !slices.Equal(multi.Requires, []string{"lib", "neoforge"}) {
		t.Fatalf("%+v", multi)
	}
	broken := ReadJar(save("e.jar", jar(t, map[string]string{"quilt.mod.json": quilt, "META-INF/neoforge.mods.toml": "mods = [ {"})), "neoforge")
	if broken == nil || len(broken.IDs) != 1 || len(broken.Requires) != 0 {
		t.Fatalf("%+v", broken)
	}
	// TOML invalide (clé en double), accepté par le loader
	loose := ReadJar(save("f.jar", jar(t, map[string]string{"META-INF/neoforge.mods.toml": "license=\"a\"\nlicense=\"b\"\n[[mods]]\nmodId=\"loose\"\n[[dependencies.loose]]\nmodId=\"lib\"\ntype=\"required\"\n"})), "neoforge")
	if loose == nil || loose.IDs[0] != "loose" || len(loose.Requires) != 1 {
		t.Fatalf("%+v", loose)
	}
	if ReadJar(save("c.jar", []byte("pas un zip")), "forge") != nil {
		t.Fatal("fichier quelconque accepté")
	}
}

// Mods d'un vrai serveur : CRAFTARR_MODS=/chemin/mods CRAFTARR_LOADER=neoforge
func TestModsDir(t *testing.T) {
	dir := os.Getenv("CRAFTARR_MODS")
	if dir == "" {
		t.Skip("CRAFTARR_MODS non défini")
	}
	list, _ := filepath.Glob(filepath.Join(dir, "*.jar"))
	jars := map[string]*JarInfo{}
	for _, f := range list {
		if j := ReadJar(f, os.Getenv("CRAFTARR_LOADER")); j != nil {
			jars[filepath.Base(f)] = j
		} else {
			t.Logf("sans fiche : %s", filepath.Base(f))
		}
	}
	t.Logf("%d fichiers, %d lus", len(list), len(jars))
	for _, m := range MissingDeps(jars) {
		t.Errorf("manque %s, demandé par %v", m.ID, m.NeededBy)
	}
}

func TestJarName(t *testing.T) {
	for _, c := range []struct {
		files map[string]string
		want  string
	}{
		{map[string]string{"fabric.mod.json": `{"id":"a","name":"Mod A","version":"1.0"}`}, "Mod A|1.0"},
		{map[string]string{"fabric.mod.json": `{"id":"a"}`}, "|"},
		{map[string]string{"META-INF/neoforge.mods.toml": "[[mods]]\nmodId=\"b\"\ndisplayName=\"Mod B\"\nversion=\"${file.jarVersion}\"\n", "META-INF/MANIFEST.MF": "Manifest-Version: 1.0\r\nImplementation-Version: 2.1\r\n"}, "Mod B|2.1"},
		{map[string]string{"META-INF/mods.toml": "[[mods]]\nmodId=\"b\"\ndisplayName=\"${mod_name}\"\nversion=\"${file.jarVersion}\"\n"}, "|"},
		{map[string]string{"plugin.yml": "# x\nname: 'EssentialsX'\nversion: 2.20.1 # publiée\nmain: a.B\n"}, "EssentialsX|2.20.1"},
		{map[string]string{"paper-plugin.yml": "name: Neuf\nversion: \"3\"\n", "plugin.yml": "name: Vieux\nversion: 1\n"}, "Neuf|3"},
		{map[string]string{"a.txt": ""}, "|"},
	} {
		if n, v := JarName(makeZip(t, c.files), "fabric"); n+"|"+v != c.want {
			t.Errorf("%q %q, attendu %q", n, v, c.want)
		}
	}
	if n, v := JarName("absent.jar", ""); n+v != "" {
		t.Error(n, v)
	}
}
