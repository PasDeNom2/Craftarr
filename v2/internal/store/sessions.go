package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type Session struct {
	IDHash     string
	UserID     string
	CreatedAt  int64
	LastSeenAt int64
	ExpiresAt  int64
	IP         string
	UserAgent  string
}

func (s *Store) CreateSession(ctx context.Context, se *Session) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO auth_sessions (id_hash, user_id, created_at, last_seen_at, expires_at, ip, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, se.IDHash, se.UserID, se.CreatedAt, se.LastSeenAt, se.ExpiresAt, se.IP, truncate(se.UserAgent, 256))
	return err
}

// SessionUser renvoie la session valide (non expirée) et son utilisateur actif.
func (s *Store) SessionUser(ctx context.Context, idHash string, now int64) (*Session, *User, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT s.id_hash, s.user_id, s.created_at, s.last_seen_at, s.expires_at, s.ip, s.user_agent,
		`+userColsU+`
		FROM auth_sessions s JOIN users u ON u.id = s.user_id
		WHERE s.id_hash = ? AND s.expires_at > ? AND u.disabled = 0`, idHash, now)
	var se Session
	var u User
	ud, finish := userDest(&u)
	err := row.Scan(append([]any{&se.IDHash, &se.UserID, &se.CreatedAt, &se.LastSeenAt, &se.ExpiresAt, &se.IP, &se.UserAgent}, ud...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	finish()
	return &se, &u, nil
}

// TouchSession prolonge une session (expiration glissante).
func (s *Store) TouchSession(ctx context.Context, idHash string, lastSeen, expires int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE auth_sessions SET last_seen_at = ?, expires_at = ? WHERE id_hash = ?`, lastSeen, expires, idHash)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, idHash string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM auth_sessions WHERE id_hash = ?`, idHash)
	return err
}

// DeleteUserSessions révoque toutes les sessions d'un utilisateur (changement de mot de passe…).
func (s *Store) DeleteUserSessions(ctx context.Context, userID string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM auth_sessions WHERE user_id = ?`, userID)
	return err
}

// PurgeExpiredSessions supprime les sessions expirées ; renvoie le nombre de lignes supprimées.
func (s *Store) PurgeExpiredSessions(ctx context.Context, now int64) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM auth_sessions WHERE expires_at <= ?`, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
