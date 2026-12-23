package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ---- droits par serveur ----

// ServerPerms : droits d'un compte non administrateur sur un serveur ; ok = false sans aucun droit.
func (s *Store) ServerPerms(ctx context.Context, userID, serverID string) (perms int64, ok bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT perms FROM server_grants WHERE user_id = ? AND server_id = ?`, userID, serverID).Scan(&perms)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return perms, err == nil, err
}

type Grant struct {
	UserID   string
	Username string
	ServerID string
	Perms    int64
}

// Grants : droits accordés sur un serveur (comptes actifs ou non).
func (s *Store) Grants(ctx context.Context, serverID string) ([]Grant, error) {
	return s.grants(ctx, `WHERE g.server_id = ? ORDER BY u.username`, serverID)
}

// UserGrants : serveurs (non supprimés) auxquels un compte a accès.
func (s *Store) UserGrants(ctx context.Context, userID string) ([]Grant, error) {
	return s.grants(ctx, `WHERE g.user_id = ? ORDER BY g.server_id`, userID)
}

func (s *Store) grants(ctx context.Context, where string, arg string) ([]Grant, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT g.user_id, u.username, g.server_id, g.perms FROM server_grants g
		JOIN users u ON u.id = g.user_id JOIN servers sv ON sv.id = g.server_id AND sv.deleted_at IS NULL `+where, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		if err := rows.Scan(&g.UserID, &g.Username, &g.ServerID, &g.Perms); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SetGrant crée ou remplace les droits d'un compte sur un serveur.
func (s *Store) SetGrant(ctx context.Context, userID, serverID string, perms int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO server_grants (user_id, server_id, perms) VALUES (?, ?, ?)
		ON CONFLICT (user_id, server_id) DO UPDATE SET perms = excluded.perms`, userID, serverID, perms)
	return err
}

func (s *Store) DeleteGrant(ctx context.Context, userID, serverID string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM server_grants WHERE user_id = ? AND server_id = ?`, userID, serverID)
	return err
}

// ---- comptes ----

func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY role, username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// ErrLastAdmin : l'opération laisserait Craftarr sans administrateur actif.
var ErrLastAdmin = errors.New("dernier administrateur actif")

// UpdateUser change le rôle et l'état d'un compte. Refuse de retirer le dernier administrateur actif ;
// désactiver un compte ferme ses sessions.
func (s *Store) UpdateUser(ctx context.Context, id, role string, disabled bool) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, disabled = ?, updated_at = ? WHERE id = ?`, role, boolInt(disabled), Now(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if err := needAdmin(ctx, tx); err != nil {
			return err
		}
		if disabled {
			_, err = tx.ExecContext(ctx, `DELETE FROM auth_sessions WHERE user_id = ?`, id)
		}
		return err
	})
}

// DeleteUser supprime un compte, ses sessions, ses clés et ses droits (cascade).
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return needAdmin(ctx, tx)
	})
}

func needAdmin(ctx context.Context, tx *sql.Tx) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrLastAdmin
	}
	return nil
}

// ---- clés d'API ----

type APIKey struct {
	ID         string
	UserID     string
	Name       string
	Prefix     string
	ReadOnly   bool
	CreatedAt  int64
	LastUsedAt int64
	ExpiresAt  int64    // 0 = jamais
	Servers    []string // serveurs accessibles ; vide = tous ceux du compte
}

const keyCols = `id, user_id, name, prefix, read_only, created_at, coalesce(last_used_at, 0), coalesce(expires_at, 0), servers`

func keyDest(k *APIKey) (dest []any, finish func()) {
	var ro int64
	var srv string
	return []any{&k.ID, &k.UserID, &k.Name, &k.Prefix, &ro, &k.CreatedAt, &k.LastUsedAt, &k.ExpiresAt, &srv},
		func() {
			k.ReadOnly, k.Servers = ro != 0, []string{}
			json.Unmarshal([]byte(srv), &k.Servers)
		}
}

func scanKey(row interface{ Scan(...any) error }) (*APIKey, error) {
	var k APIKey
	dest, finish := keyDest(&k)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	finish()
	return &k, nil
}

func jsonList(v []string) string {
	if len(v) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// MaxKeys : clés d'API par compte.
const MaxKeys = 20

func (s *Store) CreateAPIKey(ctx context.Context, k *APIKey, hash string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM api_keys WHERE user_id = ?`, k.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxKeys {
			return ErrConflict
		}
		k.ID, k.CreatedAt = NewID(), Now()
		_, err := tx.ExecContext(ctx, `INSERT INTO api_keys (id, user_id, name, prefix, key_hash, read_only, created_at, expires_at, servers)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, k.ID, k.UserID, k.Name, k.Prefix, hash, boolInt(k.ReadOnly), k.CreatedAt, nullInt(k.ExpiresAt), jsonList(k.Servers))
		return err
	})
}

func (s *Store) APIKeys(ctx context.Context, userID string) ([]APIKey, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+keyCols+` FROM api_keys WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAPIKey(ctx context.Context, userID, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// APIKeyUser : clé valide (non expirée) et son compte actif. Met à jour la dernière utilisation au plus
// une fois par minute.
func (s *Store) APIKeyUser(ctx context.Context, hash string, now int64) (*APIKey, *User, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT k.id, k.user_id, k.name, k.prefix, k.read_only, k.created_at,
		coalesce(k.last_used_at, 0), coalesce(k.expires_at, 0), k.servers, `+userColsU+`
		FROM api_keys k JOIN users u ON u.id = k.user_id
		WHERE k.key_hash = ? AND (k.expires_at IS NULL OR k.expires_at > ?) AND u.disabled = 0`, hash, now)
	var k APIKey
	var u User
	kd, kf := keyDest(&k)
	ud, uf := userDest(&u)
	err := row.Scan(append(kd, ud...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	kf()
	uf()
	if now-k.LastUsedAt > 60_000 {
		_, err = s.DB.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, now, k.ID)
	}
	return &k, &u, err
}
