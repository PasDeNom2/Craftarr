package files

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFiles(t *testing.T) {
	base := t.TempDir()
	dir, hist := filepath.Join(base, "server"), filepath.Join(base, "history")
	f := New(dir, hist)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(base, "secret.key"), []byte("k"), 0o600)

	for _, p := range []string{"../secret.key", "a/../../secret.key", "/../secret.key"} {
		if _, err := f.Read(p); err != ErrBadPath {
			t.Fatalf("%s : %v", p, err)
		}
	}
	// un lien symbolique qui sort du dossier ne mène nulle part
	if err := os.Symlink(filepath.Join(base, "secret.key"), filepath.Join(dir, "lien")); err == nil {
		if _, err := f.Read("lien"); err == nil {
			t.Fatal("lien symbolique suivi hors du dossier")
		}
	}

	w, err := f.Write("config/a.toml", "x = 1\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write("config/a.toml", "x = 2\n", "faux"); err != ErrConflict {
		t.Fatalf("conflit attendu : %v", err)
	}
	w2, err := f.Write("config/a.toml", "x = 2\n", w.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write("config/a.toml", "x = 3\n", w2.SHA256); err != nil {
		t.Fatal(err)
	}
	vs, _ := f.History("config/a.toml")
	if len(vs) != 2 {
		t.Fatalf("historique : %v", vs)
	}
	if old, _ := f.ReadVersion("config/a.toml", vs[len(vs)-1].ID); old != "x = 1\n" {
		t.Fatalf("plus ancienne version : %q", old)
	}

	os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{1, 0, 2}, 0o644)
	if _, err := f.Read("bin.dat"); err != ErrNotText {
		t.Fatalf("binaire : %v", err)
	}
	if _, err := f.Upload("mods/x.jar", strings.NewReader("12345"), 4); err == nil {
		t.Fatal("taille max ignorée")
	}
	if n, err := f.Upload("mods/x.jar", strings.NewReader("1234"), 4); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	if err := f.Rename("mods", "mods/sous"); err != ErrBadPath {
		t.Fatalf("dossier dans lui-même : %v", err)
	}
	if err := f.Rename("mods/x.jar", "config/a.toml"); err != ErrExists {
		t.Fatalf("écrasement : %v", err)
	}
	if err := f.Rename("mods/x.jar", "mods/y.jar.disabled"); err != nil {
		t.Fatal(err)
	}
	es, _ := f.List("/")
	if len(es) < 3 || !es[0].Dir {
		t.Fatalf("liste : %+v", es)
	}
	if err := f.Delete("config"); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete("."); err != ErrBadPath {
		t.Fatal("suppression de la racine")
	}
	if _, err := os.Stat(filepath.Join(base, "secret.key")); err != nil {
		t.Fatal("fichier hors du dossier touché")
	}
}

func TestSecretsHidden(t *testing.T) {
	dir := t.TempDir()
	f := New(dir, filepath.Join(t.TempDir(), "h"))
	os.WriteFile(filepath.Join(dir, ".rcon-cli.env"), []byte("password=s3cret"), 0o644)
	os.WriteFile(filepath.Join(dir, "server.properties"), []byte("motd=a\nrcon.password=s3cret\nmax-players=5\n"), 0o644)

	es, _ := f.List(".")
	for _, e := range es {
		if e.Name == ".rcon-cli.env" {
			t.Fatal("fichier RCON listé")
		}
	}
	for _, try := range []func() error{
		func() error { _, err := f.Read(".rcon-cli.env"); return err },
		func() error { _, _, _, err := f.Open(".rcon-cli.env"); return err },
		func() error { return f.Rename(".rcon-cli.env", "x.txt") },
		func() error { return f.Rename("server.properties", ".rcon-cli.yaml") },
		func() error { return f.Delete(".rcon-cli.env") },
		func() error { _, err := f.Upload(".rcon-cli.env", strings.NewReader("x"), 10); return err },
	} {
		if try() == nil {
			t.Fatal("accès à un fichier RCON")
		}
	}
	txt, err := f.Read("server.properties")
	if err != nil || strings.Contains(txt.Content, "s3cret") || !strings.Contains(txt.Content, "rcon.password=********") {
		t.Fatalf("masque : %v %+v", err, txt)
	}
	if _, err := f.Write("server.properties", strings.Replace(txt.Content, "motd=a", "motd=b", 1), txt.SHA256); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "server.properties"))
	if string(b) != "motd=b\nrcon.password=s3cret\nmax-players=5\n" {
		t.Fatalf("mot de passe perdu à l'enregistrement : %q", b)
	}
	rc, _, _, err := f.Open("server.properties")
	if err != nil {
		t.Fatal(err)
	}
	dl := new(strings.Builder)
	io.Copy(dl, rc)
	rc.Close()
	if strings.Contains(dl.String(), "s3cret") {
		t.Fatal("mot de passe dans le téléchargement")
	}
	vs, _ := f.History("server.properties")
	if old, _ := f.ReadVersion("server.properties", vs[0].ID); strings.Contains(old, "s3cret") {
		t.Fatal("mot de passe dans l'historique")
	}
}
