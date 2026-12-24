package diag

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const forge = `---- Minecraft Crash Report ----
// Oups
Time: 2026-12-01 10:00:00
Description: Ticking entity

java.lang.NullPointerException: Cannot invoke "x" because "y" is null
	at java.base/java.util.Objects.requireNonNull(Objects.java:233) ~[?:?]
	at MC-BOOTSTRAP/fml_loader@4.0.45/net.neoforged.fml.common.asm.RuntimeDistCleaner.processClassWithFlags(RuntimeDistCleaner.java:60) ~[loader-4.0.45.jar%2359!/:4.0] {}
	at TRANSFORMER/minecraft@1.21.1/net.minecraft.world.entity.Entity.tick(Entity.java:10) ~[server-1.21.1.jar%23142!/:?]
	at TRANSFORMER/create@6.0.4/com.simibubi.create.Foo.tick(Foo.java:12) ~[create-1.21.1.jar%23142!/:?]
`

func TestSummarize(t *testing.T) {
	s := Summarize(forge)
	if s == nil || s.Description != "Ticking entity" || s.Mod != "create" || s.Exception[:9] != "java.lang" {
		t.Fatalf("%+v", s)
	}
	fabric := "Description: Exception in server tick loop\n\njava.lang.IllegalStateException: boom\n\tat knot//net.minecraft.class_1.method_2(class_1.java:3)\n\tat net.minecraft.server.Main.main(Main.java:1)\n\tat knot//dev.foo.bar.Baz.run(Baz.java:9)\n"
	if s = Summarize(fabric); s == nil || s.Mod != "dev.foo.bar" {
		t.Fatalf("%+v", s)
	}
	if s = Summarize("rien d'utile"); s != nil {
		t.Fatalf("%+v", s)
	}
}

func TestFilesAndShare(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "logs"), 0o755)
	os.MkdirAll(filepath.Join(dir, "crash-reports"), 0o755)
	os.WriteFile(filepath.Join(dir, "crash-reports", "crash-1.txt"), []byte(forge), 0o644)
	os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("mot de passe"), 0o644)
	os.Symlink(filepath.Join(dir, "secret.txt"), filepath.Join(dir, "crash-reports", "lien.txt"))
	f, _ := os.Create(filepath.Join(dir, "logs", "2026-12-01-1.log.gz"))
	z := gzip.NewWriter(f)
	z.Write([]byte("bonjour"))
	z.Close()
	f.Close()

	l, err := List(dir)
	if err != nil || len(l) != 2 {
		t.Fatalf("%v %v", l, err)
	}
	if c, err := Read(dir, "logs/2026-12-01-1.log.gz"); err != nil || c.Text != "bonjour" {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []string{"secret.txt", "../x", "crash-reports/../secret.txt", "crash-reports/lien.txt", "logs/absent.log.gz", ""} {
		if _, err := Read(dir, bad); err == nil {
			t.Errorf("%q lu", bad)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/log" {
			if r.FormValue("content") != forge {
				t.Error("contenu envoyé différent")
			}
			io.WriteString(w, `{"success":true,"id":"abc","url":"https://mclo.gs/abc"}`)
			return
		}
		io.WriteString(w, `{"analysis":{"problems":[{"message":"Mod manquant","solutions":[{"message":"L'installer"}]}],"information":[]}}`)
	}))
	defer srv.Close()
	defer func(a string) { API = a }(API)
	API = srv.URL
	s, err := Share(context.Background(), dir, "crash-reports/crash-1.txt")
	if err != nil || s.URL != "https://mclo.gs/abc" || len(s.Insights) != 1 || s.Insights[0].Solutions[0] != "L'installer" {
		t.Fatalf("%+v %v", s, err)
	}
}
