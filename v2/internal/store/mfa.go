package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// ---- double authentification ----

// EnableTOTP active la double authentification avec ses codes de secours (empreintes) et le dernier pas
// accepté (le code qui a servi à l'activation ne peut pas resservir).
func (s *Store) EnableTOTP(ctx context.Context, userID string, step int64, hashes []string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_enabled = 1, totp_step = ?, updated_at = ? WHERE id = ?`, step, Now(), userID); err != nil {
			return err
		}
		return replaceCodes(ctx, tx, userID, hashes)
	})
}

// DisableTOTP retire la double authentification, son secret et ses codes de secours.
func (s *Store) DisableTOTP(ctx context.Context, userID string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_enabled = 0, totp_step = 0, updated_at = ? WHERE id = ?`, Now(), userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM secrets WHERE owner IN ('totp', 'totp-pending') AND name = ?`, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID)
		return err
	})
}

func replaceCodes(ctx context.Context, tx *sql.Tx, userID string, hashes []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO recovery_codes (user_id, hash) VALUES (?, ?)`, userID, h); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, hashes []string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error { return replaceCodes(ctx, tx, userID, hashes) })
}

// AcceptTOTPStep enregistre le pas utilisé ; faux si un pas égal ou plus récent l'a déjà été (rejeu,
// y compris entre deux requêtes simultanées).
func (s *Store) AcceptTOTPStep(ctx context.Context, userID string, step int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET totp_step = ? WHERE id = ? AND totp_step < ?`, step, userID, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// UseRecoveryCode consomme un code de secours ; faux s'il n'existe pas (ou plus).
func (s *Store) UseRecoveryCode(ctx context.Context, userID, hash string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ? AND hash = ?`, userID, hash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// ---- journal d'activité ----

type AuditRow struct {
	ID     int64
	At     int64
	UserID string
	Actor  string
	Action string
	Target string
	IP     string
	Detail string // JSON brut ou ""
}

// AuditQuery : filtres du journal (tous facultatifs). Before : pagination par id décroissant.
type AuditQuery struct {
	UserID string   // entrées de ce compte uniquement
	Actor  string   // nom affiché, exact (insensible à la casse)
	Action []string // préfixes d'action (« server. », « auth.login »…)
	Target string   // cible exacte (slug d'un serveur…)
	Text   string   // recherche dans l'acteur, l'action, la cible et le détail
	From   int64    // ms inclus
	To     int64    // ms exclus
	Before int64    // id exclu
	Limit  int
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (s *Store) AuditLog(ctx context.Context, q AuditQuery) ([]AuditRow, error) {
	where, args := []string{"1 = 1"}, []any{}
	add := func(cond string, a ...any) { where = append(where, cond); args = append(args, a...) }
	if q.UserID != "" {
		add("user_id = ?", q.UserID)
	}
	if q.Actor != "" {
		add("actor = ? COLLATE NOCASE", q.Actor)
	}
	if len(q.Action) > 0 {
		var ors []string
		for _, p := range q.Action {
			ors = append(ors, `action LIKE ? ESCAPE '\'`)
			args = append(args, likeEscape(p)+"%")
		}
		where = append(where, "("+strings.Join(ors, " OR ")+")")
	}
	if q.Target != "" {
		add("target = ?", q.Target)
	}
	if q.Text != "" {
		t := "%" + likeEscape(q.Text) + "%"
		add(`(actor LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\' OR target LIKE ? ESCAPE '\' OR coalesce(detail, '') LIKE ? ESCAPE '\')`, t, t, t, t)
	}
	if q.From > 0 {
		add("at >= ?", q.From)
	}
	if q.To > 0 {
		add("at < ?", q.To)
	}
	if q.Before > 0 {
		add("id < ?", q.Before)
	}
	if q.Limit <= 0 || q.Limit > 10_000 {
		q.Limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, at, coalesce(user_id, ''), actor, action, target, ip, coalesce(detail, '')
		FROM audit_log WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ?`, append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditRow{}
	for rows.Next() {
		var r AuditRow
		if err := rows.Scan(&r.ID, &r.At, &r.UserID, &r.Actor, &r.Action, &r.Target, &r.IP, &r.Detail); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AuditFacets : acteurs et familles d'actions présents (pour les filtres de l'interface).
func (s *Store) AuditFacets(ctx context.Context, userID string) (actors, families []string, err error) {
	where, args := "", []any{}
	if userID != "" {
		where, args = " WHERE user_id = ?", []any{userID}
	}
	actors, families = []string{}, []string{}
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT actor FROM audit_log`+where+` ORDER BY actor COLLATE NOCASE LIMIT 200`, args...)
	if err != nil {
		return
	}
	for rows.Next() {
		var a string
		rows.Scan(&a)
		actors = append(actors, a)
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT DISTINCT substr(action, 1, instr(action || '.', '.') - 1) FROM audit_log`+where+` ORDER BY 1`, args...)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var f string
		rows.Scan(&f)
		families = append(families, f)
	}
	err = rows.Err()
	return
}

// DetailText : détail JSON rendu lisible (chaîne simple sans guillemets).
func (r AuditRow) DetailText() string {
	var s string
	if json.Unmarshal([]byte(r.Detail), &s) == nil {
		return s
	}
	return r.Detail
}
