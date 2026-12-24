package store

import (
	"context"
	"encoding/json"
	"strings"
)

type PlayerEvent struct {
	ID           int64
	At           int64
	Type, Detail string
	Data         json.RawMessage
}

func (st *Store) AddPlayerEvent(ctx context.Context, serverID, name string, e PlayerEvent) (int64, error) {
	if e.Data == nil {
		e.Data = json.RawMessage("{}")
	}
	res, err := st.DB.ExecContext(ctx, `INSERT INTO player_events (server_id, name, at, type, detail, data) VALUES (?, ?, ?, ?, ?, ?)`,
		serverID, name, e.At, e.Type, e.Detail, string(e.Data))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (st *Store) SetPlayerEventData(ctx context.Context, id int64, data json.RawMessage) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE player_events SET data = ? WHERE id = ?`, string(data), id)
	return err
}

// PlayerEventFilter : Before/BeforeID forment le curseur (exclu) ; Until est une date incluse.
type PlayerEventFilter struct {
	Types            []string
	Query            string
	Until            int64
	Before, BeforeID int64
	Limit            int
}

// PlayerEvents : du plus récent au plus ancien.
func (st *Store) PlayerEvents(ctx context.Context, serverID, name string, f PlayerEventFilter) ([]PlayerEvent, error) {
	q, args := `SELECT id, at, type, detail, data FROM player_events WHERE server_id = ? AND name = ?`, []any{serverID, name}
	if len(f.Types) > 0 {
		q += ` AND type IN (?` + strings.Repeat(", ?", len(f.Types)-1) + `)`
		for _, t := range f.Types {
			args = append(args, t)
		}
	}
	if f.Query != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Query) + "%"
		q += ` AND (detail LIKE ? ESCAPE '\' OR data LIKE ? ESCAPE '\')`
		args = append(args, like, like)
	}
	if f.Until > 0 {
		q += ` AND at <= ?`
		args = append(args, f.Until)
	}
	if f.BeforeID > 0 {
		q += ` AND (at, id) < (?, ?)`
		args = append(args, f.Before, f.BeforeID)
	}
	rows, err := st.DB.QueryContext(ctx, q+` ORDER BY at DESC, id DESC LIMIT ?`, append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlayerEvent{}
	for rows.Next() {
		var e PlayerEvent
		var data string
		if err := rows.Scan(&e.ID, &e.At, &e.Type, &e.Detail, &data); err != nil {
			return nil, err
		}
		e.Data = json.RawMessage(data)
		out = append(out, e)
	}
	return out, rows.Err()
}

// PlayerEventCounts : nombre d'événements par type, et date du premier.
func (st *Store) PlayerEventCounts(ctx context.Context, serverID, name string) (map[string]int, int64, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT type, count(*), min(at) FROM player_events WHERE server_id = ? AND name = ? GROUP BY type`, serverID, name)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, first := map[string]int{}, int64(0)
	for rows.Next() {
		var t string
		var n int
		var at int64
		if err := rows.Scan(&t, &n, &at); err != nil {
			return nil, 0, err
		}
		out[t] = n
		if first == 0 || at < first {
			first = at
		}
	}
	return out, first, rows.Err()
}

// OpenPlayerSessions : joueurs dont la dernière arrivée n'est suivie d'aucun départ, avec l'heure d'arrivée.
func (st *Store) OpenPlayerSessions(ctx context.Context, serverID string) (map[string]int64, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT name, max(at) FILTER (WHERE type = 'join') j FROM player_events
		WHERE server_id = ? AND type IN ('join', 'leave') GROUP BY name
		HAVING j IS NOT NULL AND j > coalesce(max(at) FILTER (WHERE type = 'leave'), 0)`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var n string
		var at int64
		if err := rows.Scan(&n, &at); err != nil {
			return nil, err
		}
		out[n] = at
	}
	return out, rows.Err()
}

// PlayerLogMark : heure du dernier événement lu dans la console. Les lignes plus anciennes sont déjà enregistrées.
func (st *Store) PlayerLogMark(ctx context.Context, serverID string) (at int64, err error) {
	err = st.DB.QueryRowContext(ctx, `SELECT coalesce(max(at), 0) FROM player_events WHERE server_id = ? AND type != 'admin'`, serverID).Scan(&at)
	return at, err
}

func (st *Store) PutPlayerSnapshot(ctx context.Context, serverID, name string, at int64, stats []byte) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO player_snapshots (server_id, name, at, stats) VALUES (?, ?, ?, ?)
		ON CONFLICT (server_id, name) DO UPDATE SET at = excluded.at, stats = excluded.stats`, serverID, name, at, string(stats))
	return err
}

// PlayerSnapshot : nil si aucune.
func (st *Store) PlayerSnapshot(ctx context.Context, serverID, name string) []byte {
	var s string
	if st.DB.QueryRowContext(ctx, `SELECT stats FROM player_snapshots WHERE server_id = ? AND name = ?`, serverID, name).Scan(&s) != nil {
		return nil
	}
	return []byte(s)
}

// PrunePlayerEvents : garde un an, et au plus max événements par serveur.
func (st *Store) PrunePlayerEvents(ctx context.Context, before int64, max int) error {
	if _, err := st.DB.ExecContext(ctx, `DELETE FROM player_events WHERE at < ?`, before); err != nil {
		return err
	}
	_, err := st.DB.ExecContext(ctx, `DELETE FROM player_events WHERE id IN (
		SELECT id FROM (SELECT id, row_number() OVER (PARTITION BY server_id ORDER BY at DESC, id DESC) n FROM player_events) WHERE n > ?)`, max)
	return err
}
