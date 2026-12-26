package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ---- profils d'installation ----

// Profile : installation mise de côté (dossier servers/<id>/profiles/<profil>/).
type Profile struct {
	ID, ServerID, Name, Kind, MCVersion string
	Pack                                Pack
	Installed                           []InstalledFile
	CreatedAt, LastUsedAt               int64
}

const profileCols = `id, server_id, name, kind, mc_version, pack, installed, created_at, last_used_at`

func scanProfile(sc interface{ Scan(...any) error }) (Profile, error) {
	var p Profile
	var pack, inst string
	err := sc.Scan(&p.ID, &p.ServerID, &p.Name, &p.Kind, &p.MCVersion, &pack, &inst, &p.CreatedAt, &p.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	json.Unmarshal([]byte(pack), &p.Pack)
	json.Unmarshal([]byte(inst), &p.Installed)
	return p, nil
}

func (st *Store) Profiles(ctx context.Context, serverID string) ([]Profile, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+profileCols+` FROM profiles WHERE server_id = ? ORDER BY last_used_at DESC, created_at DESC`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Profile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (st *Store) Profile(ctx context.Context, serverID, id string) (Profile, error) {
	return scanProfile(st.DB.QueryRowContext(ctx, `SELECT `+profileCols+` FROM profiles WHERE server_id = ? AND id = ?`, serverID, id))
}

func insertProfile(ctx context.Context, ex interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, p *Profile) error {
	pack, _ := json.Marshal(p.Pack)
	inst := []byte("[]")
	if len(p.Installed) > 0 {
		inst, _ = json.Marshal(p.Installed)
	}
	_, err := ex.ExecContext(ctx, `INSERT INTO profiles (`+profileCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.ServerID, p.Name, p.Kind, p.MCVersion, string(pack), string(inst), p.CreatedAt, p.LastUsedAt)
	return err
}

func (st *Store) InsertProfile(ctx context.Context, p *Profile) error {
	return insertProfile(ctx, st.DB, p)
}

func (st *Store) RenameProfile(ctx context.Context, serverID, id, name string) error {
	res, err := st.DB.ExecContext(ctx, `UPDATE profiles SET name = ? WHERE server_id = ? AND id = ?`, name, serverID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (st *Store) DeleteProfile(ctx context.Context, serverID, id string) error {
	_, err := st.DB.ExecContext(ctx, `DELETE FROM profiles WHERE server_id = ? AND id = ?`, serverID, id)
	return err
}

// SwapProfile enregistre un changement d'installation d'un bloc : le profil activé disparaît de la liste,
// l'installation précédente y entre (archived, facultatif), et les fichiers suivis et l'installation
// active du serveur prennent les valeurs du profil.
func (st *Store) SwapProfile(ctx context.Context, srv *Server, activated string, archived *Profile, installed []InstalledFile) error {
	return st.Tx(ctx, func(tx *sql.Tx) error {
		if activated != "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM profiles WHERE server_id = ? AND id = ?`, srv.ID, activated); err != nil {
				return err
			}
		}
		if archived != nil {
			if err := insertProfile(ctx, tx, archived); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM installed_files WHERE server_id = ?`, srv.ID); err != nil {
			return err
		}
		for _, f := range installed {
			if _, err := tx.ExecContext(ctx, `INSERT INTO installed_files (server_id, path, sha256, origin, source, project_id, version_id, name, version)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, srv.ID, f.Path, f.SHA256, f.Origin, f.Source, f.ProjectID, f.VersionID, f.Name, f.Version); err != nil {
				return err
			}
		}
		p := srv.Pack
		_, err := tx.ExecContext(ctx, `UPDATE servers SET kind = ?, mc_version = ?, source = ?, pack_id = ?, pack_version_id = ?, pack_name = ?,
			pack_version_name = ?, loader = ?, loader_version = ?, profile_name = ? WHERE id = ?`,
			srv.Kind, nullStr(srv.MCVersion), nullStr(p.Source), nullStr(p.ProjectID), nullStr(p.VersionID), nullStr(p.Name), nullStr(p.VersionName),
			nullStr(p.Loader), nullStr(p.LoaderVersion), srv.ProfileName, srv.ID)
		return err
	})
}

// ---- prégénération ----

type Pregen struct {
	ServerID     string
	Enabled      bool
	Radius       int
	Worlds       string // dimensions séparées par des virgules, dans l'ordre de génération
	PausePlayers bool
	Status       string
	Progress     float64
	WorldIndex   int
	ETA, Message string
	UpdatedAt    int64
}

// DefaultPregen : réglages proposés quand un serveur n'a encore rien configuré.
var DefaultPregen = Pregen{Radius: 3000, Worlds: "minecraft:overworld", PausePlayers: true}

const pregenCols = `server_id, enabled, radius, worlds, pause_players, status, progress, world_index, eta, message, updated_at`

func scanPregen(sc interface{ Scan(...any) error }) (Pregen, error) {
	var p Pregen
	var en, pp int
	err := sc.Scan(&p.ServerID, &en, &p.Radius, &p.Worlds, &pp, &p.Status, &p.Progress, &p.WorldIndex, &p.ETA, &p.Message, &p.UpdatedAt)
	p.Enabled, p.PausePlayers = en != 0, pp != 0
	return p, err
}

// PregenOf : configuration d'un serveur (valeurs par défaut s'il n'en a pas).
func (st *Store) PregenOf(ctx context.Context, serverID string) (Pregen, error) {
	p, err := scanPregen(st.DB.QueryRowContext(ctx, `SELECT `+pregenCols+` FROM pregen WHERE server_id = ?`, serverID))
	if errors.Is(err, sql.ErrNoRows) {
		d := DefaultPregen
		d.ServerID = serverID
		return d, nil
	}
	return p, err
}

// PregenEnabled : serveurs dont la prégénération est active.
func (st *Store) PregenEnabled(ctx context.Context) ([]Pregen, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+pregenCols+` FROM pregen WHERE enabled = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pregen
	for rows.Next() {
		p, err := scanPregen(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (st *Store) SavePregen(ctx context.Context, p *Pregen) error {
	p.UpdatedAt = Now()
	_, err := st.DB.ExecContext(ctx, `INSERT INTO pregen (`+pregenCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (server_id) DO UPDATE SET enabled = excluded.enabled, radius = excluded.radius, worlds = excluded.worlds,
		pause_players = excluded.pause_players, status = excluded.status, progress = excluded.progress, world_index = excluded.world_index,
		eta = excluded.eta, message = excluded.message, updated_at = excluded.updated_at`,
		p.ServerID, boolInt(p.Enabled), p.Radius, p.Worlds, boolInt(p.PausePlayers), p.Status, p.Progress, p.WorldIndex, p.ETA, p.Message, p.UpdatedAt)
	return err
}

// ---- envois hors site ----

type OffsiteRun struct {
	ID, ServerID, Kind, Status, Message string
	Copied                              int
	StartedAt, FinishedAt               int64
}

func (st *Store) StartOffsiteRun(ctx context.Context, serverID, kind string) (string, error) {
	id := NewID()
	_, err := st.DB.ExecContext(ctx, `INSERT INTO offsite_runs (id, server_id, kind, status, started_at) VALUES (?, ?, ?, 'running', ?)`,
		id, serverID, kind, Now())
	return id, err
}

func (st *Store) FinishOffsiteRun(ctx context.Context, id string, copied int, runErr error) error {
	status, msg := "success", ""
	if runErr != nil {
		status, msg = "failed", runErr.Error()
		if errors.Is(runErr, context.Canceled) {
			msg = "annulée"
		}
		if len(msg) > 500 {
			msg = msg[:500]
		}
	}
	_, err := st.DB.ExecContext(ctx, `UPDATE offsite_runs SET status = ?, copied = ?, message = ?, finished_at = ? WHERE id = ?`,
		status, copied, msg, Now(), id)
	return err
}

// OffsiteRuns : derniers envois d'un serveur (tous serveurs si serverID est vide).
func (st *Store) OffsiteRuns(ctx context.Context, serverID string, limit int) ([]OffsiteRun, error) {
	q := `SELECT id, server_id, kind, status, copied, message, started_at, coalesce(finished_at, 0) FROM offsite_runs`
	args := []any{}
	if serverID != "" {
		q += ` WHERE server_id = ?`
		args = append(args, serverID)
	}
	q += ` ORDER BY started_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := st.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OffsiteRun{}
	for rows.Next() {
		var r OffsiteRun
		if err := rows.Scan(&r.ID, &r.ServerID, &r.Kind, &r.Status, &r.Copied, &r.Message, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LastOffsiteSuccess : date du dernier envoi réussi d'un serveur (0 s'il n'y en a pas).
func (st *Store) LastOffsiteSuccess(ctx context.Context, serverID string) (int64, error) {
	var at int64
	err := st.DB.QueryRowContext(ctx, `SELECT coalesce(max(started_at), 0) FROM offsite_runs WHERE server_id = ? AND kind = 'send' AND status = 'success'`, serverID).Scan(&at)
	return at, err
}

// AbortOffsiteRuns : envois interrompus par un arrêt de Craftarr.
func (st *Store) AbortOffsiteRuns(ctx context.Context) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE offsite_runs SET status = 'failed', message = 'Interrompu par l''arrêt de Craftarr.', finished_at = ?
		WHERE status = 'running'`, Now())
	return err
}
