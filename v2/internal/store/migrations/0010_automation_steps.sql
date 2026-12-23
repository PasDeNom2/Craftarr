-- +goose Up
-- Lot 6b : suites d'étapes, déclencheurs cron et événement, condition sur les joueurs, historique.
-- SQLite ne modifie pas une contrainte CHECK : la table est reconstruite.
CREATE TABLE automations_new (
  id            TEXT PRIMARY KEY,
  server_id     TEXT NOT NULL REFERENCES servers(id),
  name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 48),
  action        TEXT NOT NULL CHECK (action IN ('restart', 'stop', 'start', 'backup', 'command', 'steps')),
  command       TEXT NOT NULL DEFAULT '',
  steps         TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(steps)),   -- action = 'steps'
  trigger       TEXT NOT NULL CHECK (trigger IN ('daily', 'interval', 'empty', 'cron', 'event')),
  at            TEXT NOT NULL DEFAULT '04:00',
  days          INTEGER NOT NULL DEFAULT 127,
  every_minutes INTEGER NOT NULL DEFAULT 0,
  cron          TEXT NOT NULL DEFAULT '',     -- trigger = 'cron' (5 champs, fuseau de l'instance)
  event         TEXT NOT NULL DEFAULT '',     -- trigger = 'event' (server.started, player.join…)
  players       TEXT NOT NULL DEFAULT 'any' CHECK (players IN ('any', 'online', 'empty')),
  warn_minutes  INTEGER NOT NULL DEFAULT 0,
  enabled       INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_by    TEXT REFERENCES users(id) ON DELETE SET NULL,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  last_run_at   INTEGER,
  last_ok       INTEGER,
  last_detail   TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO automations_new (id, server_id, name, action, command, trigger, at, days, every_minutes, warn_minutes, enabled,
  created_by, created_at, updated_at, last_run_at, last_ok, last_detail)
SELECT id, server_id, name, action, command, trigger, at, days, every_minutes, warn_minutes, enabled,
  created_by, created_at, updated_at, last_run_at, last_ok, last_detail FROM automations;
DROP TABLE automations;
ALTER TABLE automations_new RENAME TO automations;
CREATE INDEX automations_server ON automations (server_id);

-- Historique : 50 dernières exécutions par automatisation.
CREATE TABLE automation_runs (
  id            INTEGER PRIMARY KEY,
  automation_id TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
  at            INTEGER NOT NULL,
  duration_ms   INTEGER NOT NULL DEFAULT 0,
  status        TEXT NOT NULL CHECK (status IN ('ok', 'failed', 'skipped')),
  reason        TEXT NOT NULL DEFAULT '',     -- heure, intervalle, événement, manuel…
  detail        TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX automation_runs_auto ON automation_runs (automation_id, at);

-- +goose Down
DROP TABLE automation_runs;
CREATE TABLE automations_old (
  id            TEXT PRIMARY KEY,
  server_id     TEXT NOT NULL REFERENCES servers(id),
  name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 48),
  action        TEXT NOT NULL CHECK (action IN ('restart', 'stop', 'start', 'backup', 'command')),
  command       TEXT NOT NULL DEFAULT '',
  trigger       TEXT NOT NULL CHECK (trigger IN ('daily', 'interval', 'empty')),
  at            TEXT NOT NULL DEFAULT '04:00',
  days          INTEGER NOT NULL DEFAULT 127,
  every_minutes INTEGER NOT NULL DEFAULT 0,
  warn_minutes  INTEGER NOT NULL DEFAULT 0,
  enabled       INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_by    TEXT REFERENCES users(id) ON DELETE SET NULL,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  last_run_at   INTEGER,
  last_ok       INTEGER,
  last_detail   TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO automations_old SELECT id, server_id, name, action, command, trigger, at, days, every_minutes, warn_minutes, enabled,
  created_by, created_at, updated_at, last_run_at, last_ok, last_detail FROM automations
  WHERE action != 'steps' AND trigger IN ('daily', 'interval', 'empty');
DROP TABLE automations;
ALTER TABLE automations_old RENAME TO automations;
CREATE INDEX automations_server ON automations (server_id);
