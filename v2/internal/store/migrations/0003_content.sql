-- +goose Up
-- Lot 4 : cache adressé par contenu, fichiers installés par serveur, modpack installé.

-- Index du cache : un fichier par sha256 dans /data/cache/blobs. sha1/sha512 = empreintes publiées par
-- les éditeurs (Modrinth, CurseForge), pour reconnaître un fichier déjà téléchargé sans le relire.
CREATE TABLE blobs (
  sha256     TEXT PRIMARY KEY,
  size       INTEGER NOT NULL,
  sha1       TEXT NOT NULL,
  sha512     TEXT NOT NULL,
  url        TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  last_used  INTEGER NOT NULL
) STRICT;
CREATE INDEX blobs_sha1 ON blobs(sha1);
CREATE INDEX blobs_sha512 ON blobs(sha512);

-- Fichiers posés par Craftarr dans le dossier d'un serveur. sha256 = contenu au moment de la pose :
-- un fichier dont le contenu a changé depuis a été modifié par l'utilisateur.
CREATE TABLE installed_files (
  server_id  TEXT NOT NULL REFERENCES servers(id),
  path       TEXT NOT NULL,              -- relatif au dossier du serveur, séparateur « / »
  sha256     TEXT NOT NULL,
  origin     TEXT NOT NULL CHECK (origin IN ('pack', 'mod')),
  source     TEXT NOT NULL DEFAULT '',   -- modrinth, curseforge
  project_id TEXT NOT NULL DEFAULT '',
  version_id TEXT NOT NULL DEFAULT '',
  name       TEXT NOT NULL DEFAULT '',
  version    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (server_id, path)
) STRICT;

ALTER TABLE servers ADD COLUMN pack_name TEXT;
ALTER TABLE servers ADD COLUMN pack_version_name TEXT;

ALTER TABLE tasks ADD COLUMN title TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN result TEXT;   -- JSON : résultat (plan de mise à jour…)

-- +goose Down
ALTER TABLE tasks DROP COLUMN result;
ALTER TABLE tasks DROP COLUMN title;
ALTER TABLE servers DROP COLUMN pack_version_name;
ALTER TABLE servers DROP COLUMN pack_name;
DROP TABLE installed_files;
DROP TABLE blobs;
