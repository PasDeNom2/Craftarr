-- +goose Up
-- Lots 6e et 6f : mesures dans le temps, modules (carte, Bedrock, voix), veille, sous-domaine, épinglage des
-- sauvegardes, sources de modpacks personnalisées.

-- Réglages propres à Craftarr d'un serveur (store.Extras en JSON) : modules, veille, sous-domaine, mises à jour.
ALTER TABLE servers ADD COLUMN extras TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(extras));

-- Sauvegarde épinglée : jamais supprimée par la politique de conservation.
ALTER TABLE backups ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1));

-- Une ligne par minute et par serveur en marche (48 h). NULL : mesure inconnue, jamais remplacée par zéro.
CREATE TABLE metrics_minute (
  server_id TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  at        INTEGER NOT NULL,   -- début de la minute (ms)
  cpu       REAL,               -- fraction de la machine (0 à 1)
  mem       INTEGER,            -- octets
  tps       REAL,
  mspt      REAL,
  players   INTEGER,
  PRIMARY KEY (server_id, at)
) STRICT, WITHOUT ROWID;

-- Moyennes et extrêmes par heure (30 jours).
CREATE TABLE metrics_hour (
  server_id   TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  at          INTEGER NOT NULL,
  cpu         REAL,
  cpu_max     REAL,
  mem         INTEGER,
  mem_max     INTEGER,
  tps         REAL,
  tps_min     REAL,
  mspt        REAL,
  players     REAL,
  players_max INTEGER,
  PRIMARY KEY (server_id, at)
) STRICT, WITHOUT ROWID;

-- Catalogues de modpacks ajoutés par l'administrateur (correspondance des champs en JSON).
CREATE TABLE sources (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  config     TEXT NOT NULL CHECK (json_valid(config)),
  enabled    INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at INTEGER NOT NULL
) STRICT;

-- Petites valeurs d'instance (routeur, dernière vérification des dépôts…).
CREATE TABLE kv (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) STRICT;

-- +goose Down
DROP TABLE kv;
DROP TABLE sources;
DROP TABLE metrics_hour;
DROP TABLE metrics_minute;
ALTER TABLE backups DROP COLUMN pinned;
ALTER TABLE servers DROP COLUMN extras;
