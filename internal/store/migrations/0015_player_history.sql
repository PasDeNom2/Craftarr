-- +goose Up
-- Historique des joueurs : tout ce que la console et les fichiers du monde disent de chacun.
CREATE TABLE player_events (
  id        INTEGER PRIMARY KEY,
  server_id TEXT NOT NULL REFERENCES servers(id),
  name      TEXT NOT NULL COLLATE NOCASE,
  at        INTEGER NOT NULL,
  type      TEXT NOT NULL, -- join, leave, chat, me, command, result, advancement, death, kill, admin
  detail    TEXT NOT NULL DEFAULT '',
  data      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(data))
) STRICT;
CREATE INDEX player_events_by_player ON player_events (server_id, name, at, id);
CREATE INDEX player_events_by_time ON player_events (server_id, at);

-- Statistiques du jeu au début de la session : la différence donne ce que le joueur a fait.
CREATE TABLE player_snapshots (
  server_id TEXT NOT NULL REFERENCES servers(id),
  name      TEXT NOT NULL COLLATE NOCASE,
  at        INTEGER NOT NULL,
  stats     TEXT NOT NULL,
  PRIMARY KEY (server_id, name)
) STRICT;

-- +goose Down
DROP TABLE player_snapshots;
DROP TABLE player_events;
