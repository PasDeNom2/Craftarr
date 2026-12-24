# Craftarr ⛏️

> **Old version (2.x), kept for reference.** Craftarr 3, at the root of this repository, replaces it. To install this one, use the `v2.14.0` tag: `git checkout v2.14.0`.

Self-hosted Minecraft server manager with a modern web interface.  
Deploy vanilla, modpacks (CurseForge / Modrinth) and custom packs in a few clicks — all from your browser.

![GitHub tag](https://img.shields.io/github/v/tag/PasDeNom2/Craftarr?label=version)
![License](https://img.shields.io/github/license/PasDeNom2/Craftarr)

---

## Features

- **Unified catalogue** — CurseForge + Modrinth + custom sources in one view
- **Pack contents before install** — mods, resource packs and shaders of any version, searchable and sortable
- **One-click deploy** — smart install form with real-time progress bar
- **Server dashboard** — status, RAM/CPU metrics, live console, RCON commands
- **Players panel** — online status in real-time, join/leave history, ban/unban
- **Auto-updater** — periodic modpack update check, pre-update backup, one-click rollback
- **Modpack check** — compares the installed mods with what the modpack expects, then downloads missing or damaged files one by one
- **Resumable installs** — live progress (files, speed, warnings); after a failure, resume without downloading everything again
- **Automatic backups** — worlds, configs, plugins saved as timestamped `.zip`, plus optional incremental **offsite copies with restic** (S3, SFTP, REST, folder)
- **Paper & Purpur** — plugin servers with a built-in Modrinth plugin installer
- **Per-mod updates** — see and apply new compatible versions of each installed mod or plugin
- **Task scheduler** — cron / interval / event triggers (crash, empty server…), announced restarts, commands, backups
- **Sleep when empty** — pause the Java process or stop the container, woken up when a player connects
- **One port, many servers** — optional subdomain routing with mc-router (`survival.mc.example.com`)
- **Metrics history** — RAM, CPU, TPS and players kept for 30 days
- **Diagnostics** — spark profiler, crash reports with automatic summary, one-click mclo.gs sharing
- **Web map & crossplay** — BlueMap and Geyser + Floodgate (Bedrock players) in one click
- **Server profiles** — keep several installations of a server and switch between them
- **Accounts** — multiple users, per-server permissions, 2FA (TOTP), activity log
- **API** — revocable API keys and full OpenAPI documentation (`/api/openapi.json`)
- **Multi-source** — add your own modpack APIs with a JSON field mapper
- **Multilingual** — 17 languages (EN, FR, ES, DE, PT, IT, RU, ZH, JA, KO, AR, PL, NL, TR, UK, SV, CS)

Developers: see [docs/EXTENSIONS.md](docs/EXTENSIONS.md) to add a feature.

---

## Quick start

### Requirements

- **Docker** ≥ 24
- **Docker Compose** v2
- A **CurseForge API key** (free) if you want to browse CurseForge modpacks

### 1 — Clone the repo

```bash
git clone https://github.com/PasDeNom2/Craftarr.git
cd Craftarr
```

### 2 — Start

**Linux / macOS:**
```bash
./setup.sh
```

**Windows (Docker Desktop):**
```bat
setup.bat
```

The script checks Docker, creates `.env`, builds the images, waits until everything is healthy, then prints the URL and the setup token. Run it again at any time to update after a `git pull`.

> **Manual start** — `docker compose up -d --build --wait` works on its own; `.env` is optional (see `.env.example`).

### 3 — Open the UI

```
http://localhost:1024
```

On first start, the UI asks you to create the admin account. To prove you own the server, it asks for a **setup token**, printed by the setup script and in the backend logs:

```bash
docker compose logs backend | grep -i "jeton"
```

### 4 — Add a CurseForge API key *(optional)*

1. Go to <https://console.curseforge.com>
2. Sign in or create a free account
3. Generate a key under **API Keys**
4. Paste it in `.env` → `CURSEFORGE_API_KEY=your-key`  
   **or** directly in the UI: **Settings → API Sources**

---

## Environment variables

| Variable | Default | Description |
|---|---|---|
| `UI_PORT` | `1024` | Port exposed for the web UI |
| `CURSEFORGE_API_KEY` | — | CurseForge API key (required for CurseForge catalogue) |
| `MODRINTH_API_KEY` | — | Modrinth API key (optional) |
| `UPDATE_CHECK_INTERVAL_HOURS` | `6` | Hours between two modpack update checks, 1–23 (`0` = disabled) |
| `BACKUP_INTERVAL_HOURS` | `6` | Automatic backups of running servers (`0` = disabled) |
| `BACKUP_KEEP` | `8` | Number of automatic backups kept per server (manual backups are never pruned) |
| `TZ` | host (setup script), else UTC | Time zone of schedules and game logs |
| `ROUTER_PORT` | `25565` | Port of the optional subdomain router |
| `COMPOSE_PROJECT_NAME`, `CRAFTARR_NAME` | `craftarr` | Names used by the containers and network (see below) |
| `HOST_DATA_PATH` | *(detected)* | Only if automatic detection fails: absolute host path of the project folder |

> Secrets (JWT secret, encryption key) are **auto-generated** on first start and stored in `data/secrets.json`. Never commit this file.

### Development and production on the same machine

Clone the repo in two folders. In the `.env` of the second one, set a different port and different names:

```dotenv
UI_PORT=1025
COMPOSE_PROJECT_NAME=craftarr-dev
CRAFTARR_NAME=craftarr-dev
```

Each installation keeps its own `data/` folder, containers and network. Give their Minecraft servers different ports.

---

## Data structure

```
data/
├── craftarr.db        ← SQLite database (servers, players, backups metadata)
├── secrets.json       ← Auto-generated secrets — do NOT commit
├── backups/
│   └── {server-id}/   ← Timestamped .zip snapshots (kept when a server is deleted)
└── servers/
    └── {server-id}/
        └── server/    ← Bind-mounted into the Minecraft container
            ├── world/
            ├── mods/
            └── config/
```

---

## Useful commands

```bash
# View backend logs
docker compose logs -f backend

# View frontend logs
docker compose logs -f frontend

# Restart after .env changes
docker compose up -d --force-recreate

# Stop (your data stays in ./data; Minecraft servers keep running)
docker compose down

# Update by hand (or use the button in the interface, see below)
git pull && ./setup.sh
```

### Updating Craftarr

When a new version is published, administrators see an **Update** button in the sidebar (also in **Settings → Craftarr version**). One click downloads the version, builds it while Craftarr keeps running, then restarts Craftarr. Minecraft servers are not touched. If the new version does not start, the previous one is put back along with its database.

- The one-click update refuses to run if Craftarr's own files were modified on the machine: your changes are never overwritten. `.env` and `data/` are always kept.
- Craftarr asks GitHub for the list of versions every 6 hours at most, while an administrator has the interface open.
- Versions before 2.13.0 do not have the button: update once by hand.

**Publishing a version** (maintainers): set the number in `backend/VERSION`, commit, then push the tag `vX.Y.Z`. The commit message becomes the "What's new" text. CI refuses a tag that does not match `backend/VERSION`.

---

## Reverse proxy (HTTPS)

It is strongly recommended **not** to expose Craftarr directly to the internet.  
Use a reverse proxy such as **Nginx Proxy Manager**, **Traefik**, or **Caddy**.

Example minimal Nginx config:

```nginx
server {
    listen 443 ssl;
    server_name craftarr.yourdomain.com;

    location / {
        proxy_pass http://localhost:1024;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
    }
}
```

> The `Upgrade` / `Connection` headers are required for WebSocket (live console, metrics).

---

## API

Craftarr exposes a full HTTP API (OpenAPI 3.1) and revocable API keys.

- Create keys in **API → API keys** (up to 25 active per user, optional read-only mode and expiry). A key inherits your account's permissions, but can never manage keys, passwords or 2FA.
- Send the key as `X-API-Key: cra_…` or `Authorization: Bearer cra_…` (also accepted by Socket.io).
- The specification is public at `GET /api/openapi.json`; the UI has a searchable version with `curl` examples.

```bash
curl -X POST -H "X-API-Key: cra_YOUR_KEY" \
  https://craftarr.example.com/api/servers/<SERVER_ID>/start
```

---

## Single port and sleep mode

- **One port, one subdomain per server** — point a wildcard DNS record (`*.mc.example.com`) to the host, start the router, then enable it in **Settings**:
  ```bash
  docker compose --profile router up -d
  ```
  Players join `<subdomain>.<domain>` on `ROUTER_PORT` (25565).
- **Sleep when empty** (server **Settings** tab):
  - *Pause* freezes the Java process after *N* minutes without players (frees the CPU) and resumes on connection.
  - *Stop* stops the container (frees the RAM); the router starts it again when a player connects.

---

## Troubleshooting

**Minecraft servers start with an empty world, or their files don't appear in `data/servers`**  
→ Craftarr could not detect the host path of its data folder. Set `HOST_DATA_PATH` in `.env` to the absolute path of the project folder and run the setup script again.

**Port already in use**  
→ Change `UI_PORT` in `.env` and run `docker compose up -d --force-recreate`.

**Admin password lost**  
→ Reset it from the backend container (a random password is printed if you omit it):  
```bash
docker exec -it craftarr-backend node src/scripts/reset-password.js [username] [new-password]
```

**Simple Voice Chat doesn't work**  
→ Craftarr publishes the voice chat on the **same port number as the server, in UDP**. Forward that port in **UDP** on your router (in addition to TCP), then click **Recreate** on the server once.

**Lag, rubber-banding or high ping on Windows (Docker Desktop)**  
→ Docker Desktop relays every connection through a userspace proxy, which adds latency and hides players' real IPs. Enabling WSL mirrored networking removes it: add `networkingMode=mirrored` under `[wsl2]` in `%UserProfile%\.wslconfig`, then run `wsl --shutdown` and restart Docker Desktop (this stops every container).

**CurseForge modpacks don't appear**  
→ Check that `CURSEFORGE_API_KEY` is set and valid in `.env` or in Settings → API Sources.

---

## Local development

Requires **Node.js 22+** (the Docker images use Node 24 LTS).

```bash
# Backend — http://localhost:3000
cd backend && npm ci && npm run dev

# Frontend — http://localhost:5173 (proxied to :3000)
cd frontend && npm ci && npm run dev
```

### Tests

```bash
cd backend && npm run typecheck && npm test
cd frontend && npm run lint && npm test && npm run build
```

The suite covers installs (downloads, hashes, `.mrpack`, zip-slip), modpack updates with rollback, backups/restore/world import, auth hardening and the HTTP API (a real backend is started on a temporary data folder — no Docker needed). CI runs it on every push, along with a full installation through `setup.sh` (`.github/workflows/ci.yml`).

---

## Tech stack

| Layer | Technology |
|---|---|
| Backend | Node.js 24 + Express + Socket.io |
| Frontend | React 18 + Vite + TailwindCSS |
| Database | SQLite (better-sqlite3) |
| Minecraft containers | itzg/minecraft-server |
| Docker API | dockerode (via `docker-socket-proxy`) |
| Encryption | AES-256-GCM (native Node.js crypto) |
| Auth | JWT (7 days) + bcrypt |

### Compose services

The `docker-compose.yml` stack runs 3 services, plus an optional one:

- **`docker-proxy`** (`tecnativa/docker-socket-proxy`) — mounts `/var/run/docker.sock:ro` on an isolated internal network (`docker-proxy`) shared only with `backend`
- **`backend`** — Node.js API and WebSocket server running as non-root (`node`, UID 1000), connected to `docker-proxy` over TCP and to Minecraft containers on the `craftarr` bridge network
- **`frontend`** — Nginx serving the React SPA and proxying `/api` and `/socket.io` to `backend`
- **`mc-router`** (`router` profile only) — routes players to the right server by subdomain

---

## Security

- **Docker socket proxy** — `/var/run/docker.sock` is mounted read-only on `docker-proxy` on an `internal: true` network shared exclusively with `backend`. Only required endpoints (`CONTAINERS`, `IMAGES`, `NETWORKS`, `INFO`, `POST`) are enabled (`EXEC`, `VOLUMES`, `SWARM`, `BUILD`, etc. are disabled)
- **Non-root backend** — `backend` drops root privileges at startup via `su-exec node` (UID 1000) after aligning `/data` ownership
- **CSP & security headers** — Nginx enforces `Content-Security-Policy`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`, and `X-Frame-Options: DENY` on all responses
- All secrets are auto-generated on first start and stored in `data/secrets.json` — keep this file private
- Third-party API keys are stored **AES-256-GCM encrypted** in SQLite
- Do **not** expose the UI directly to the internet without a reverse proxy + HTTPS
