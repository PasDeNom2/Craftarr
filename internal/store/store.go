// Package store gère la base SQLite (pilote pur Go, sans cgo) et ses migrations versionnées.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNotFound est renvoyée quand une ligne attendue n'existe pas.
var ErrNotFound = errors.New("introuvable")

// ErrV1Database signale une base de Craftarr v1, que la v2 refuse de modifier.
var ErrV1Database = errors.New("base de données de Craftarr v1")

// refuseV1 inspecte une base existante en lecture seule, avant toute écriture (pragmas compris).
// La v1 a son propre système de migrations (table schema_migrations) : la v2 ne doit jamais y toucher.
func refuseV1(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err != nil {
		return nil // pas encore de base : elle sera créée
	}
	// immutable : lecture du seul fichier principal, sans verrou ni index WAL (-shm) ; rien n'est écrit
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&immutable=1")
	if err != nil {
		return err
	}
	defer db.Close()
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&n); err != nil {
		return fmt.Errorf("lecture de %s : %w", path, err)
	}
	if n > 0 {
		return fmt.Errorf("%s appartient à Craftarr v1 et n'a pas été modifiée ; utilisez un dossier de données vide pour la v2 (pour reprendre ses données : craftarr import-v1) : %w", path, ErrV1Database)
	}
	return nil
}

// leaveWAL repasse une base existante du WAL au journal classique, sans perte : en verrouillage
// exclusif, SQLite lit le WAL sans index partagé, l'intègre au fichier principal puis le supprime.
// L'index -shm, périmé et illisible sur ces montages, est retiré d'abord (SQLite le reconstruirait).
func leaveWAL(ctx context.Context, path string) error {
	if _, err := os.Stat(path + "-wal"); err != nil {
		return nil // pas de WAL en attente
	}
	if err := os.Remove(path + "-shm"); err != nil && !os.IsNotExist(err) {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=locking_mode(EXCLUSIVE)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var mode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode=DELETE`).Scan(&mode); err != nil {
		return fmt.Errorf("sortie du mode WAL : %w", err)
	}
	if mode != "delete" {
		return fmt.Errorf("sortie du mode WAL : journal %q", mode)
	}
	return nil
}

type Store struct {
	DB *sql.DB
}

// Options d'ouverture de la base.
type Options struct {
	// NoWAL : journal classique au lieu du WAL. Le WAL partage un index en mémoire (fichier -shm projeté
	// en mémoire) que les dossiers d'un hôte Windows montés dans Docker Desktop ne gèrent pas : la base
	// devient illisible à la réouverture (SQLITE_IOERR_IN_PAGE).
	NoWAL bool
	// KeepJournal : garde le journal déjà choisi par le fichier. Pour les commandes lancées à côté de Craftarr en
	// marche : changer de journal sous ses pieds bloquerait toutes ses lectures (SQLITE_BUSY).
	KeepJournal bool
}

// Open ouvre (et crée au besoin) la base, applique les pragmas puis les migrations en attente.
func Open(ctx context.Context, path string, log *slog.Logger) (*Store, error) {
	return OpenWith(ctx, path, log, Options{})
}

func OpenWith(ctx context.Context, path string, log *slog.Logger, opt Options) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("dossier de la base : %w", err)
	}
	if err := refuseV1(ctx, path); err != nil {
		return nil, err
	}
	journal := []string{"journal_mode(WAL)", "synchronous(NORMAL)"} // lecteurs concurrents ; NORMAL est sûr en WAL
	if opt.KeepJournal {
		journal = []string{"synchronous(FULL)"}
	} else if opt.NoWAL {
		if err := leaveWAL(ctx, path); err != nil {
			return nil, err
		}
		journal = []string{"journal_mode(DELETE)", "synchronous(FULL)"}
	}
	q := url.Values{}
	for _, p := range append(journal, "foreign_keys(ON)", "busy_timeout(5000)", "temp_store(MEMORY)") {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate") // évite les erreurs SQLITE_BUSY sur les transactions d'écriture
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	// Une connexion d'écriture suffit ; quelques lecteurs en parallèle grâce au WAL.
	db.SetMaxOpenConns(4)
	db.SetConnMaxIdleTime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ouverture de %s : %w", path, err)
	}
	s := &Store{DB: db}
	if err := s.Migrate(ctx, log); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Migrate applique les migrations embarquées qui ne l'ont pas encore été.
func (s *Store) Migrate(ctx context.Context, log *slog.Logger) error {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, s.DB, sub)
	if err != nil {
		return fmt.Errorf("migrations : %w", err)
	}
	res, err := p.Up(ctx)
	if err != nil {
		return fmt.Errorf("migrations : %w", err)
	}
	for _, r := range res {
		if log != nil {
			log.Info("migration appliquée", "version", r.Source.Version, "fichier", filepath.Base(r.Source.Path), "durée", r.Duration)
		}
	}
	return nil
}

// Version renvoie la version de schéma courante.
func (s *Store) Version(ctx context.Context) (int64, error) {
	sub, _ := fs.Sub(migrations, "migrations")
	p, err := goose.NewProvider(goose.DialectSQLite3, s.DB, sub)
	if err != nil {
		return 0, err
	}
	return p.GetDBVersion(ctx)
}

func (s *Store) Close() error { return s.DB.Close() }

// Now renvoie l'instant courant en epoch ms (format de tous les horodatages de la base).
func Now() int64 { return time.Now().UnixMilli() }

// NewID renvoie un identifiant aléatoire de 128 bits en hexadécimal.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

// Tx exécute fn dans une transaction et la valide si fn ne renvoie pas d'erreur.
func (s *Store) Tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
