package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/hub"
	"github.com/craftarr/craftarr/v2/internal/servers"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

// fakeServers : un serveur « en marche » qui note les commandes reçues.
type fakeServers struct {
	mu      sync.Mutex
	srv     store.Server
	dir     string
	running bool
	cmds    []string
	holds   int
}

func (f *fakeServers) Server(string) (store.Server, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.srv, nil
}
func (f *fakeServers) ServerDir(string) string { return f.dir }
func (f *fakeServers) Status(id string) (servers.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := servers.Stopped
	if f.running {
		st = servers.Running
	}
	return servers.Status{ID: id, State: st}, nil
}
func (f *fakeServers) Statuses(func(string) bool) []servers.Status { return nil }
func (f *fakeServers) Command(_, _, cmd string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	return "ok", nil
}
func (f *fakeServers) PauseSaves(string, string) (func(), error) {
	f.Command("", "", "save-off")
	return sync.OnceFunc(func() { f.Command("", "", "save-on") }), nil
}
func (f *fakeServers) Hold(context.Context, string, string) (bool, func(bool), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holds++
	was := f.running
	f.running = false
	return was, func(start bool) { f.mu.Lock(); f.running = start; f.mu.Unlock() }, nil
}
func (f *fakeServers) Reconfigure(_ context.Context, _ string, fn func(*store.Server)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.srv)
	return nil
}

func write(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wait(t *testing.T, r *tasks.Runner, ti tasks.Info, err error) tasks.Info {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600; i++ {
		inf, err := r.Get(context.Background(), ti.ID)
		if err == nil && (inf.State == tasks.Succeeded || inf.State == tasks.Failed) {
			if inf.State == tasks.Failed {
				t.Fatalf("tâche %s en échec : %s", inf.Title, inf.Error)
			}
			return inf
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("tâche trop longue")
	return ti
}

// TestResticCycle : sauvegarde à chaud, déduplication, restauration (monde seul puis complète),
// export ZIP, rétention. Exige restic dans le PATH (sinon ignoré).
func TestResticCycle(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic absent du PATH")
	}
	ctx := context.Background()
	data := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(data, "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := &store.Server{Name: "x", Kind: "fabric", RAMMB: 1024, MCVersion: "1.21.4"}
	if err := st.CreateServer(ctx, srv); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(data, "servers", srv.ID, "server")
	region := make([]byte, 2<<20)
	rand.Read(region)
	write(t, filepath.Join(dir, "world", "level.dat"), []byte("v1"))
	write(t, filepath.Join(dir, "world", "region", "r.0.0.mca"), region)
	write(t, filepath.Join(dir, "mods", "a.jar"), []byte("a"))
	write(t, filepath.Join(dir, "logs", "latest.log"), []byte("bruit"))
	if err := st.ReplaceInstalled(ctx, srv.ID, nil, []store.InstalledFile{{Path: "mods/a.jar", SHA256: "aa", Origin: "mod"}}); err != nil {
		t.Fatal(err)
	}

	fs := &fakeServers{srv: *srv, dir: dir, running: true}
	run := tasks.New(ctx, st, hub.New(), slog.Default())
	key := bytes.Repeat([]byte{7}, 32)
	s := New(st, fs, run, key, "restic", data, slog.Default())
	w := func(ti tasks.Info, err error) { wait(t, run, ti, err) }

	// 1. à chaud : save-off, save-all flush, puis save-on
	w(s.Submit(srv.ID, Manual, "première", ""))
	if want := []string{"save-off", "save-all flush", "save-on"}; !slices.Equal(fs.cmds, want) {
		t.Fatalf("commandes %v, attendu %v", fs.cmds, want)
	}
	list, _ := st.Backups(ctx, srv.ID)
	if len(list) != 1 || list[0].BytesAdded < 1<<20 {
		t.Fatalf("première sauvegarde : %+v", list)
	}
	first := list[0]

	// 2. presque rien n'a changé : la région (2 Mo) n'est pas stockée une seconde fois
	write(t, filepath.Join(dir, "world", "level.dat"), []byte("v2"))
	write(t, filepath.Join(dir, "mods", "a.jar"), []byte("b"))
	st.ReplaceInstalled(ctx, srv.ID, []string{"mods/a.jar"}, nil)
	w(s.Submit(srv.ID, Manual, "", ""))
	list, _ = st.Backups(ctx, srv.ID)
	if len(list) != 2 || list[0].BytesAdded > 200<<10 {
		t.Fatalf("déduplication : %+v", list[0])
	}

	// 3. monde seul : le monde revient, le mod ne bouge pas ; le serveur est relancé
	w(s.Restore(srv.ID, first.ID, true, ""))
	if read(t, filepath.Join(dir, "world", "level.dat")) != "v1" || read(t, filepath.Join(dir, "mods", "a.jar")) != "b" {
		t.Fatal("restauration du monde seul incorrecte")
	}
	if !fs.running {
		t.Fatal("le serveur aurait dû être relancé")
	}
	list, _ = st.Backups(ctx, srv.ID)
	if len(list) != 3 || list[0].Trigger != BeforeRestore {
		t.Fatalf("sauvegarde de sécurité attendue : %+v", list[0])
	}

	// 4. complète : mods et fichiers suivis reviennent aussi
	w(s.Restore(srv.ID, first.ID, false, ""))
	if read(t, filepath.Join(dir, "mods", "a.jar")) != "a" || read(t, filepath.Join(dir, "world", "level.dat")) != "v1" {
		t.Fatal("restauration complète incorrecte")
	}
	if inst, _ := st.InstalledFiles(ctx, srv.ID); len(inst) != 1 || inst[0].Path != "mods/a.jar" {
		t.Fatalf("fichiers suivis non restaurés : %+v", inst)
	}
	if _, err := os.Stat(filepath.Join(dir, "logs")); !os.IsNotExist(err) {
		t.Fatal("les journaux ne devraient pas être sauvegardés")
	}

	// 5. export ZIP en flux
	var zbuf bytes.Buffer
	if err := s.Export(ctx, srv.ID, first.ID, &zbuf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zbuf.Bytes()), int64(zbuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range zr.File {
		found = found || filepath.ToSlash(f.Name) == "world/level.dat"
	}
	if !found {
		t.Fatal("world/level.dat absent de l'export")
	}

	// 6. rétention : on ne garde que la dernière
	st.SetPolicy(ctx, srv.ID, store.BackupPolicy{KeepLast: 1})
	if err := st.PinBackup(ctx, srv.ID, first.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(ctx, srv.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ = st.Backups(ctx, srv.ID); len(list) != 2 { // la dernière et l'épinglée
		t.Fatalf("sauvegarde épinglée : %d restantes", len(list))
	}
	if err := s.Delete(ctx, srv.ID, first.ID); err != ErrPinned {
		t.Fatal("une sauvegarde épinglée ne se supprime pas", err)
	}
	st.PinBackup(ctx, srv.ID, first.ID, false)
	if err := s.Prune(ctx, srv.ID); err != nil {
		t.Fatal(err)
	}
	list, _ = st.Backups(ctx, srv.ID)
	if len(list) != 1 {
		t.Fatalf("rétention : %d sauvegardes restantes", len(list))
	}
	if err := s.Delete(ctx, srv.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if list, _ = st.Backups(ctx, srv.ID); len(list) != 0 {
		t.Fatal("suppression")
	}

	// 7. vérification du dépôt
	if c, err := s.CheckRepo(ctx); err != nil || c.Error != "" || s.LastCheck(ctx) == nil {
		t.Fatal("vérification", c, err)
	}
}
