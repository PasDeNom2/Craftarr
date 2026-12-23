package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/craftarr/craftarr/v2/internal/hub"
	"github.com/craftarr/craftarr/v2/internal/store"
	"github.com/craftarr/craftarr/v2/internal/tasks"
)

func TestValidateOffsite(t *testing.T) {
	ok := OffsiteConfig{Repository: "s3:s3.amazonaws.com/seau/craftarr", Password: "assez-long", Env: map[string]string{"AWS_ACCESS_KEY_ID": "x"}}
	if err := ValidateOffsite(&ok); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]OffsiteConfig{
		"sftp":         {Repository: "sftp:moi@hote:/sauvegardes", Password: "assez-long"},
		"rclone":       {Repository: "rclone:distant:craftarr", Password: "assez-long"},
		"relatif":      {Repository: "sauvegardes", Password: "assez-long"},
		"mot de passe": {Repository: "b2:seau", Password: "court"},
		"variable":     {Repository: "b2:seau", Password: "assez-long", Env: map[string]string{"RESTIC_PASSWORD_COMMAND": "sh"}},
		"nom":          {Repository: "b2:seau", Password: "assez-long", Env: map[string]string{"ld_preload": "x"}},
	} {
		if err := ValidateOffsite(&c); err == nil {
			t.Errorf("%s : accepté", name)
		}
	}
	env, err := ParseEnv("# commentaire\nB2_ACCOUNT_ID=abc\n\nB2_ACCOUNT_KEY = d=e \n")
	if err != nil || env["B2_ACCOUNT_ID"] != "abc" || env["B2_ACCOUNT_KEY"] != "d=e" {
		t.Fatalf("ParseEnv = %v, %v", env, err)
	}
	if _, err := ParseEnv("sans égal"); err == nil {
		t.Fatal("ligne invalide acceptée")
	}
}

// TestOffsiteCycle : sauvegarde convertie d'un ZIP v1 (restauration partielle), dépôt hors site dans un
// dossier local (création, envoi, liste, rapatriement après suppression locale). Exige restic.
func TestOffsiteCycle(t *testing.T) {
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
	srv := &store.Server{Name: "x", Kind: "paper", RAMMB: 1024}
	if err := st.CreateServer(ctx, srv); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(data, "servers", srv.ID, "server")
	write(t, filepath.Join(dir, "world", "level.dat"), []byte("actuel"))
	write(t, filepath.Join(dir, "ops.json"), []byte("[actuel]"))
	write(t, filepath.Join(dir, "plugins", "a.jar"), []byte("plugin"))
	fs := &fakeServers{srv: *srv, dir: dir}
	run := tasks.New(ctx, st, hub.New(), slog.Default())
	s := New(st, fs, run, bytes.Repeat([]byte{9}, 32), "restic", data, slog.Default())
	w := func(ti tasks.Info, err error) tasks.Info { return wait(t, run, ti, err) }

	// 1. ZIP de la v1 → instantané daté de la sauvegarde d'origine
	zp := filepath.Join(data, "v1.zip")
	f, _ := os.Create(zp)
	zw := zip.NewWriter(f)
	for name, body := range map[string]string{"world/level.dat": "v1", "ops.json": "[v1]"} {
		fw, _ := zw.Create(name)
		fw.Write([]byte(body))
	}
	zw.Close()
	f.Close()
	at := time.Date(2025, 3, 5, 12, 0, 0, 0, time.UTC)
	conv, err := s.ImportArchive(ctx, srv.ID, zp, at, "Reprise v1")
	if err != nil {
		t.Fatal(err)
	}
	if conv.Trigger != ImportedV1 || conv.CreatedAt != at.UnixMilli() || conv.Root == "" || conv.Files != 2 {
		t.Fatalf("conversion = %+v", conv)
	}
	if _, err := os.Stat(conv.Root); err == nil {
		t.Fatal("dossier temporaire de conversion laissé")
	}
	// restauration complète : seul ce que contenait le ZIP est remplacé
	w(s.Restore(srv.ID, conv.ID, false, ""))
	if read(t, filepath.Join(dir, "world", "level.dat")) != "v1" || read(t, filepath.Join(dir, "ops.json")) != "[v1]" ||
		read(t, filepath.Join(dir, "plugins", "a.jar")) != "plugin" {
		t.Fatal("restauration d'une sauvegarde convertie incorrecte")
	}

	// 2. dépôt hors site : un dossier local suffit pour restic
	remote := filepath.Join(data, "distant")
	c := DefaultOffsite
	c.Enabled, c.Repository, c.Password, c.Env = true, remote, "mot-de-passe-distant", map[string]string{}
	if err := ValidateOffsite(&c); err != nil {
		t.Fatal(err)
	}
	if created, err := s.TestOffsite(ctx, c); err != nil || !created {
		t.Fatalf("création du dépôt : %v, %v", created, err)
	}
	if created, err := s.TestOffsite(ctx, c); err != nil || created {
		t.Fatalf("second test : %v, %v", created, err)
	}
	bad := c
	bad.Password = "pas-le-bon-mot-de-passe"
	if _, err := s.TestOffsite(ctx, bad); err == nil || strings.Contains(err.Error(), bad.Password) {
		t.Fatalf("mauvais mot de passe : %v", err)
	}
	if err := s.SetOffsite(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Offsite(ctx)
	if err != nil || !ok || got.Password != c.Password || got.Repository != remote {
		t.Fatalf("configuration relue = %+v, %v, %v", got, ok, err)
	}
	local, _ := st.Backups(ctx, srv.ID)
	if len(local) != 2 { // conversion + sauvegarde avant restauration
		t.Fatalf("sauvegardes locales = %d", len(local))
	}
	w(s.SendOffsite(srv.ID, ""))
	snaps, err := s.OffsiteSnapshots(ctx, srv.ID)
	if err != nil || len(snaps) != 2 {
		t.Fatalf("instantanés distants = %+v, %v", snaps, err)
	}
	if runs, _ := st.OffsiteRuns(ctx, srv.ID, 5); len(runs) != 1 || runs[0].Status != "success" || runs[0].Copied != 2 {
		t.Fatalf("envois = %+v", runs)
	}
	// second envoi : rien de nouveau à copier
	w(s.SendOffsite(srv.ID, ""))
	if runs, _ := st.OffsiteRuns(ctx, srv.ID, 5); runs[0].Copied != 0 {
		t.Fatalf("second envoi = %+v", runs[0])
	}

	// 3. la sauvegarde convertie disparaît du dépôt local, puis revient du dépôt distant
	if err := s.Delete(ctx, srv.ID, conv.ID); err != nil {
		t.Fatal(err)
	}
	var remoteConv RemoteSnapshot
	for _, sn := range snaps {
		if sn.Trigger == "reprise v1" {
			remoteConv = sn
		}
	}
	if remoteConv.ID == "" {
		t.Fatalf("instantané converti absent du dépôt distant : %+v", snaps)
	}
	w(s.FetchOffsite(srv.ID, remoteConv.ID, ""))
	local, _ = st.Backups(ctx, srv.ID)
	var back *store.Backup
	for i := range local {
		if local[i].CreatedAt == at.UnixMilli() {
			back = &local[i]
		}
	}
	if back == nil || back.Trigger != ImportedV1 || back.Root != conv.Root {
		t.Fatalf("rapatriement = %+v", local)
	}
	write(t, filepath.Join(dir, "ops.json"), []byte("[modifié]"))
	w(s.Restore(srv.ID, back.ID, false, ""))
	if read(t, filepath.Join(dir, "ops.json")) != "[v1]" || read(t, filepath.Join(dir, "plugins", "a.jar")) != "plugin" {
		t.Fatal("restauration de la sauvegarde rapatriée incorrecte")
	}
}
