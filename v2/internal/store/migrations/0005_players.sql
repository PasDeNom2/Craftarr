-- +goose Up
-- Lot 5 : joueurs vus par serveur (arrivées et départs lus dans la console, sans interrogation).

CREATE TABLE players (
  server_id    TEXT NOT NULL REFERENCES servers(id),
  name         TEXT NOT NULL COLLATE NOCASE,
  uuid         TEXT NOT NULL DEFAULT '',
  first_seen   INTEGER NOT NULL,
  last_seen    INTEGER NOT NULL,
  playtime_ms  INTEGER NOT NULL DEFAULT 0,
  sessions     INTEGER NOT NULL DEFAULT 0,
  online_since INTEGER,                      -- non nul tant que le joueur est connecté
  PRIMARY KEY (server_id, name)
) STRICT;

-- +goose Down
DROP TABLE players;
