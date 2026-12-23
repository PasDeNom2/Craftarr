package store

import (
	"context"
	"database/sql"
)

type Player struct {
	Name, UUID                    string
	FirstSeen, LastSeen, Playtime int64
	Sessions                      int
	OnlineSince                   int64 // 0 = hors ligne
}

func (st *Store) Players(ctx context.Context, serverID string) ([]Player, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT name, uuid, first_seen, last_seen, playtime_ms, sessions, coalesce(online_since, 0)
		FROM players WHERE server_id = ? ORDER BY last_seen DESC`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Player{}
	for rows.Next() {
		var p Player
		if err := rows.Scan(&p.Name, &p.UUID, &p.FirstSeen, &p.LastSeen, &p.Playtime, &p.Sessions, &p.OnlineSince); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PlayerJoined ouvre une session (ou met à jour l'UUID d'un joueur déjà connecté).
func (st *Store) PlayerJoined(ctx context.Context, serverID, name, uuid string, at int64) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO players (server_id, name, uuid, first_seen, last_seen, sessions, online_since)
		VALUES (?, ?, ?, ?, ?, 1, ?)
		ON CONFLICT (server_id, name) DO UPDATE SET
		  uuid = CASE WHEN excluded.uuid != '' THEN excluded.uuid ELSE players.uuid END,
		  last_seen = excluded.last_seen,
		  -- un retour dans les trente secondes (coupure, redémarrage de Craftarr) prolonge la même session
		  sessions = players.sessions + (players.online_since IS NULL AND excluded.last_seen - players.last_seen > 30000),
		  online_since = coalesce(players.online_since, excluded.online_since)`,
		serverID, name, uuid, at, at, at)
	return err
}

// PlayerLeft ferme la session et ajoute sa durée au temps de jeu.
func (st *Store) PlayerLeft(ctx context.Context, serverID, name string, at int64) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE players SET playtime_ms = playtime_ms + max(0, ? - online_since), last_seen = ?, online_since = NULL
		WHERE server_id = ? AND name = ? AND online_since IS NOT NULL`, at, at, serverID, name)
	return err
}

// OnlinePlayers : joueurs dont la session est ouverte, par serveur.
func (st *Store) OnlinePlayers(ctx context.Context) (map[string][]string, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT server_id, name FROM players WHERE online_since IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var s, n string
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = append(out[s], n)
	}
	return out, rows.Err()
}

// TouchSessions repousse le dernier signe de vie des joueurs connectés : si Craftarr s'arrête brutalement,
// une minute de temps de jeu est perdue au plus.
func (st *Store) TouchSessions(ctx context.Context, at int64) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE players SET last_seen = ? WHERE online_since IS NOT NULL`, at)
	return err
}

// CloseSessions ferme les sessions laissées ouvertes par un arrêt de Craftarr : leur fin est inconnue,
// on compte jusqu'au dernier signe de vie.
func (st *Store) CloseSessions(ctx context.Context) error {
	return st.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE players SET playtime_ms = playtime_ms + max(0, last_seen - online_since), online_since = NULL
			WHERE online_since IS NOT NULL`)
		return err
	})
}

// PlayerUUID : UUID Mojang connu d'un joueur sur n'importe quel serveur de l'instance (les UUID « hors
// ligne », de version 3, ne valent que sur le serveur qui les a calculés).
func (st *Store) PlayerUUID(ctx context.Context, name string) string {
	var id string
	st.DB.QueryRowContext(ctx, `SELECT uuid FROM players WHERE name = ? AND substr(uuid, 15, 1) = '4' LIMIT 1`, name).Scan(&id)
	return id
}
