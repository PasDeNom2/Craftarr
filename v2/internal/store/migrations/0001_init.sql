-- +goose Up
-- Schéma initial. Tables STRICT, horodatages en INTEGER (epoch ms UTC), clés étrangères actives.

CREATE TABLE users (
  id            TEXT PRIMARY KEY,
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE CHECK (length(username) BETWEEN 2 AND 32),
  password_hash TEXT NOT NULL,
  role          TEXT NOT NULL CHECK (role IN ('admin', 'user')),
  totp_secret   BLOB,                       -- chiffré (AES-256-GCM), NULL = 2FA inactive
  disabled      INTEGER NOT NULL DEFAULT 0 CHECK (disabled IN (0, 1)),
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
) STRICT;

-- Sessions de connexion : on ne stocke que le SHA-256 du jeton envoyé dans le cookie.
CREATE TABLE auth_sessions (
  id_hash      TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL,
  ip           TEXT NOT NULL DEFAULT '',
  user_agent   TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX auth_sessions_user ON auth_sessions(user_id);
CREATE INDEX auth_sessions_expiry ON auth_sessions(expires_at);

CREATE TABLE api_keys (
  id          TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name        TEXT NOT NULL,
  prefix      TEXT NOT NULL,               -- 8 premiers caractères, affichés pour identifier la clé
  key_hash    TEXT NOT NULL UNIQUE,        -- SHA-256 de la clé complète
  created_at  INTEGER NOT NULL,
  last_used_at INTEGER,
  expires_at  INTEGER
) STRICT;

CREATE TABLE servers (
  id              TEXT PRIMARY KEY,
  slug            TEXT NOT NULL UNIQUE,
  name            TEXT NOT NULL,
  kind            TEXT NOT NULL CHECK (kind IN ('modpack', 'vanilla', 'paper', 'purpur', 'fabric')),
  source          TEXT,                    -- curseforge, modrinth, custom…
  pack_id         TEXT,
  pack_version_id TEXT,
  mc_version      TEXT,
  loader          TEXT,
  loader_version  TEXT,
  ram_mb          INTEGER NOT NULL CHECK (ram_mb BETWEEN 512 AND 262144),
  port            INTEGER UNIQUE CHECK (port IS NULL OR port BETWEEN 1 AND 65535),
  cover_biome     TEXT NOT NULL DEFAULT 'plains',
  cover_tech      TEXT NOT NULL DEFAULT 'halftone',
  created_at      INTEGER NOT NULL,
  deleted_at      INTEGER                  -- suppression logique : l'historique et les sauvegardes survivent
) STRICT;

-- Réglages extensibles : document JSON validé par schéma. applied/pending ⇒ « s'appliquera au redémarrage ».
CREATE TABLE server_settings (
  server_id    TEXT PRIMARY KEY REFERENCES servers(id),
  doc          TEXT NOT NULL CHECK (json_valid(doc)),
  applied_hash TEXT NOT NULL,
  pending_hash TEXT NOT NULL
) STRICT;

CREATE TABLE server_grants (
  user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  server_id TEXT NOT NULL REFERENCES servers(id),
  perms     INTEGER NOT NULL,              -- masque de bits (voir internal/auth/perms.go)
  PRIMARY KEY (user_id, server_id)
) STRICT;

-- Secrets chiffrés en AES-256-GCM, jamais sérialisés dans l'API.
CREATE TABLE secrets (
  owner      TEXT NOT NULL,                -- 'global' ou id de serveur
  name       TEXT NOT NULL,
  nonce      BLOB NOT NULL,
  ciphertext BLOB NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (owner, name)
) STRICT;

CREATE TABLE tasks (
  id          TEXT PRIMARY KEY,
  server_id   TEXT REFERENCES servers(id),
  kind        TEXT NOT NULL,
  state       TEXT NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
  phase       TEXT NOT NULL DEFAULT '',
  progress    REAL NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 1),
  bytes_done  INTEGER NOT NULL DEFAULT 0,
  bytes_total INTEGER NOT NULL DEFAULT 0,
  checkpoint  TEXT,                        -- JSON : point de reprise de la phase en cours
  error       TEXT,
  created_by  TEXT REFERENCES users(id) ON DELETE SET NULL,
  created_at  INTEGER NOT NULL,
  started_at  INTEGER,
  finished_at INTEGER
) STRICT;
CREATE INDEX tasks_server_state ON tasks(server_id, state);

CREATE TABLE audit_log (
  id         INTEGER PRIMARY KEY,
  at         INTEGER NOT NULL,
  user_id    TEXT REFERENCES users(id) ON DELETE SET NULL,
  actor      TEXT NOT NULL,                -- nom affiché au moment de l'action (survit à la suppression)
  action     TEXT NOT NULL,                -- ex. auth.login, server.start
  target     TEXT NOT NULL DEFAULT '',
  ip         TEXT NOT NULL DEFAULT '',
  detail     TEXT                          -- JSON facultatif
) STRICT;
CREATE INDEX audit_log_at ON audit_log(at);

-- +goose Down
DROP TABLE audit_log;
DROP TABLE tasks;
DROP TABLE secrets;
DROP TABLE server_grants;
DROP TABLE server_settings;
DROP TABLE servers;
DROP TABLE api_keys;
DROP TABLE auth_sessions;
DROP TABLE users;
