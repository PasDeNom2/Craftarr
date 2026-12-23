package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

type AuditEntry struct {
	UserID string // vide pour une action anonyme (échec de connexion…)
	Actor  string
	Action string
	Target string
	IP     string
	Detail any // sérialisé en JSON si non nil
}

func (s *Store) Audit(ctx context.Context, e AuditEntry) error {
	var detail sql.NullString
	if e.Detail != nil {
		b, err := json.Marshal(e.Detail)
		if err != nil {
			return err
		}
		detail = sql.NullString{String: string(b), Valid: true}
	}
	var uid sql.NullString
	if e.UserID != "" {
		uid = sql.NullString{String: e.UserID, Valid: true}
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO audit_log (at, user_id, actor, action, target, ip, detail) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		Now(), uid, e.Actor, e.Action, e.Target, e.IP, detail)
	return err
}
