# Craftarr v2 — Architecture cible

## 0. Objectifs mesurables (budgets)
| Mesure | v1 (estimé) | Cible v2 |
|---|---|---|
| RAM au repos (Craftarr seul, 5 serveurs) | Node ~120 Mo + nginx ~10 Mo | **≤ 35 Mo** |
| CPU au repos (aucun onglet ouvert) | polling permanent | **~0 %** (réveil uniquement sur événement) |
| Démarrage jusqu'à `/healthz` | 1–2 s | **< 150 ms** |
| JS initial (gzip) | ~250 Ko | **≤ 70 Ko** (route d'accueil) |
| Installation d'un pack de 300 mods déjà en cache | ~3–6 min | **< 15 s** (hardlinks) |
| Mise à jour d'un modpack (5 % de fichiers modifiés) | réinstallation complète + copie du monde | **delta, < 30 s hors redémarrage** |
| Sauvegarde d'un monde de 4 Go (2ᵉ passage) | ZIP complet ~2–4 min | **incrémentale ~5–20 s**, `save-off` < 1 s si le FS gère le reflink |
| Console : 10 000 lignes en rafale | gel de l'UI | **60 fps**, ≤ 1 rendu par frame |

## 1. Choix de stack

### Backend : **Go 1.23**, un seul binaire statique
- **Pourquoi Go plutôt que Node, Rust ou Bun** :
  - empreinte de 15–30 Mo ;
  - démarrage en quelques ms ;
  - concurrence native (goroutines) pour les téléchargements, les flux de logs et RCON ;
  - SDK Docker officiel (`github.com/docker/docker/client`) ;
  - compilation croisée triviale ;
  - plus maintenable que Rust pour ce domaine (beaucoup d'I/O, peu de calcul).
- Routeur HTTP : `net/http` (Go 1.22+) + **Huma v2**. Les handlers sont typés et **l'OpenAPI 3.1 est générée depuis les types Go** : plus de dérive de contrat.
- Base : **SQLite** (`modernc.org/sqlite`, pur Go, sans cgo) en WAL, `STRICT` tables, clés étrangères. Requêtes typées via **sqlc** et migrations **versionnées** via **goose** (`migrations/0001_init.sql`…), vérifiées en CI.
- Le SPA est **embarqué dans le binaire** (`embed.FS`), pré-compressé en brotli et gzip, avec un cache immuable sur les fichiers hachés. Plus besoin du conteneur nginx.
- Les journaux sont structurés (`slog`), en JSON ou en texte.

### Frontend : **SolidJS + Vite**, TypeScript strict
- Réactivité fine sans DOM virtuel : une ligne de console ou une jauge ne re-rendent **que leur nœud**, ce qui supprime L1, F1 et F6.
- Runtime d'environ 7 Ko. Routeur `@solidjs/router` ; **tout l'état de navigation est dans l'URL**.
- Client API **généré** depuis l'OpenAPI (`openapi-typescript` + `openapi-fetch`, ~6 Ko) : types partagés de bout en bout.
- Graphiques : **uPlot** (~45 Ko, Canvas), à la place de recharts (~400 Ko).
- Éditeur : **CodeMirror 6**, chargé à la demande à l'ouverture d'un fichier.
- Virtualisation : `@tanstack/solid-virtual` pour la console, les fichiers, les mods, les joueurs et le journal.
- Styles : CSS natif (custom properties, `@layer`, `color-mix`, container queries), **sans Tailwind** ni CSS-in-JS. Tokens du design system décrits en section 6.
- i18n : un fichier JSON par langue chargé à la demande ; seule la langue active est téléchargée.

> **Alternative étudiée** : garder React 19 avec le compilateur. Rejetée : même avec le compilateur, chaque ligne de console traverse la réconciliation, et le bundle de base pèse environ 45 Ko contre environ 7 Ko.

### Conteneurs (Docker Compose)
```yaml
services:
  craftarr:          # binaire Go + SPA embarquée, non-root, read_only rootfs
    image: craftarr:2
    ports: ["${UI_PORT:-1024}:8080"]
    volumes: ["./data:/data"]
    environment: [DOCKER_HOST=tcp://docker-proxy:2375, HOST_DATA_PATH=${HOST_DATA_PATH}]
    networks: [craftarr, docker-proxy]
  docker-proxy:      # tecnativa/docker-socket-proxy
    environment: [CONTAINERS=1, IMAGES=1, NETWORKS=1, INFO=1, POST=1, EVENTS=1]   # EVENTS en lecture
    networks: [docker-proxy]   # internal: true
# mc-router n'est plus un profil Compose : Craftarr crée et supprime lui-même ce conteneur depuis l'UI.
```
Deux services au lieu de trois (le routeur est piloté par l'application).

## 2. Modèle d'exécution : un « superviseur » par serveur, tout événementiel

```
           Docker /events (filtré sur label craftarr.server-id)
                              │
                     ┌────────▼────────┐
                     │   EventRouter   │──► Bus interne (canaux Go typés)
                     └────────┬────────┘
             ┌────────────────┼──────────────────────┐
   ┌─────────▼────────┐ ┌─────▼──────┐  ┌────────────▼──────────┐
   │ ServerSupervisor │ │ TaskRunner │  │ Hub temps réel (WS)   │
   │ (1 goroutine/srv)│ │ (file/srv) │  │ topics + permissions  │
   └──┬──────┬──────┬─┘ └────────────┘  └───────────────────────┘
      │      │      │
  LogTail  RCON   Stats (flux Docker, n'existe que s'il y a des abonnés ou si l'historique en a besoin)
```

- **État** : machine à états explicite par serveur :
  - états : `provisioning → stopped ⇄ starting → running → stopping`, plus `sleeping`, `crashed`, `updating`, `error` ;
  - transitions déclenchées par les **événements Docker** (`start`, `die` + exitCode, `oom`, `health_status`, `restart`) et par la ligne de log « Done » ;
  - aucun polling d'`inspect`. `GET /servers` lit l'état **en mémoire**.
- **Crash en boucle** : compteur des `die` avec exitCode ≠ 0 sur une fenêtre glissante. Réaction immédiate au lieu d'un tick de 60 s.
- **LogTail** : un seul `docker logs --follow` par serveur en marche, vers un **tampon circulaire** (par défaut 10 000 lignes, ~1,5 Mo).
  - Les nouveaux abonnés reçoivent le tampon en **un message**.
  - Le flux est envoyé **par lots toutes les 50 ms** au maximum.
  - Le parseur d'événements joueurs est un automate compilé une fois, avec requêtes préparées en cache et écritures groupées en transaction toutes les 250 ms.
- **RCON** : **une connexion persistante** par serveur en marche, avec reconnexion en backoff exponentiel plafonné (1 s → 30 s), multiplexage par identifiant de requête et file d'attente. Les relevés `list` et TPS ne tournent que quand quelqu'un regarde **ou** à la minute d'historique. Leur résultat est partagé.
- **Télémétrie sans faux zéro** : chaque valeur est de type `{ value, at, source, stale }`. Si RCON est indisponible, `players = null` et l'UI affiche « — · RCON en reconnexion ». L'historique enregistre `NULL`, jamais 0.
- **Stats Docker** : `ContainerStats(stream=true)`, un flux par serveur, ouvert seulement quand il y a au moins un abonné ou un échantillonnage d'historique, refermé 10 s après le dernier abonné.
- **Agrégation** : à chaque fin d'heure, une seule requête `INSERT … SELECT` sur l'heure écoulée, plus une purge par lots.

## 3. Temps réel : un seul WebSocket multiplexé
- Endpoint `/api/ws`, authentifié par cookie de session (ou par clé API dans le sous-protocole).
- Messages JSON compacts `{t:"sub", topic:"srv:<id>:logs"}`. Topics : `srv:<id>:state`, `:logs`, `:stats`, `:players`, `:tasks`, `fleet`, `host`.
- **Permissions vérifiées à l'abonnement et à chaque publication** : corrige la fuite L4 (fin des `io.emit` globaux).
- Contre-pression : un client lent voit ses lots de logs fusionnés, au maximum 1 Mo en attente, puis il est déconnecté.
- Pas de fallback en long-polling. Reconnexion côté client avec `resumeFrom: seq` pour ne pas recevoir deux fois les mêmes lignes.

## 4. Tâches longues : TaskRunner
Installation, mise à jour, sauvegarde, restauration, import, prégénération et changement d'installation deviennent des **tâches** :
- persistées dans `tasks` (id, server_id, kind, state, progress, phase, bytes_done/total, rate, eta, log, error) ;
- **une tâche exclusive par serveur** (remplace `serverLock`), les autres se mettent en file, visibles et annulables ;
- reprenables : chaque phase écrit un point de reprise ; au démarrage, les tâches `running` sont reprises ou annulées proprement (remplace `.update-state.json`) ;
- progression poussée sur `srv:<id>:tasks`, consommée par les barres dot-matrix de l'UI ;
- les endpoints renvoient `202 Accepted` + `taskId` : plus aucune requête HTTP bloquée pendant des minutes (B4).

## 5. Stockage, téléchargements et mises à jour

### 5.1 Cache adressé par contenu (CAS)
```
/data/cache/blobs/sha256/ab/cd/abcdef…   (fichiers en lecture seule)
/data/cache/index.db                     (url → sha256, sha1/sha512 éditeurs, taille, last_used, refs)
/data/servers/<id>/server/mods/x.jar  → hardlink vers le blob
```
- Chaque JAR, server pack et installeur de loader n'est téléchargé **qu'une fois pour toute l'instance**. Installer un pack déjà vu revient à créer des hardlinks (quelques ms par fichier).
- Hash vérifié **pendant le flux** (sha1/sha512 de l'éditeur + sha256 interne), écriture `.part` puis `rename` atomique.
- **Reprise `Range`** : un `.part` existant reprend à `If-Range` + `Range: bytes=n-`, en revalidant l'ETag.
- **Pool de téléchargement continu** (et non par lots) :
  - 16 workers au total, 6 par hôte ;
  - HTTP/2 multiplexé, `Accept-Encoding` ;
  - débit global et par tâche mesuré (EWMA) pour l'ETA.
- Ramasse-miettes : blob non référencé depuis plus de 30 jours, ou au-delà d'un quota disque réglable.
- Repli si `/data/cache` et `/data/servers` ne sont pas sur le même système de fichiers : copie avec reflink (`FICLONE`) si possible, sinon copie simple.

### 5.2 Extraction
- Extracteur ZIP en flux (`archive/zip` + `io.Copy`) :
  - zip-slip, liens symboliques, chemins absolus et octets nuls refusés ;
  - plafonds de taille réelle et de ratio de compression (anti zip-bomb) ;
  - **jamais d'archive entière en RAM** (fin de AdmZip).
- Pour `modJar` : lecture du répertoire central et des seules entrées utiles (`fabric.mod.json`, `META-INF/mods.toml`…), avec **mise en cache des métadonnées par sha256** pour que chaque JAR ne soit analysé qu'une fois.

### 5.3 Mises à jour delta des modpacks
1. Résolution du manifeste cible (CurseForge `manifest.json`, Modrinth `modrinth.index.json`, server pack listé via son répertoire central lu en `Range` sans téléchargement complet).
2. **Plan de différences** entre l'arbre installé (indexé par sha256 dans `installed_files`) et l'arbre cible : `add`, `remove`, `replace`, `keep`. Les fichiers de config modifiés par l'utilisateur sont détectés (hash différent de celui d'origine) puis conservés ou fusionnés selon la règle du pack.
3. Préchargement de tous les blobs manquants dans le CAS **pendant que le serveur tourne** (zéro interruption pendant le téléchargement).
4. Courte interruption :
   - arrêt ;
   - sauvegarde incrémentale (quelques secondes) ;
   - application du plan sous forme de hardlinks dans `server.next/` (seuls mods, config, loader et `libraries` sont touchés) ;
   - `rename` atomique ;
   - **le monde n'est ni copié ni déplacé**.
5. Démarrage et vérification de santé (ligne Done + premier TPS). En cas d'échec, retour arrière par `rename` inverse, ce qui est instantané.

### 5.4 Sauvegardes
- **Moteur unique : restic** (binaire embarqué dans l'image), avec un dépôt **local** `/data/backups/repo` et le dépôt hors site optionnel.
  - Déduplication par chunks à taille variable et compression **zstd « auto »** : restic détecte l'incompressible et ne recompresse pas les `.mca` déjà compressés.
  - Incrémental naturel : un 2ᵉ passage sur 4 Go peu modifiés transfère quelques dizaines de Mo.
- **Interruption minimale** :
  1. `save-off`, puis `save-all flush` en **attendant la ligne `Saved the game`** sur le flux de logs (timeout adaptatif, pas de pause fixe de 2 s) ;
  2. si le système de fichiers gère le reflink (btrfs, XFS, ZFS) : instantané CoW du monde en moins de 100 ms, puis `save-on` **immédiatement**, et restic sauvegarde l'instantané en arrière-plan ;
  3. sinon : restic directement sur le monde pendant le `save-off` (incrémental, donc court), puis `save-on`.
- Rétention par serveur (dernières N, quotidiennes, hebdomadaires, mensuelles), configurable dans l'UI.
- Hors site : `restic copy` du dépôt local vers le distant, sans relire le monde.
- Export ZIP à la demande : généré en flux, `.mca`, `.jar` et `.png` en mode **store**, le reste en deflate niveau 1.
- Les métadonnées des sauvegardes survivent à la suppression d'un serveur (`servers.deleted_at` au lieu d'un `ON DELETE CASCADE`).

### 5.5 Installations (profils)
Une nouvelle installation est un hardlink-farm de l'actuelle (instantané). Le changement d'installation se fait par `rename`. La taille affichée est la taille **unique** (blobs non partagés), calculée de façon incrémentale.

## 6. Schéma de base (extrait)
```sql
-- 0001_init.sql (STRICT, horodatages en INTEGER epoch ms UTC)
CREATE TABLE servers (id TEXT PRIMARY KEY, slug TEXT UNIQUE NOT NULL, name TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('modpack','vanilla','paper','purpur','fabric')),
  source TEXT, pack_id TEXT, pack_version_id TEXT, mc_version TEXT, loader TEXT, loader_version TEXT,
  ram_mb INTEGER NOT NULL CHECK (ram_mb BETWEEN 512 AND 262144), port INTEGER UNIQUE,
  created_at INTEGER NOT NULL, deleted_at INTEGER) STRICT;
CREATE TABLE server_settings (server_id TEXT PRIMARY KEY REFERENCES servers(id), doc TEXT NOT NULL,  -- JSON validé par schéma
  applied_hash TEXT NOT NULL, pending_hash TEXT NOT NULL) STRICT;  -- diff ⇒ « s'appliquera au redémarrage »
CREATE TABLE secrets (owner TEXT, name TEXT, nonce BLOB, ciphertext BLOB, PRIMARY KEY(owner,name)) STRICT; -- RCON, clés API sources, restic
CREATE TABLE tasks (...); CREATE TABLE installed_files (server_id, path, sha256, origin, PRIMARY KEY(server_id,path));
CREATE TABLE players (...); CREATE TABLE sessions (...); CREATE TABLE player_events (...);  -- rétention réglable (chat 90 j)
CREATE TABLE metrics_minute (...); CREATE TABLE metrics_hour (...);
CREATE TABLE backups (id, server_id, repo, snapshot_id, bytes_added, bytes_total, trigger, created_at);
CREATE TABLE users (...); CREATE TABLE server_grants (user_id, server_id, perms INTEGER /* bitmask */);
CREATE TABLE api_keys (...); CREATE TABLE audit_log (...); CREATE TABLE schedules (...); CREATE TABLE schedule_runs (...);
```
- Les réglages extensibles vivent dans un **document JSON validé** (JSON Schema généré depuis les structs Go) au lieu de 45 colonnes.
- Les secrets sont chiffrés en AES-256-GCM dans une table dédiée et **ne sont jamais sérialisés** : les DTO de réponse sont des structs dédiées (liste blanche de champs), ce qui corrige S1.

## 7. Sécurité
- Session : cookie `__Host-craftarr` en `HttpOnly; Secure; SameSite=Strict`, identifiant aléatoire stocké côté serveur (révocable). CSRF couvert par SameSite + en-tête `X-Craftarr: 1` exigé sur les mutations.
- Mots de passe en argon2id ; TOTP + 10 codes de secours ; clés API hachées en SHA-256.
- RBAC en bitmask, vérifié dans un middleware **déclaratif par route** (annotation Huma) : la règle vit à côté du handler. Fin des regex sur les chemins.
- CSP stricte servie par le binaire (`script-src 'self'`, sans `unsafe-inline` pour les styles grâce aux classes CSS), descriptions HTML assainies côté serveur (bluemonday) puis rendues dans un conteneur isolé.
- RCON : mot de passe passé au conteneur via un **fichier** monté en lecture seule (`RCON_PASSWORD_FILE`), jamais exposé dans l'environnement ni dans l'API.
- Restic : environnement minimal construit explicitement (pas de `process.env`).
- La permission « console » distingue « lecture » et « commandes ». Les commandes dangereuses (`op`, `stop`, `whitelist off`, `deop`) exigent le droit correspondant.

## 8. Arborescence du dépôt v2
```
v2/
  cmd/craftarr/            main.go (serve, reset-password, migrate)
  internal/
    api/                   handlers Huma, DTO, middleware RBAC
    supervisor/            machine à états, LogTail, RCON, stats
    docker/                client, événements, resolver d'image/Java/loader
    tasks/                 runner, checkpoints
    content/               CAS, downloader, extracteur, sources (curseforge, modrinth, custom), modpack diff
    backup/                restic local/offsite, snapshot reflink
    players/ nbt/ diag/ schedule/ router/ notify/ auth/
    store/                 sqlc + migrations goose
    realtime/              hub WS
  web/                     SolidJS (src/routes, src/ui, src/motion, src/covers)
  mockups/                 maquettes HF (Phase 2)
  docs/                    01-audit, 02-parite, 03-architecture
  docker-compose.yml  Dockerfile (multi-stage → distroless/static)
```

## 9. Design system : principes
- **Typographie** :
  - **Zodiak** (titres, noms de serveurs, chiffres clés, *display* uniquement, jamais sous 18 px) ;
  - **Inter** (interface, 13–15 px, `font-feature-settings: "cv11","ss01","tnum"` sur les chiffres) ;
  - **JetBrains Mono** (console, adresses, métriques), en 300 ou 400.
- **Surfaces** : clair « porcelaine » (`#F7F6F3` / cartes `#FFFFFF`) et sombre « graphite » (`#0E0E10` / `#151517`), bordures de 1 px à 8 % d'opacité, micro-ombres sur deux couches (contact + ambiance), rayons 10 et 14 px.
- **Couleur** : neutre par défaut ; la couleur vit dans les **pochettes de biomes** (2 à 3 tons par serveur, issues de la série d'affiches NT) et dans les **états** (en ligne, transition, alerte, erreur), avec un doublet forme + couleur pour le daltonisme.
- **Texture** : halftone, dither de Bayer, scanlines, pointillé et hachures, **uniquement** dans les pochettes, l'effet LED des jauges et barres, et les transitions d'état. Jamais en fond de page.
- **Icônes** : grille de 24, trait de 1,75 px à 20 px, coins arrondis à la Keyline ; état actif = passage du **trait au plein** (ou bicolore avec plaque à 40 %).
- **Mouvement** : ressorts critiques (raideur 380, amortissement 32) pour la navigation ; ondes halftone sur les transitions d'état ; LED dot-matrix pour toute progression. Un **seul rAF actif à la fois**, qui s'arrête dès qu'il n'y a plus rien à animer (0 % CPU au repos). `prefers-reduced-motion` remplace tout par des fondus de 120 ms.
