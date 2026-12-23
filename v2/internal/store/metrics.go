package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Metric : mesures d'un serveur sur une minute ou une heure ; nil = inconnue.
type Metric struct {
	At         int64    `json:"at"`
	CPU        *float64 `json:"cpu,omitempty" doc:"Fraction de la machine (0 à 1)"`
	CPUMax     *float64 `json:"cpuMax,omitempty"`
	Mem        *int64   `json:"mem,omitempty" doc:"Octets"`
	MemMax     *int64   `json:"memMax,omitempty"`
	TPS        *float64 `json:"tps,omitempty"`
	TPSMin     *float64 `json:"tpsMin,omitempty"`
	MSPT       *float64 `json:"mspt,omitempty"`
	Players    *float64 `json:"players,omitempty"`
	PlayersMax *int64   `json:"playersMax,omitempty"`
}

const (
	hourMS       = int64(3600_000)
	keepMinutes  = 48 * hourMS
	keepHours    = 30 * 24 * hourMS
	metricsLimit = 3000
)

// PutMetric enregistre la minute d'un serveur.
func (st *Store) PutMetric(ctx context.Context, serverID string, m Metric) error {
	var players any
	if m.Players != nil {
		players = int64(*m.Players)
	}
	_, err := st.DB.ExecContext(ctx, `INSERT INTO metrics_minute (server_id, at, cpu, mem, tps, mspt, players) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (server_id, at) DO UPDATE SET cpu = excluded.cpu, mem = excluded.mem, tps = excluded.tps, mspt = excluded.mspt, players = excluded.players`,
		serverID, m.At, m.CPU, m.Mem, m.TPS, m.MSPT, players)
	return err
}

// RollMetrics calcule les heures terminées et supprime ce qui dépasse la durée de conservation.
func (st *Store) RollMetrics(ctx context.Context, now int64) error {
	hour := now / hourMS * hourMS
	return st.Tx(ctx, func(tx *sql.Tx) error {
		// les trois dernières heures sont recalculées : couvre un arrêt de Craftarr à cheval sur une heure
		if _, err := tx.ExecContext(ctx, `INSERT INTO metrics_hour (server_id, at, cpu, cpu_max, mem, mem_max, tps, tps_min, mspt, players, players_max)
			SELECT server_id, at / 3600000 * 3600000 AS h, avg(cpu), max(cpu), CAST(avg(mem) AS INTEGER), max(mem), avg(tps), min(tps), avg(mspt), avg(players), max(players)
			FROM metrics_minute WHERE at >= ? AND at < ? GROUP BY server_id, h
			ON CONFLICT (server_id, at) DO UPDATE SET cpu = excluded.cpu, cpu_max = excluded.cpu_max, mem = excluded.mem, mem_max = excluded.mem_max,
			tps = excluded.tps, tps_min = excluded.tps_min, mspt = excluded.mspt, players = excluded.players, players_max = excluded.players_max`,
			hour-3*hourMS, hour); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM metrics_minute WHERE at < ?`, now-keepMinutes); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM metrics_hour WHERE at < ?`, now-keepHours)
		return err
	})
}

// Metrics : mesures d'un serveur depuis un instant, par minute ou par heure, dans l'ordre du temps.
func (st *Store) Metrics(ctx context.Context, serverID string, since int64, hourly bool) ([]Metric, error) {
	q := `SELECT at, cpu, NULL, mem, NULL, tps, NULL, mspt, players, NULL FROM metrics_minute`
	if hourly {
		q = `SELECT at, cpu, cpu_max, mem, mem_max, tps, tps_min, mspt, players, players_max FROM metrics_hour`
	}
	rows, err := st.DB.QueryContext(ctx, q+` WHERE server_id = ? AND at >= ? ORDER BY at LIMIT ?`, serverID, since, metricsLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Metric{}
	for rows.Next() {
		var m Metric
		if err := rows.Scan(&m.At, &m.CPU, &m.CPUMax, &m.Mem, &m.MemMax, &m.TPS, &m.TPSMin, &m.MSPT, &m.Players, &m.PlayersMax); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---- petites valeurs d'instance ----

func (st *Store) KV(ctx context.Context, key string) (string, error) {
	var v string
	err := st.DB.QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (st *Store) SetKV(ctx context.Context, key, value string) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// ---- sources personnalisées ----

type Source struct {
	ID, Name, Config string
	Enabled          bool
	CreatedAt        int64
}

func (st *Store) Sources(ctx context.Context) ([]Source, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT id, name, config, enabled, created_at FROM sources ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		var s Source
		if err := rows.Scan(&s.ID, &s.Name, &s.Config, &s.Enabled, &s.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (st *Store) PutSource(ctx context.Context, s Source) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO sources (id, name, config, enabled, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, config = excluded.config, enabled = excluded.enabled`,
		s.ID, s.Name, s.Config, boolInt(s.Enabled), s.CreatedAt)
	return err
}

func (st *Store) DeleteSource(ctx context.Context, id string) error {
	_, err := st.DB.ExecContext(ctx, `DELETE FROM sources WHERE id = ?`, id)
	return err
}

// RouterKey : clé kv du routeur de sous-domaines.
const RouterKey = "router"

// RouterConfig : une seule adresse publique pour tous les serveurs, distingués par leur sous-domaine.
type RouterConfig struct {
	Enabled bool   `json:"enabled"`
	Domain  string `json:"domain"`
	Port    int    `json:"port"`
}

func kvJSON(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, key string, out any) error {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(v), out)
}

func (st *Store) Router(ctx context.Context) (RouterConfig, error) {
	c := RouterConfig{Port: 25565}
	return c, kvJSON(ctx, st.DB, RouterKey, &c)
}

// SetRouter enregistre la configuration ; ErrPortTaken si un serveur utilise le port.
func (st *Store) SetRouter(ctx context.Context, c RouterConfig) error {
	return st.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM kv WHERE key = ?`, RouterKey); err != nil {
			return err
		}
		used, err := usedPorts(ctx, tx, "")
		if err != nil {
			return err
		}
		if c.Enabled && used[c.Port] {
			return ErrPortTaken
		}
		b, _ := json.Marshal(c)
		_, err = tx.ExecContext(ctx, `INSERT INTO kv (key, value) VALUES (?, ?)`, RouterKey, string(b))
		return err
	})
}
