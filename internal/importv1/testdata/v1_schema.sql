-- Schéma réel d'une base Craftarr v1 (sqlite3 .schema), utilisé pour les tests d'import.
CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL DEFAULT (datetime('now')));
CREATE TABLE users (
  id              TEXT PRIMARY KEY,
  username        TEXT UNIQUE NOT NULL COLLATE NOCASE,
  password_hash   TEXT NOT NULL,
  role            TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
  disabled        INTEGER NOT NULL DEFAULT 0 CHECK (disabled IN (0, 1)),
  token_version   INTEGER NOT NULL DEFAULT 0,
  totp_secret     TEXT,
  totp_enabled    INTEGER NOT NULL DEFAULT 0 CHECK (totp_enabled IN (0, 1)),
  totp_last_step  INTEGER,
  recovery_codes  TEXT,
  last_login_at   TEXT,
  created_at      TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE TABLE sessions (
  id                 TEXT PRIMARY KEY,
  user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  refresh_token_hash TEXT NOT NULL UNIQUE,
  user_agent         TEXT,
  ip                 TEXT,
  expires_at         TEXT NOT NULL,
  revoked            INTEGER NOT NULL DEFAULT 0 CHECK (revoked IN (0, 1)),
  created_at         TEXT NOT NULL DEFAULT (datetime('now')),
  last_seen_at       TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_sessions_user ON sessions(user_id, revoked);
CREATE TABLE api_keys (
  id              TEXT PRIMARY KEY,
  user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name            TEXT NOT NULL,
  prefix          TEXT NOT NULL,
  hash            TEXT NOT NULL UNIQUE,
  read_only       INTEGER NOT NULL DEFAULT 0 CHECK (read_only IN (0, 1)),
  scopes_json     TEXT,
  server_ids_json TEXT,
  revoked         INTEGER NOT NULL DEFAULT 0 CHECK (revoked IN (0, 1)),
  expires_at      TEXT,
  last_used_at    TEXT,
  created_at      TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_api_keys_user ON api_keys(user_id, revoked);
CREATE TABLE app_settings (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  is_secret  INTEGER NOT NULL DEFAULT 0 CHECK (is_secret IN (0, 1)),
  updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE TABLE api_sources (
  id                 TEXT PRIMARY KEY,
  name               TEXT NOT NULL,
  base_url           TEXT NOT NULL,
  api_key_encrypted  TEXT,
  format             TEXT NOT NULL DEFAULT 'curseforge' CHECK (format IN ('curseforge', 'modrinth', 'custom')),
  field_mapping_json TEXT,
  enabled            INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  is_builtin         INTEGER NOT NULL DEFAULT 0 CHECK (is_builtin IN (0, 1)),
  created_at         TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE TABLE servers (
  id                       TEXT PRIMARY KEY,
  name                     TEXT NOT NULL,
  modpack_id               TEXT NOT NULL,
  modpack_name             TEXT NOT NULL,
  modpack_source           TEXT NOT NULL,
  modpack_version          TEXT,
  modpack_version_id       TEXT,
  modpack_download_url     TEXT,
  container_id             TEXT,
  container_name           TEXT,
  port                     INTEGER NOT NULL UNIQUE,
  rcon_password_encrypted  TEXT NOT NULL,
  ram_mb                   INTEGER NOT NULL DEFAULT 4096,
  max_players              INTEGER NOT NULL DEFAULT 20,
  seed                     TEXT,
  motd                     TEXT,
  difficulty               TEXT NOT NULL DEFAULT 'normal',
  view_distance            INTEGER NOT NULL DEFAULT 10,
  spawn_protection         INTEGER NOT NULL DEFAULT 16,
  whitelist_enabled        INTEGER NOT NULL DEFAULT 0 CHECK (whitelist_enabled IN (0, 1)),
  online_mode              INTEGER NOT NULL DEFAULT 1 CHECK (online_mode IN (0, 1)),
  status                   TEXT NOT NULL DEFAULT 'installing',
  mc_version               TEXT,
  loader_type              TEXT,
  loader_version           TEXT,
  auto_update              INTEGER NOT NULL DEFAULT 1 CHECK (auto_update IN (0, 1)),
  update_interval_hours    INTEGER NOT NULL DEFAULT 6,
  needs_recreate           INTEGER NOT NULL DEFAULT 0 CHECK (needs_recreate IN (0, 1)),
  active_profile_id        TEXT,
  active_profile_name      TEXT,
  sleep_mode               TEXT NOT NULL DEFAULT 'off' CHECK (sleep_mode IN ('off', 'pause', 'stop')),
  sleep_after_minutes      INTEGER NOT NULL DEFAULT 15,
  hostname                 TEXT,
  pregen_enabled           INTEGER NOT NULL DEFAULT 0 CHECK (pregen_enabled IN (0, 1)),
  pregen_radius            INTEGER NOT NULL DEFAULT 3000,
  pregen_pause_players     INTEGER NOT NULL DEFAULT 1 CHECK (pregen_pause_players IN (0, 1)),
  pregen_worlds            TEXT NOT NULL DEFAULT 'minecraft:overworld',
  pregen_world_index       INTEGER NOT NULL DEFAULT 0,
  pregen_status            TEXT,
  pregen_progress          REAL NOT NULL DEFAULT 0,
  pregen_eta               TEXT,
  pregen_message           TEXT,
  bluemap_enabled          INTEGER NOT NULL DEFAULT 0 CHECK (bluemap_enabled IN (0, 1)),
  bluemap_port             INTEGER,
  geyser_enabled           INTEGER NOT NULL DEFAULT 0 CHECK (geyser_enabled IN (0, 1)),
  geyser_port              INTEGER,
  geyser_floodgate         INTEGER NOT NULL DEFAULT 1 CHECK (geyser_floodgate IN (0, 1)),
  offsite_enabled          INTEGER NOT NULL DEFAULT 0 CHECK (offsite_enabled IN (0, 1)),
  created_at               TEXT NOT NULL DEFAULT (datetime('now')),
  last_seen                TEXT
);
CREATE INDEX idx_servers_status ON servers(status);
CREATE UNIQUE INDEX idx_servers_hostname ON servers(hostname) WHERE hostname IS NOT NULL;
CREATE TABLE port_allocations (
  port      INTEGER NOT NULL,
  protocol  TEXT NOT NULL CHECK (protocol IN ('tcp', 'udp')),
  server_id TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  purpose   TEXT NOT NULL CHECK (purpose IN ('game', 'voicechat', 'bluemap', 'geyser')),
  PRIMARY KEY (port, protocol)
);
CREATE INDEX idx_port_alloc_server ON port_allocations(server_id);
CREATE TABLE server_permissions (
  user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  server_id TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  perms     TEXT NOT NULL,
  PRIMARY KEY (user_id, server_id)
);
CREATE TABLE activity_log (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id    TEXT,
  username   TEXT,
  ip         TEXT,
  action     TEXT NOT NULL,
  server_id  TEXT,
  status     INTEGER,
  details    TEXT,
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_activity_created ON activity_log(created_at DESC, id DESC);
CREATE INDEX idx_activity_user_server ON activity_log(user_id, server_id, id DESC);
CREATE TABLE server_profiles (
  id                   TEXT PRIMARY KEY,
  server_id            TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  name                 TEXT NOT NULL,
  modpack_id           TEXT NOT NULL,
  modpack_name         TEXT NOT NULL,
  modpack_source       TEXT NOT NULL,
  modpack_version      TEXT,
  modpack_version_id   TEXT,
  modpack_download_url TEXT,
  mc_version           TEXT,
  loader_type          TEXT,
  size_bytes           INTEGER NOT NULL DEFAULT 0,
  created_at           TEXT NOT NULL DEFAULT (datetime('now')),
  last_used_at         TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_profiles_server ON server_profiles(server_id, last_used_at DESC);
CREATE TABLE backups (
  id                        TEXT PRIMARY KEY,
  server_id                 TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  profile_id                TEXT,
  filename                  TEXT NOT NULL,
  path                      TEXT NOT NULL,
  format                    TEXT NOT NULL DEFAULT 'zip' CHECK (format IN ('zip', 'zst')),
  size_bytes                INTEGER NOT NULL DEFAULT 0,
  trigger                   TEXT NOT NULL DEFAULT 'manual',
  modpack_version_at_backup TEXT,
  created_at                TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_backups_server ON backups(server_id, trigger, created_at DESC);
CREATE TABLE offsite_runs (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  server_id   TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  status      TEXT NOT NULL CHECK (status IN ('running', 'success', 'failed', 'aborted')),
  snapshot_id TEXT,
  added_bytes INTEGER NOT NULL DEFAULT 0,
  error       TEXT,
  started_at  TEXT NOT NULL DEFAULT (datetime('now')),
  finished_at TEXT
);
CREATE INDEX idx_offsite_runs_server ON offsite_runs(server_id, id DESC);
CREATE TABLE update_history (
  id           TEXT PRIMARY KEY,
  server_id    TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  from_version TEXT,
  to_version   TEXT NOT NULL,
  status       TEXT NOT NULL DEFAULT 'pending',
  changelog    TEXT,
  backup_id    TEXT,
  created_at   TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_update_history_server ON update_history(server_id, created_at DESC);
CREATE TABLE players (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  server_id        TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  username         TEXT NOT NULL,
  uuid             TEXT,
  first_seen       TEXT NOT NULL DEFAULT (datetime('now')),
  last_seen        TEXT NOT NULL DEFAULT (datetime('now')),
  is_online        INTEGER NOT NULL DEFAULT 0 CHECK (is_online IN (0, 1)),
  is_op            INTEGER NOT NULL DEFAULT 0 CHECK (is_op IN (0, 1)),
  is_banned        INTEGER NOT NULL DEFAULT 0 CHECK (is_banned IN (0, 1)),
  ban_reason       TEXT,
  last_ip          TEXT,
  playtime_seconds INTEGER NOT NULL DEFAULT 0,
  session_count    INTEGER NOT NULL DEFAULT 0,
  death_count      INTEGER NOT NULL DEFAULT 0,
  join_count       INTEGER NOT NULL DEFAULT 0,
  UNIQUE (server_id, username)
);
CREATE INDEX idx_players_online ON players(server_id, is_online);
CREATE TABLE player_sessions (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  server_id TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  username  TEXT NOT NULL,
  joined_at TEXT NOT NULL,
  left_at   TEXT,
  reason    TEXT
);
CREATE INDEX idx_sessions_server_open ON player_sessions(server_id) WHERE left_at IS NULL;
CREATE INDEX idx_sessions_server_time ON player_sessions(server_id, joined_at);
CREATE INDEX idx_sessions_player ON player_sessions(server_id, username, id DESC);
CREATE TABLE player_events (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  server_id   TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  player_name TEXT NOT NULL,
  type        TEXT NOT NULL,
  detail      TEXT,
  timestamp   TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_events_player_type ON player_events(server_id, player_name, type, id DESC);
CREATE INDEX idx_events_type_time ON player_events(server_id, type, timestamp);
CREATE TABLE schedules (
  id              TEXT PRIMARY KEY,
  server_id       TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  name            TEXT NOT NULL,
  enabled         INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  trigger_type    TEXT NOT NULL CHECK (trigger_type IN ('cron', 'interval', 'event')),
  cron_expr       TEXT,
  interval_mins   INTEGER,
  event_name      TEXT,
  only_if_players TEXT NOT NULL DEFAULT 'any' CHECK (only_if_players IN ('any', 'online', 'empty')),
  steps_json      TEXT NOT NULL,
  next_run_at     TEXT,
  last_run_at     TEXT,
  last_status     TEXT,
  created_at      TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_schedules_due ON schedules(enabled, next_run_at) WHERE enabled = 1;
CREATE INDEX idx_schedules_server ON schedules(server_id);
CREATE TABLE schedule_runs (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  schedule_id TEXT NOT NULL REFERENCES schedules(id) ON DELETE CASCADE,
  server_id   TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  status      TEXT NOT NULL,
  message     TEXT,
  duration_ms INTEGER,
  started_at  TEXT NOT NULL DEFAULT (datetime('now')),
  finished_at TEXT
);
CREATE INDEX idx_schedule_runs_sched ON schedule_runs(schedule_id, id DESC);
CREATE TABLE metrics_samples (
  server_id TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  ts        INTEGER NOT NULL,
  cpu       REAL,
  mem_mb    INTEGER,
  players   INTEGER,
  tps       REAL,
  PRIMARY KEY (server_id, ts)
);
CREATE INDEX idx_metrics_samples_ts ON metrics_samples(ts);
CREATE TABLE metrics_hourly (
  server_id   TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  ts          INTEGER NOT NULL,
  cpu         REAL,
  mem_mb      INTEGER,
  players     INTEGER,
  tps         REAL,
  cpu_max     REAL,
  mem_max     INTEGER,
  players_max INTEGER,
  PRIMARY KEY (server_id, ts)
);
CREATE INDEX idx_metrics_hourly_ts ON metrics_hourly(ts);
CREATE TABLE blob_cache (
  sha512       TEXT PRIMARY KEY,
  sha1         TEXT,
  murmur2      INTEGER,
  size_bytes   INTEGER NOT NULL,
  last_used_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_blob_cache_sha1 ON blob_cache(sha1) WHERE sha1 IS NOT NULL;
CREATE INDEX idx_blob_cache_lru ON blob_cache(last_used_at);
CREATE TABLE mod_file_index (
  server_id     TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  rel_path      TEXT NOT NULL,
  size_bytes    INTEGER NOT NULL,
  mtime_ns      INTEGER NOT NULL,
  sha1          TEXT NOT NULL,
  sha512        TEXT NOT NULL,
  murmur2       INTEGER,
  metadata_json TEXT,
  PRIMARY KEY (server_id, rel_path)
);
