-- +goose Up
-- Lot 6d : profils d'installation, prégénération, envois hors site, sauvegardes reprises de la v1.

-- Nom de l'installation active (vide : pas de profil nommé).
ALTER TABLE servers ADD COLUMN profile_name TEXT NOT NULL DEFAULT '';

-- Installations mises de côté : dossier servers/<id>/profiles/<profil>/, état de Craftarr au moment du rangement.
CREATE TABLE profiles (
  id           TEXT PRIMARY KEY,
  server_id    TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('modpack', 'vanilla', 'paper', 'purpur', 'fabric')),
  mc_version   TEXT NOT NULL DEFAULT '',
  pack         TEXT NOT NULL DEFAULT '{}',   -- store.Pack en JSON
  installed    TEXT NOT NULL DEFAULT '[]',   -- fichiers suivis (installed_files) en JSON
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER NOT NULL
) STRICT;
CREATE INDEX profiles_server ON profiles(server_id, last_used_at);

-- Prégénération du monde avec Chunky (une ligne par serveur où elle a été configurée).
CREATE TABLE pregen (
  server_id     TEXT PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
  enabled       INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  radius        INTEGER NOT NULL DEFAULT 3000 CHECK (radius BETWEEN 100 AND 50000),
  worlds        TEXT NOT NULL DEFAULT 'minecraft:overworld',
  pause_players INTEGER NOT NULL DEFAULT 1 CHECK (pause_players IN (0, 1)),
  status        TEXT NOT NULL DEFAULT '',     -- '', installing, needs_restart, running, paused, done, error, unsupported
  progress      REAL NOT NULL DEFAULT 0,      -- 0 à 100, toutes dimensions confondues
  world_index   INTEGER NOT NULL DEFAULT 0,
  eta           TEXT NOT NULL DEFAULT '',
  message       TEXT NOT NULL DEFAULT '',
  updated_at    INTEGER NOT NULL DEFAULT 0
) STRICT;

-- Envois vers le dépôt hors site (restic copy), par serveur.
CREATE TABLE offsite_runs (
  id          TEXT PRIMARY KEY,
  server_id   TEXT NOT NULL REFERENCES servers(id),
  kind        TEXT NOT NULL CHECK (kind IN ('send', 'fetch')),
  status      TEXT NOT NULL CHECK (status IN ('running', 'success', 'failed')),
  copied      INTEGER NOT NULL DEFAULT 0,     -- instantanés copiés
  message     TEXT NOT NULL DEFAULT '',
  started_at  INTEGER NOT NULL,
  finished_at INTEGER
) STRICT;
CREATE INDEX offsite_runs_server ON offsite_runs(server_id, started_at);

-- Chemin du dossier du serveur dans l'instantané, s'il diffère du dossier actuel (sauvegarde ZIP de la v1
-- convertie, instantané rapatrié du dépôt hors site).
ALTER TABLE backups ADD COLUMN root TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE backups DROP COLUMN root;
DROP TABLE offsite_runs;
DROP TABLE pregen;
DROP TABLE profiles;
ALTER TABLE servers DROP COLUMN profile_name;
