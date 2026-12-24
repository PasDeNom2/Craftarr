-- +goose Up
-- Lot 5 : actions planifiées par serveur, et webhooks de notification de l'instance.
CREATE TABLE automations (
  id            TEXT PRIMARY KEY,
  server_id     TEXT NOT NULL REFERENCES servers(id),
  name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 48),
  action        TEXT NOT NULL CHECK (action IN ('restart', 'stop', 'start', 'backup', 'command')),
  command       TEXT NOT NULL DEFAULT '',
  trigger       TEXT NOT NULL CHECK (trigger IN ('daily', 'interval', 'empty')),
  at            TEXT NOT NULL DEFAULT '04:00',   -- HH:MM, fuseau de l'instance (daily)
  days          INTEGER NOT NULL DEFAULT 127,    -- lundi = bit 0 … dimanche = bit 6 (daily)
  every_minutes INTEGER NOT NULL DEFAULT 0,      -- période (interval) ou durée sans joueur (empty)
  warn_minutes  INTEGER NOT NULL DEFAULT 0,      -- préavis aux joueurs (restart, stop)
  enabled       INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_by    TEXT REFERENCES users(id) ON DELETE SET NULL,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  last_run_at   INTEGER,
  last_ok       INTEGER,
  last_detail   TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX automations_server ON automations (server_id);

-- L'URL d'un webhook contient souvent un jeton (Discord) : elle est chiffrée dans secrets
-- (owner 'webhook', name = id) ; seul l'hôte est gardé en clair pour l'affichage.
CREATE TABLE webhooks (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 48),
  kind        TEXT NOT NULL CHECK (kind IN ('discord', 'json')),
  host        TEXT NOT NULL,
  events      TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(events)),
  servers     TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(servers)),  -- vide = tous les serveurs
  enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at  INTEGER NOT NULL,
  last_at     INTEGER,
  last_ok     INTEGER,
  last_detail TEXT NOT NULL DEFAULT ''
) STRICT;

-- +goose Down
DROP TABLE webhooks;
DROP INDEX automations_server;
DROP TABLE automations;
