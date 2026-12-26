package store

import (
	"context"
	"database/sql"
	"errors"
)

type Backup struct {
	ID, ServerID, SnapshotID, Trigger, Note, CreatedBy string
	Root                                               string // dossier du serveur dans l'instantané (vide : dossier actuel)
	Files, BytesAdded, BytesTotal, DurationMS, PauseMS int64
	CreatedAt                                          int64
	Pinned                                             bool // jamais supprimée par la politique de conservation
}

const backupCols = `id, server_id, snapshot_id, trigger, files, bytes_added, bytes_total, duration_ms, pause_ms, note, coalesce(created_by, ''), created_at, root, pinned`

func scanBackup(sc interface{ Scan(...any) error }) (Backup, error) {
	var b Backup
	err := sc.Scan(&b.ID, &b.ServerID, &b.SnapshotID, &b.Trigger, &b.Files, &b.BytesAdded, &b.BytesTotal, &b.DurationMS, &b.PauseMS, &b.Note, &b.CreatedBy, &b.CreatedAt, &b.Root, &b.Pinned)
	return b, err
}

func (st *Store) InsertBackup(ctx context.Context, b *Backup) error {
	var by any
	if b.CreatedBy != "" {
		by = b.CreatedBy
	}
	_, err := st.DB.ExecContext(ctx, `INSERT INTO backups (`+"id, server_id, snapshot_id, trigger, files, bytes_added, bytes_total, duration_ms, pause_ms, note, created_by, created_at, root"+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.ServerID, b.SnapshotID, b.Trigger, b.Files, b.BytesAdded, b.BytesTotal, b.DurationMS, b.PauseMS, b.Note, by, b.CreatedAt, b.Root)
	return err
}

func (st *Store) Backups(ctx context.Context, serverID string) ([]Backup, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+backupCols+` FROM backups WHERE server_id = ? ORDER BY created_at DESC`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Backup{}
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BackupDates : date de chaque sauvegarde, par identifiant.
func (st *Store) BackupDates(ctx context.Context) (map[string]int64, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT id, created_at FROM backups`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

func (st *Store) BackupByID(ctx context.Context, serverID, id string) (Backup, error) {
	b, err := scanBackup(st.DB.QueryRowContext(ctx, `SELECT `+backupCols+` FROM backups WHERE server_id = ? AND id = ?`, serverID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// LastBackupAt : date de la dernière sauvegarde d'un serveur (0 s'il n'y en a pas).
func (st *Store) LastBackupAt(ctx context.Context, serverID string) (int64, error) {
	var at int64
	err := st.DB.QueryRowContext(ctx, `SELECT coalesce(max(created_at), 0) FROM backups WHERE server_id = ?`, serverID).Scan(&at)
	return at, err
}

// KeepBackups retire les lignes dont l'instantané n'existe plus dans le dépôt (après restic forget).
func (st *Store) KeepBackups(ctx context.Context, serverID string, snapshots map[string]bool) error {
	list, err := st.Backups(ctx, serverID)
	if err != nil {
		return err
	}
	return st.Tx(ctx, func(tx *sql.Tx) error {
		for _, b := range list {
			if !snapshots[b.SnapshotID] {
				if _, err := tx.ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, b.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// PinBackup épingle (ou libère) une sauvegarde.
func (st *Store) PinBackup(ctx context.Context, serverID, id string, on bool) error {
	res, err := st.DB.ExecContext(ctx, `UPDATE backups SET pinned = ? WHERE server_id = ? AND id = ?`, boolInt(on), serverID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (st *Store) DeleteBackup(ctx context.Context, id string) error {
	_, err := st.DB.ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, id)
	return err
}

type BackupPolicy struct {
	EveryHours, KeepLast, KeepDaily, KeepWeekly, KeepMonthly int
	BeforeUpdate                                             bool
}

var DefaultPolicy = BackupPolicy{EveryHours: 6, KeepLast: 10, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6, BeforeUpdate: true}

func (st *Store) Policy(ctx context.Context, serverID string) (BackupPolicy, error) {
	var p BackupPolicy
	err := st.DB.QueryRowContext(ctx, `SELECT every_hours, keep_last, keep_daily, keep_weekly, keep_monthly, before_update
		FROM backup_policies WHERE server_id = ?`, serverID).Scan(&p.EveryHours, &p.KeepLast, &p.KeepDaily, &p.KeepWeekly, &p.KeepMonthly, &p.BeforeUpdate)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultPolicy, nil
	}
	return p, err
}

func (st *Store) SetPolicy(ctx context.Context, serverID string, p BackupPolicy) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO backup_policies (server_id, every_hours, keep_last, keep_daily, keep_weekly, keep_monthly, before_update)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (server_id) DO UPDATE SET every_hours = excluded.every_hours, keep_last = excluded.keep_last,
		keep_daily = excluded.keep_daily, keep_weekly = excluded.keep_weekly, keep_monthly = excluded.keep_monthly, before_update = excluded.before_update`,
		serverID, p.EveryHours, p.KeepLast, p.KeepDaily, p.KeepWeekly, p.KeepMonthly, p.BeforeUpdate)
	return err
}
