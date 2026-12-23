-- +goose Up
-- Lot 5 : sauvegardes restic. Les lignes survivent à la suppression logique du serveur.

CREATE TABLE backups (
  id          TEXT PRIMARY KEY,
  server_id   TEXT NOT NULL REFERENCES servers(id),
  snapshot_id TEXT NOT NULL UNIQUE,        -- identifiant restic complet
  trigger     TEXT NOT NULL,               -- manuelle, planifiée, avant mise à jour, avant restauration
  files       INTEGER NOT NULL DEFAULT 0,
  bytes_added INTEGER NOT NULL DEFAULT 0,  -- nouvelles données (après déduplication)
  bytes_total INTEGER NOT NULL DEFAULT 0,  -- taille logique du dossier sauvegardé
  duration_ms INTEGER NOT NULL DEFAULT 0,
  pause_ms    INTEGER NOT NULL DEFAULT 0,  -- durée de la pause des écritures (save-off → save-on)
  note        TEXT NOT NULL DEFAULT '',
  created_by  TEXT REFERENCES users(id) ON DELETE SET NULL,
  created_at  INTEGER NOT NULL
) STRICT;
CREATE INDEX backups_server ON backups(server_id, created_at);

-- Politique par serveur : fréquence et rétention (restic forget --keep-*).
CREATE TABLE backup_policies (
  server_id     TEXT PRIMARY KEY REFERENCES servers(id),
  every_hours   INTEGER NOT NULL DEFAULT 6 CHECK (every_hours BETWEEN 0 AND 720),  -- 0 = pas de planification
  keep_last     INTEGER NOT NULL DEFAULT 10 CHECK (keep_last BETWEEN 1 AND 1000),
  keep_daily    INTEGER NOT NULL DEFAULT 7 CHECK (keep_daily BETWEEN 0 AND 1000),
  keep_weekly   INTEGER NOT NULL DEFAULT 4 CHECK (keep_weekly BETWEEN 0 AND 1000),
  keep_monthly  INTEGER NOT NULL DEFAULT 6 CHECK (keep_monthly BETWEEN 0 AND 1000),
  before_update INTEGER NOT NULL DEFAULT 1 CHECK (before_update IN (0, 1))
) STRICT;

-- +goose Down
DROP TABLE backup_policies;
DROP TABLE backups;
