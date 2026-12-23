package store

import (
	"context"
	"database/sql"
	"errors"
)

type User struct {
	ID           string
	Username     string
	PasswordHash string
	Role         string
	Disabled     bool
	TOTP         bool  // double authentification active
	TOTPStep     int64 // dernier pas TOTP accepté
	CreatedAt    int64
	UpdatedAt    int64
}

const userCols = `id, username, password_hash, role, disabled, totp_enabled, totp_step, created_at, updated_at`

// userColsU : mêmes colonnes, préfixées par l'alias « u » (jointures).
const userColsU = `u.id, u.username, u.password_hash, u.role, u.disabled, u.totp_enabled, u.totp_step, u.created_at, u.updated_at`

// userDest : destinations de Scan pour userCols ; finish convertit les booléens.
func userDest(u *User) (dest []any, finish func()) {
	var disabled, totp int64
	return []any{&u.ID, &u.Username, &u.PasswordHash, &u.Role, &disabled, &totp, &u.TOTPStep, &u.CreatedAt, &u.UpdatedAt},
		func() { u.Disabled, u.TOTP = disabled != 0, totp != 0 }
}

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	dest, finish := userDest(&u)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	finish()
	return &u, nil
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) UserByName(ctx context.Context, username string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = ?`, username))
}

func (s *Store) UserByID(ctx context.Context, id string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// ErrConflict signale une contrainte d'unicité violée (nom déjà pris…).
var ErrConflict = errors.New("déjà existant")

func (s *Store) CreateUser(ctx context.Context, u *User) error {
	now := Now()
	if u.ID == "" {
		u.ID = NewID()
	}
	u.CreatedAt, u.UpdatedAt = now, now
	_, err := s.DB.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, role, disabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, u.ID, u.Username, u.PasswordHash, u.Role, boolInt(u.Disabled), now, now)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// CreateFirstAdmin crée le compte administrateur seulement si la table est vide, de façon atomique :
// deux requêtes d'initialisation simultanées ne peuvent pas créer deux administrateurs.
func (s *Store) CreateFirstAdmin(ctx context.Context, u *User) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrConflict
		}
		now := Now()
		u.ID, u.Role, u.CreatedAt, u.UpdatedAt = NewID(), "admin", now, now
		_, err := tx.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, role, disabled, created_at, updated_at)
			VALUES (?, ?, ?, 'admin', 0, ?, ?)`, u.ID, u.Username, u.PasswordHash, now, now)
		return err
	})
}

func (s *Store) SetPassword(ctx context.Context, userID, hash string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, Now(), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
