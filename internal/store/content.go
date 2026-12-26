package store

import (
	"context"
	"database/sql"
	"errors"
)

// ---- cache adressé par contenu ----

type Blob struct {
	SHA256, SHA1, SHA512, URL string
	Size                      int64
}

// BlobByHash retrouve un fichier du cache par l'une de ses empreintes (sha512, sha1 ou sha256).
func (st *Store) BlobByHash(ctx context.Context, sha512, sha1, sha256 string) (*Blob, error) {
	var b Blob
	err := st.DB.QueryRowContext(ctx, `SELECT sha256, sha1, sha512, url, size FROM blobs
		WHERE (? != '' AND sha512 = ?) OR (? != '' AND sha1 = ?) OR (? != '' AND sha256 = ?) LIMIT 1`,
		sha512, sha512, sha1, sha1, sha256, sha256).Scan(&b.SHA256, &b.SHA1, &b.SHA512, &b.URL, &b.Size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &b, err
}

func (st *Store) PutBlob(ctx context.Context, b *Blob) error {
	now := Now()
	_, err := st.DB.ExecContext(ctx, `INSERT INTO blobs (sha256, size, sha1, sha512, url, created_at, last_used) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (sha256) DO UPDATE SET last_used = excluded.last_used, url = CASE WHEN blobs.url = '' THEN excluded.url ELSE blobs.url END`,
		b.SHA256, b.Size, b.SHA1, b.SHA512, b.URL, now, now)
	return err
}

func (st *Store) TouchBlobs(ctx context.Context, sha256s []string) error {
	return st.Tx(ctx, func(tx *sql.Tx) error {
		now := Now()
		for _, h := range sha256s {
			if _, err := tx.ExecContext(ctx, `UPDATE blobs SET last_used = ? WHERE sha256 = ?`, now, h); err != nil {
				return err
			}
		}
		return nil
	})
}

// UnusedBlobs : fichiers du cache absents de tous les serveurs et profils, inutilisés depuis before.
func (st *Store) UnusedBlobs(ctx context.Context, before int64) ([]Blob, error) {
	return st.blobs(ctx, `SELECT sha256, size FROM blobs WHERE last_used < ?
		AND sha256 NOT IN (SELECT i.sha256 FROM installed_files i JOIN servers s ON s.id = i.server_id WHERE s.deleted_at IS NULL)
		AND sha256 NOT IN (SELECT coalesce(json_extract(j.value, '$.SHA256'), '') FROM profiles p, json_each(p.installed) j)`, before)
}

func (st *Store) blobs(ctx context.Context, query string, arg any) ([]Blob, error) {
	rows, err := st.DB.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Blob
	for rows.Next() {
		var b Blob
		if err := rows.Scan(&b.SHA256, &b.Size); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (st *Store) DeleteBlob(ctx context.Context, sha256 string) error {
	_, err := st.DB.ExecContext(ctx, `DELETE FROM blobs WHERE sha256 = ?`, sha256)
	return err
}

// CacheStats : nombre de fichiers et taille du cache.
func (st *Store) CacheStats(ctx context.Context) (files int, size int64, err error) {
	err = st.DB.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM blobs`).Scan(&files, &size)
	return
}

// BigBlobs : fichiers du cache d'au moins min octets.
func (st *Store) BigBlobs(ctx context.Context, min int64) ([]Blob, error) {
	return st.blobs(ctx, `SELECT sha256, size FROM blobs WHERE size >= ?`, min)
}

// ---- fichiers installés ----

type InstalledFile struct {
	Path, SHA256, Origin, Source, ProjectID, VersionID, Name, Version string
}

// ProjectNames : noms des projets installés et des modpacks des serveurs, supprimés compris (« source:projet » → nom).
func (st *Store) ProjectNames(ctx context.Context) (map[string]string, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT source || ':' || project_id, name FROM installed_files WHERE project_id != '' AND name != ''
		UNION SELECT source || ':' || pack_id, pack_name FROM servers WHERE pack_id != '' AND pack_name != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, n string
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

func (st *Store) InstalledFiles(ctx context.Context, serverID string) ([]InstalledFile, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT path, sha256, origin, source, project_id, version_id, name, version
		FROM installed_files WHERE server_id = ? ORDER BY path`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InstalledFile
	for rows.Next() {
		var f InstalledFile
		if err := rows.Scan(&f.Path, &f.SHA256, &f.Origin, &f.Source, &f.ProjectID, &f.VersionID, &f.Name, &f.Version); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ReplaceInstalled applique un changement d'un bloc : retire les chemins remove, enregistre put.
func (st *Store) ReplaceInstalled(ctx context.Context, serverID string, remove []string, put []InstalledFile) error {
	return st.Tx(ctx, func(tx *sql.Tx) error {
		for _, p := range remove {
			if _, err := tx.ExecContext(ctx, `DELETE FROM installed_files WHERE server_id = ? AND path = ?`, serverID, p); err != nil {
				return err
			}
		}
		for _, f := range put {
			if _, err := tx.ExecContext(ctx, `INSERT INTO installed_files (server_id, path, sha256, origin, source, project_id, version_id, name, version)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (server_id, path) DO UPDATE SET sha256 = excluded.sha256, origin = excluded.origin,
				source = excluded.source, project_id = excluded.project_id, version_id = excluded.version_id, name = excluded.name, version = excluded.version`,
				serverID, f.Path, f.SHA256, f.Origin, f.Source, f.ProjectID, f.VersionID, f.Name, f.Version); err != nil {
				return err
			}
		}
		return nil
	})
}

// RenameInstalled suit un fichier renommé (activation / désactivation d'un mod).
func (st *Store) RenameInstalled(ctx context.Context, serverID, from, to string) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE installed_files SET path = ? WHERE server_id = ? AND path = ?`, to, serverID, from)
	return err
}

// ---- tâches ----

type Task struct {
	ID, ServerID, Kind, Title, State, Phase, Error, CreatedBy string
	Progress                                                  float64
	Done, Total                                               int64
	Result                                                    string
	CreatedAt, StartedAt, FinishedAt                          int64
}

const taskCols = `id, coalesce(server_id, ''), kind, title, state, phase, coalesce(error, ''), coalesce(created_by, ''), progress, bytes_done, bytes_total,
	coalesce(result, ''), created_at, coalesce(started_at, 0), coalesce(finished_at, 0)`

func scanTask(row interface{ Scan(...any) error }) (*Task, error) {
	var t Task
	err := row.Scan(&t.ID, &t.ServerID, &t.Kind, &t.Title, &t.State, &t.Phase, &t.Error, &t.CreatedBy, &t.Progress, &t.Done, &t.Total,
		&t.Result, &t.CreatedAt, &t.StartedAt, &t.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &t, err
}

func (st *Store) InsertTask(ctx context.Context, t *Task) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO tasks (id, server_id, kind, title, state, phase, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, nullStr(t.ServerID), t.Kind, t.Title, t.State, t.Phase, nullStr(t.CreatedBy), t.CreatedAt)
	return err
}

// SaveTask enregistre l'état courant (appelé aux changements de phase et à la fin, pas à chaque octet).
func (st *Store) SaveTask(ctx context.Context, t *Task) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE tasks SET state = ?, phase = ?, progress = ?, bytes_done = ?, bytes_total = ?, error = ?, result = ?,
		started_at = ?, finished_at = ? WHERE id = ?`,
		t.State, t.Phase, t.Progress, t.Done, t.Total, nullStr(t.Error), nullStr(t.Result), nullInt(t.StartedAt), nullInt(t.FinishedAt), t.ID)
	return err
}

func (st *Store) TaskByID(ctx context.Context, id string) (*Task, error) {
	return scanTask(st.DB.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id = ?`, id))
}

// RecentTasks : tâches d'un serveur, les plus récentes d'abord.
func (st *Store) RecentTasks(ctx context.Context, serverID string, limit int) ([]*Task, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE server_id = ? ORDER BY created_at DESC LIMIT ?`, serverID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AbortUnfinishedTasks : au démarrage, une tâche restée « en cours » a été interrompue par l'arrêt de Craftarr.
func (st *Store) AbortUnfinishedTasks(ctx context.Context, reason string) (int64, error) {
	res, err := st.DB.ExecContext(ctx, `UPDATE tasks SET state = 'failed', error = ?, finished_at = ? WHERE state IN ('queued', 'running')`, reason, Now())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---- secrets (chiffrés par l'appelant) ----

func (st *Store) PutSecret(ctx context.Context, owner, name string, nonce, ciphertext []byte) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO secrets (owner, name, nonce, ciphertext, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (owner, name) DO UPDATE SET nonce = excluded.nonce, ciphertext = excluded.ciphertext, updated_at = excluded.updated_at`,
		owner, name, nonce, ciphertext, Now())
	return err
}

func (st *Store) Secret(ctx context.Context, owner, name string) (nonce, ciphertext []byte, err error) {
	err = st.DB.QueryRowContext(ctx, `SELECT nonce, ciphertext FROM secrets WHERE owner = ? AND name = ?`, owner, name).Scan(&nonce, &ciphertext)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

func (st *Store) DeleteSecret(ctx context.Context, owner, name string) error {
	_, err := st.DB.ExecContext(ctx, `DELETE FROM secrets WHERE owner = ? AND name = ?`, owner, name)
	return err
}

func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}
