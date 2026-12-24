package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// Une base de la v1 est refusée sans être modifiée (ni migration, ni pragma).
func TestRefusesV1Database(t *testing.T) {
	path := filepath.Join(t.TempDir(), "craftarr.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER); CREATE TABLE users (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	before, _ := os.ReadFile(path)
	if _, err := Open(context.Background(), path, nil); !errors.Is(err, ErrV1Database) {
		t.Fatalf("attendu ErrV1Database, obtenu %v", err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("la base v1 a été modifiée")
	}
	if _, err := os.Stat(path + "-wal"); err == nil {
		t.Fatal("un fichier WAL a été créé à côté de la base v1")
	}
}

// Une base en WAL (écritures encore dans le -wal) passe au journal classique sans perdre de données.
func TestLeaveWAL(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "craftarr.db")
	s, err := Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser(ctx, &User{Username: "alix", PasswordHash: "x", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	// simule un arrêt brutal : copie des fichiers pendant que le WAL contient encore les écritures
	dir2 := t.TempDir()
	for _, suf := range []string{"", "-wal", "-shm"} {
		b, err := os.ReadFile(path + suf)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir2, "craftarr.db"+suf), b, 0o600)
	}
	s.Close()
	path2 := filepath.Join(dir2, "craftarr.db")
	s2, err := OpenWith(ctx, path2, nil, Options{NoWAL: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	var mode string
	s2.DB.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode)
	if mode != "delete" {
		t.Fatalf("journal %q", mode)
	}
	if _, err := s2.UserByName(ctx, "alix"); err != nil {
		t.Fatalf("donnée perdue : %v", err)
	}
	if _, err := os.Stat(path2 + "-wal"); err == nil {
		t.Fatal("le WAL est resté")
	}
}

// Une commande lancée à côté de Craftarr (mot de passe oublié…) ne change pas le journal de la base ouverte.
func TestCommandKeepsJournal(t *testing.T) {
	ctx := context.Background()
	for _, noWAL := range []bool{true, false} {
		path := filepath.Join(t.TempDir(), "craftarr.db")
		main, err := OpenWith(ctx, path, nil, Options{NoWAL: noWAL})
		if err != nil {
			t.Fatal(err)
		}
		var before, after string
		main.DB.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&before)
		cmd, err := OpenWith(ctx, path, nil, Options{KeepJournal: true})
		if err != nil {
			t.Fatal(err)
		}
		cmd.DB.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&after)
		if before != after {
			t.Errorf("journal %q devenu %q", before, after)
		}
		if _, err := main.CountUsers(ctx); err != nil {
			t.Errorf("lecture pendant la commande : %v", err)
		}
		cmd.Close()
		main.Close()
	}
}

func TestServerPortsAndSlugs(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	a := &Server{Name: "Ma Survie Été", Kind: "paper", RAMMB: 2048}
	b := &Server{Name: "ma survie ete", Kind: "vanilla", RAMMB: 2048}
	c := &Server{Name: "Créatif", Kind: "fabric", RAMMB: 2048, Port: 25566}
	for _, x := range []*Server{a, c, b} {
		if err := s.CreateServer(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	if a.Slug != "ma-survie-ete" || b.Slug != "ma-survie-ete-2" {
		t.Fatalf("slugs : %s %s", a.Slug, b.Slug)
	}
	if a.Port != 25565 || b.Port != 25567 { // 25566 est déjà pris par c
		t.Fatalf("ports : %d %d", a.Port, b.Port)
	}
	if err := s.CreateServer(ctx, &Server{Name: "x", Kind: "paper", RAMMB: 2048, Port: 25566}); !errors.Is(err, ErrPortTaken) {
		t.Fatalf("port en double : %v", err)
	}
	if err := s.DeleteServer(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	d := &Server{Name: "Ma survie été", Kind: "paper", RAMMB: 2048}
	if err := s.CreateServer(ctx, d); err != nil || d.Port != 25565 || d.Slug != "ma-survie-ete" {
		t.Fatalf("port et slug libérés : %v %d %s", err, d.Port, d.Slug)
	}
	list, _ := s.ListServers(ctx)
	if len(list) != 3 {
		t.Fatalf("%d serveurs listés", len(list))
	}
}

func TestMigrateIdempotent(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	v, err := s.Version(ctx)
	if err != nil || v < 1 {
		t.Fatalf("version %d, err %v", v, err)
	}
	if err := s.Migrate(ctx, nil); err != nil {
		t.Fatalf("une 2e migration doit être sans effet : %v", err)
	}
	var fk int
	s.DB.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Fatal("clés étrangères inactives")
	}
	var mode string
	s.DB.QueryRow(`PRAGMA journal_mode`).Scan(&mode)
	if mode != "wal" {
		t.Fatalf("journal_mode = %s, attendu wal", mode)
	}
}

func TestFirstAdminOnlyOnce(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = s.CreateFirstAdmin(ctx, &User{Username: "admin" + string(rune('a'+i)), PasswordHash: "x"})
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !errors.Is(err, ErrConflict) {
			t.Fatalf("erreur inattendue : %v", err)
		}
	}
	if n, _ := s.CountUsers(ctx); ok != 1 || n != 1 {
		t.Fatalf("attendu exactement 1 administrateur, %d créations réussies, %d comptes", ok, n)
	}
}

func TestUsernameCaseInsensitive(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.CreateUser(ctx, &User{Username: "Alix", PasswordHash: "x", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser(ctx, &User{Username: "alix", PasswordHash: "x", Role: "user"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("doublon à la casse près accepté : %v", err)
	}
	if u, err := s.UserByName(ctx, "ALIX"); err != nil || u.Username != "Alix" {
		t.Fatalf("recherche insensible à la casse : %v %v", u, err)
	}
}

func TestSessions(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u := &User{Username: "alix", PasswordHash: "x", Role: "admin"}
	s.CreateUser(ctx, u)
	now := Now()
	s.CreateSession(ctx, &Session{IDHash: "h1", UserID: u.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now + 1000})
	s.CreateSession(ctx, &Session{IDHash: "h2", UserID: u.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now - 1})
	if _, got, err := s.SessionUser(ctx, "h1", now); err != nil || got.ID != u.ID {
		t.Fatalf("session valide refusée : %v", err)
	}
	if _, _, err := s.SessionUser(ctx, "h2", now); !errors.Is(err, ErrNotFound) {
		t.Fatal("session expirée acceptée")
	}
	if n, _ := s.PurgeExpiredSessions(ctx, now); n != 1 {
		t.Fatalf("purge : %d supprimée(s), attendu 1", n)
	}
	s.DB.Exec(`UPDATE users SET disabled = 1`)
	if _, _, err := s.SessionUser(ctx, "h1", now); !errors.Is(err, ErrNotFound) {
		t.Fatal("session d'un compte désactivé acceptée")
	}
}

func TestGrants(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	s.CreateUser(ctx, &User{Username: "alix", PasswordHash: "x", Role: "admin"})
	u := &User{Username: "bob", PasswordHash: "x", Role: "user"}
	s.CreateUser(ctx, u)
	a, b := &Server{Name: "A", Kind: "paper", RAMMB: 1024}, &Server{Name: "B", Kind: "paper", RAMMB: 1024}
	s.CreateServer(ctx, a)
	s.CreateServer(ctx, b)
	if _, ok, err := s.ServerPerms(ctx, u.ID, a.ID); ok || err != nil {
		t.Fatal("droit inattendu")
	}
	if err := s.SetGrant(ctx, u.ID, a.ID, 5); err != nil {
		t.Fatal(err)
	}
	s.SetGrant(ctx, u.ID, a.ID, 7) // remplace
	s.SetGrant(ctx, u.ID, b.ID, 0)
	if p, ok, _ := s.ServerPerms(ctx, u.ID, a.ID); !ok || p != 7 {
		t.Fatalf("perms = %d %v", p, ok)
	}
	if ok, _ := s.CanAccessServer(ctx, u, b.ID); !ok {
		t.Fatal("lecture seule = accès")
	}
	if gs, _ := s.UserGrants(ctx, u.ID); len(gs) != 2 {
		t.Fatalf("grants = %+v", gs)
	}
	s.DeleteServer(ctx, b.ID)
	if gs, _ := s.UserGrants(ctx, u.ID); len(gs) != 1 || gs[0].ServerID != a.ID {
		t.Fatalf("serveur supprimé encore listé : %+v", gs)
	}
	s.DeleteGrant(ctx, u.ID, a.ID)
	if gs, _ := s.Grants(ctx, a.ID); len(gs) != 0 {
		t.Fatal("droit non retiré")
	}
	// suppression du compte : droits en cascade
	s.SetGrant(ctx, u.ID, a.ID, 1)
	if err := s.DeleteUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.ServerPerms(ctx, u.ID, a.ID); ok {
		t.Fatal("droit orphelin")
	}
}
