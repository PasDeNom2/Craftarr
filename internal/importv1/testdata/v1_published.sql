-- Base du Craftarr publié (v2.14.0) : schema.sql puis ses migrations, telles que SQLite les restitue.
CREATE TABLE users (
  id TEXT PRIMARY KEY,
  username TEXT UNIQUE NOT NULL,
  password_hash TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
, token_version INTEGER NOT NULL DEFAULT 0, role TEXT NOT NULL DEFAULT 'admin', disabled INTEGER NOT NULL DEFAULT 0, totp_secret TEXT, totp_enabled INTEGER NOT NULL DEFAULT 0, recovery_codes TEXT, last_login_at TEXT, totp_last_step INTEGER);
CREATE TABLE api_sources (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  base_url TEXT NOT NULL,
  api_key_encrypted TEXT,
  format TEXT NOT NULL DEFAULT 'curseforge',  -- curseforge | modrinth | custom
  field_mapping_json TEXT,                     -- JSON mapper pour sources custom
  enabled INTEGER NOT NULL DEFAULT 1,
  is_builtin INTEGER NOT NULL DEFAULT 0,       -- sources natives (CurseForge, Modrinth)
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE TABLE servers (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  modpack_id TEXT NOT NULL,
  modpack_name TEXT NOT NULL,
  modpack_source TEXT NOT NULL,                -- source id
  modpack_version TEXT,
  modpack_version_id TEXT,
  modpack_download_url TEXT,
  container_id TEXT,
  container_name TEXT,
  port INTEGER NOT NULL DEFAULT 25565,
  rcon_port INTEGER NOT NULL DEFAULT 25575,
  rcon_password TEXT NOT NULL,
  ram_mb INTEGER NOT NULL DEFAULT 4096,
  max_players INTEGER NOT NULL DEFAULT 20,
  seed TEXT,
  whitelist_enabled INTEGER NOT NULL DEFAULT 0,
  online_mode INTEGER NOT NULL DEFAULT 1,
  status TEXT NOT NULL DEFAULT 'installing',   -- installing|running|stopped|error|updating
  mc_version TEXT,
  loader_type TEXT,                            -- forge|fabric|quilt|neoforge|vanilla
  auto_update INTEGER NOT NULL DEFAULT 1,
  update_interval_hours INTEGER NOT NULL DEFAULT 6,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  last_seen TEXT
, motd TEXT, difficulty TEXT NOT NULL DEFAULT 'normal', view_distance INTEGER NOT NULL DEFAULT 10, spawn_protection INTEGER NOT NULL DEFAULT 16, needs_recreate INTEGER NOT NULL DEFAULT 0, pregen_enabled INTEGER NOT NULL DEFAULT 0, pregen_radius INTEGER NOT NULL DEFAULT 3000, pregen_pause_players INTEGER NOT NULL DEFAULT 1, pregen_status TEXT, pregen_progress REAL NOT NULL DEFAULT 0, pregen_eta TEXT, pregen_message TEXT, pregen_worlds TEXT NOT NULL DEFAULT 'minecraft:overworld', pregen_world_index INTEGER NOT NULL DEFAULT 0, offsite_enabled INTEGER NOT NULL DEFAULT 0, active_profile_name TEXT, sleep_mode TEXT DEFAULT 'off', sleep_after_minutes INTEGER DEFAULT 10, hostname TEXT, bluemap_enabled INTEGER NOT NULL DEFAULT 0, bluemap_port INTEGER, geyser_enabled INTEGER NOT NULL DEFAULT 0, geyser_port INTEGER, geyser_floodgate INTEGER NOT NULL DEFAULT 1, install_error TEXT);
CREATE TABLE backups (
  id TEXT PRIMARY KEY,
  server_id TEXT NOT NULL,
  filename TEXT NOT NULL,
  path TEXT NOT NULL,
  size_bytes INTEGER DEFAULT 0,
  trigger TEXT NOT NULL DEFAULT 'manual',      -- manual|pre-update|scheduled
  modpack_version_at_backup TEXT,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
);
CREATE TABLE update_history (
  id TEXT PRIMARY KEY,
  server_id TEXT NOT NULL,
  from_version TEXT,
  to_version TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',      -- pending|success|failed|rolled-back
  changelog TEXT,
  backup_id TEXT,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
);
CREATE TABLE players (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      server_id TEXT NOT NULL,
      username TEXT NOT NULL,
      uuid TEXT,
      first_seen TEXT NOT NULL DEFAULT (datetime('now')),
      last_seen TEXT NOT NULL DEFAULT (datetime('now')),
      is_banned INTEGER NOT NULL DEFAULT 0,
      ban_reason TEXT, is_online INTEGER NOT NULL DEFAULT 0, is_op INTEGER NOT NULL DEFAULT 0, last_ip TEXT,
      UNIQUE(server_id, username),
      FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
    );
CREATE TABLE player_events (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      server_id TEXT NOT NULL,
      player_name TEXT NOT NULL,
      type TEXT NOT NULL,
      detail TEXT,
      timestamp TEXT NOT NULL DEFAULT (datetime('now')),
      FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
    );
CREATE TABLE player_sessions (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      server_id TEXT NOT NULL,
      username TEXT NOT NULL,
      joined_at TEXT NOT NULL,
      left_at TEXT,
      reason TEXT,
      FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
    );
CREATE TABLE app_settings (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE schedules (
    id TEXT PRIMARY KEY,
    server_id TEXT NOT NULL,
    name TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    trigger_type TEXT NOT NULL,
    cron TEXT,
    interval_minutes INTEGER,
    event TEXT,
    only_if_players TEXT NOT NULL DEFAULT 'any',
    steps_json TEXT NOT NULL DEFAULT '[]',
    last_run_at TEXT,
    next_run_at TEXT,
    last_status TEXT,
    last_error TEXT,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
  );
CREATE TABLE schedule_runs (
    id TEXT PRIMARY KEY,
    schedule_id TEXT NOT NULL,
    started_at TEXT NOT NULL,
    finished_at TEXT,
    status TEXT NOT NULL,
    message TEXT,
    FOREIGN KEY (schedule_id) REFERENCES schedules(id) ON DELETE CASCADE
  );
CREATE TABLE metrics_samples (
    server_id TEXT NOT NULL,
    ts INTEGER NOT NULL,
    cpu REAL,
    mem_mb INTEGER,
    players INTEGER,
    tps REAL,
    PRIMARY KEY (server_id, ts)
  );
CREATE TABLE metrics_hourly (
    server_id TEXT NOT NULL,
    ts INTEGER NOT NULL,
    cpu REAL,
    mem_mb INTEGER,
    players INTEGER,
    tps REAL,
    cpu_max REAL,
    mem_max INTEGER,
    players_max INTEGER,
    PRIMARY KEY (server_id, ts)
  );
CREATE TABLE offsite_runs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    server_id TEXT NOT NULL,
    started_at TEXT NOT NULL DEFAULT (datetime('now')),
    finished_at TEXT,
    status TEXT NOT NULL DEFAULT 'running',
    snapshot_id TEXT,
    added_bytes INTEGER DEFAULT 0,
    message TEXT,
    FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
  );
CREATE TABLE server_profiles (
    id TEXT PRIMARY KEY,
    server_id TEXT NOT NULL,
    name TEXT NOT NULL,
    modpack_id TEXT,
    modpack_name TEXT,
    modpack_source TEXT,
    modpack_version TEXT,
    modpack_version_id TEXT,
    modpack_download_url TEXT,
    mc_version TEXT,
    loader_type TEXT,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    last_used_at TEXT,
    FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
  );
CREATE TABLE server_permissions (
    user_id TEXT NOT NULL,
    server_id TEXT NOT NULL,
    perms TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, server_id),
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
  );
CREATE TABLE activity_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    at TEXT NOT NULL DEFAULT (datetime('now')),
    user_id TEXT,
    username TEXT,
    ip TEXT,
    action TEXT NOT NULL,
    server_id TEXT,
    status INTEGER,
    details TEXT
  );
CREATE TABLE api_keys (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    name TEXT NOT NULL,
    prefix TEXT NOT NULL,
    hash TEXT NOT NULL UNIQUE,
    read_only INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    last_used_at TEXT,
    expires_at TEXT,
    revoked INTEGER NOT NULL DEFAULT 0,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
  );
CREATE INDEX idx_sessions_server ON player_sessions(server_id, joined_at);
CREATE INDEX idx_sessions_player ON player_sessions(server_id, username);
CREATE INDEX idx_events_player ON player_events(server_id, player_name, id);
CREATE INDEX idx_schedules_server ON schedules(server_id);
CREATE INDEX idx_schedules_due ON schedules(enabled, trigger_type, next_run_at);
CREATE INDEX idx_schedule_runs_schedule ON schedule_runs(schedule_id, started_at DESC);
CREATE INDEX idx_metrics_samples_ts ON metrics_samples(ts);
CREATE INDEX idx_metrics_hourly_ts ON metrics_hourly(ts);
CREATE INDEX idx_offsite_runs_server ON offsite_runs(server_id, id DESC);
CREATE INDEX idx_server_profiles_server ON server_profiles(server_id);
CREATE UNIQUE INDEX idx_servers_hostname ON servers(hostname) WHERE hostname IS NOT NULL;
CREATE INDEX idx_activity_at ON activity_log(at);
CREATE INDEX idx_activity_server_at ON activity_log(server_id, at);
CREATE INDEX idx_api_keys_user ON api_keys(user_id);
CREATE INDEX idx_api_keys_hash ON api_keys(hash);
