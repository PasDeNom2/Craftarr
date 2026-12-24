package content

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAdopt(t *testing.T) {
	dir := t.TempDir()
	put := func(rel, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644)
	}
	put("mods/a.jar", "abc")
	put("mods/b.jar.disabled", "abc")
	put("mods/perso.jar", "à moi")
	put("config/x.toml", "modifié")
	const sha1abc = "a9993e364706816aba3e25717850c26c9cd0d89d"
	tg := &Target{Files: []TargetFile{
		{Path: "mods/a.jar", Want: Want{SHA1: sha1abc}, Meta: Meta{Name: "A"}},
		{Path: "mods/b.jar", Want: Want{SHA1: sha1abc}},
		{Path: "mods/absent.jar", Want: Want{SHA1: sha1abc}},
		{Path: "config/x.toml", SHA256: "00", Config: true},
	}}
	got := map[string]string{}
	for _, f := range Adopt(dir, tg) {
		got[f.Path] = f.Origin
	}
	if len(got) != 2 || got["mods/a.jar"] != "pack" || got["mods/b.jar.disabled"] != "pack" {
		t.Fatalf("reconnus = %v", got)
	}
	if n := len(AdoptMods(dir)); n != 3 {
		t.Fatalf("repli : %d mods", n)
	}
}
