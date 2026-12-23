# Craftarr v2 — Phase 1 : audit du Craftarr existant

> Périmètre : `Craftarr-main/` (backend Node 24 + Express 5 + Socket.io, frontend React 18 + Vite + Tailwind, SQLite, Docker Compose 3 services + mc-router optionnel).
> Environ 110 routes HTTP, 39 services backend, 85 composants frontend, 17 langues.
> Chaque constat renvoie au fichier source. Sévérité : 🔴 critique · 🟠 important · 🟡 gêne / dette.

---

## 1. Inventaire exhaustif des fonctionnalités

Inventaire établi à partir des routes (`backend/src/routes/**`), des services, des écrans React et des fichiers i18n. La matrice de parité (`02-parite.md`) reprend chaque ligne avec son emplacement dans la v2.

### 1.1 Installation et accès
- Premier démarrage : jeton de configuration affiché dans les logs du backend, puis création du compte admin (`routes/auth.js` `/setup`, `/setup-needed`).
- Connexion avec un JWT de 7 jours stocké en `localStorage` ; `token_version` invalide toutes les sessions au changement de mot de passe.
- 2FA TOTP : statut, configuration avec QR, activation, désactivation, vérification à la connexion (`features/accounts.js`).
- Changement de mot de passe ; réinitialisation en CLI (`scripts/reset-password.js`).
- Anti-brute-force : 10 échecs / 15 min sur login, setup et 2FA ; limite globale de 600 requêtes/min.

### 1.2 Comptes, rôles et API
- Utilisateurs : liste, création, édition, désactivation, suppression ; rôles `admin` et `user`.
- Permissions par serveur : `view, console, power, files, players, backups, manage` (`middleware/permissions.js`).
- Journal d'activité : toute requête non-GET authentifiée est enregistrée (utilisateur, IP, action normalisée, serveur, statut), avec purge périodique.
- Clés API `cra_…` : 25 au maximum par utilisateur, lecture seule possible, expiration, révocation, `last_used_at`. Elles héritent des droits du compte, et les routes sensibles leur sont interdites.
- Spécification OpenAPI 3.1 publique (`/api/openapi.json`) et documentation interactive intégrée (`pages/api.jsx`, 36 Ko).

### 1.3 Catalogue et création de serveurs
- Catalogue unifié CurseForge + Modrinth + sources personnalisées : recherche, détail (description HTML ou Markdown), mods du pack, versions.
- Sources d'API : ajout, édition, activation, test, export, import ; correspondance de champs JSON pour les API personnalisées ; clés chiffrées en AES-256-GCM.
- Déploiement d'un modpack : nom, version, RAM, port (auto ou manuel, avec détection de conflit), joueurs max, seed, liste blanche, mode en ligne, mise à jour automatique, prégénération (rayon, dimensions).
- Serveur « vierge » : Vanilla, Paper, Purpur (versions via Mojang, Fill v3, Purpur API), Fabric automatique si on demande la prégénération sur Vanilla.
- Progression d'installation en temps réel (`install:progress`), logs du setup, confirmation quand un pack n'a pas de server pack (client pack sans les mods client-only, liste `cf-exclude-include.json`).
- Server packs « fat », « thin » (ServerStarter lancé dans un conteneur JDK temporaire) et imbriqués (remontée automatique du sous-dossier).
- Détection fine du loader et de la version de Java : NeoForge, Forge, Fabric, Quilt ; Java 8, 16, 17, 21 ou 25 (`mcVersion.js`, `docker.js`).
- Conseils de RAM selon le nombre de mods et la RAM de l'hôte.

### 1.4 Cycle de vie
- Démarrer, arrêter (délai de 120 s), redémarrer (avec confirmation si des joueurs sont connectés), recréer le conteneur, réinstaller (le monde est conservé), télécharger les mods manquants, supprimer (avec ou sans les sauvegardes).
- Statuts : `installing, starting, running, stopped, error, updating`, plus `sleeping` (dérivé).
- Verrou par serveur pour empêcher deux opérations concurrentes (`serverLock.js`).
- Coupe-circuit de crash en boucle : 3 redémarrages en 10 min, le conteneur est arrêté et une notification part (`crashGuard.js`).
- Reprise après interruption d'une mise à jour, réconciliation des états au démarrage.
- Correctifs automatiques : RCON injecté dans `default-server.properties`, port UDP de Simple Voice Chat, marqueurs du loader, flags Aikar, GC périodique, `MALLOC_ARENA_MAX`.
- Icône du serveur (PNG redimensionné en 64 px), MOTD, nom.

### 1.5 Console et RCON
- Flux de logs en direct (Docker `logs --follow`), historique de 300 lignes filtré du bruit RCON.
- Commandes RCON, saisie avec historique et autocomplétion (`CommandInput.jsx`), codes couleur Minecraft (`McText.jsx`).
- Panneau live, et diagnostics en ligne (`logDiagnostics.js` : mod manquant, mémoire, Java…).

### 1.6 Métriques
- Temps réel : CPU, RAM, joueurs, TPS (1/5/15 min selon le loader), uptime ; Docker toutes les 2 s, RCON toutes les 15 s.
- Historique : un échantillon par minute conservé 48 h, puis un agrégat horaire (moyenne et max) conservé 30 jours (`metricsHistory.js`).

### 1.7 Joueurs
- Liste (en ligne, bannis, recherche, tri), synchronisation de la présence (logs + RCON `list`).
- Vue d'ensemble : joueurs uniques, nouveaux, actifs, pic, sessions, temps de jeu moyen, heures de pointe, 30 derniers jours.
- Profil (`PlayerProfile.jsx`, 30 Ko) :
  - données lues dans le monde : santé, faim, XP, mode de jeu, position et dimension, inventaire, armure, coffre de l'Ender ;
  - statistiques : blocs minés, objets craftés et utilisés, mobs tués, causes de mort, distances ;
  - succès, sessions, journal (connexions, chat, commandes, morts, succès, sanctions), dernière IP.
- Actions : expulser, avertir, bannir ou débannir avec motif, op/deop, copier la commande de téléportation.
- Liste blanche : ajout, retrait, activation.

### 1.8 Mods et plugins
- Liste des mods installés : métadonnées lues dans les JAR (`modJar.js`), activation/désactivation, corbeille.
- Recherche et installation depuis Modrinth et CurseForge, en tenant compte du loader et de la version.
- Envoi d'un JAR, contrôle des dépendances et correction automatique des dépendances manquantes.
- Mises à jour mod par mod : détection par hash, versions compatibles, application en lot.
- Mises à jour du modpack : vérification périodique (6 h), choix de la version, changelog, sauvegarde avant mise à jour, installation à part puis bascule, retour arrière automatique, historique, report si des joueurs sont connectés.

### 1.9 Sauvegardes et monde
- Sauvegardes ZIP locales (mondes, dimensions Bukkit, fichiers de config, `config/`, `plugins/`) : manuelles, avant mise à jour, planifiées (`BACKUP_INTERVAL_HOURS`, rétention `BACKUP_KEEP`), avec contrôle de l'espace disque.
- Restauration : vérification de l'archive, extraction à part, arrêt, bascule, redémarrage.
- Sauvegardes orphelines (serveurs supprimés) : liste, téléchargement signé, suppression.
- Hors site avec restic (S3, SFTP, REST, dossier) : dépôt, mot de passe, variables d'environnement, rétention quotidienne/hebdomadaire/mensuelle, test, initialisation, envoi par serveur (manuel ou automatique), liste des instantanés, restauration.
- Import d'un monde en ZIP (2 Go max), export du monde par lien signé.
- Prégénération Chunky : installation automatique (mod ou plugin), rayon, dimensions, pause quand des joueurs sont connectés, progression, ETA, redémarrage.
- Profils : plusieurs installations ou mondes pour un même serveur, création, duplication, activation (bascule par renommage), renommage, suppression, taille sur disque.

### 1.10 Fichiers
- Explorateur : lister, créer un dossier, renommer, supprimer, envoyer (1 Go par fichier), télécharger par jeton, aperçu brut des images.
- Éditeur de texte avec coloration, contrôle de modification concurrente (`baseMtime`), écriture atomique.
- Éditeur NBT : `level.dat` et `*.dat` / `*.nbt` convertis en SNBT éditable.
- Protection contre la sortie du dossier (traversée, liens symboliques).

### 1.11 Diagnostics
- Rapports de crash et logs (liste, lecture, résumé automatique, identification du mod en cause).
- Profileur Spark : installation, profilage, URL du rapport.
- Partage sur mclo.gs en un clic.

### 1.12 Automatisations (planificateur)
- Déclencheurs : cron (parseur maison), intervalle, événements (`server:started`, `stopped`, `crashed`, `player:join`, `player:leave`, `server:empty`).
- Étapes : `say`, `wait`, `command`, `power` (start/stop/restart), `backup`. Condition « seulement si des joueurs sont connectés ».
- Modèles prédéfinis (redémarrage annoncé, sauvegarde quotidienne), exécution manuelle, historique (50 exécutions par tâche).

### 1.13 Réseau, veille et extensions
- Routeur par sous-domaine (mc-router) : domaine, activation, statut, sous-domaine par serveur. Le routeur doit être lancé en CLI avec le profil Compose.
- Veille : `pause` (autopause du processus Java) ou `stop` (autostop du conteneur, réveil par mc-router), délai réglable.
- BlueMap : carte web, port, activation et désactivation.
- Geyser + Floodgate : joueurs Bedrock, port UDP, activation et désactivation, contrôle de compatibilité.

### 1.14 Notifications, apparence et internationalisation
- Webhook Discord ou Slack : crash en boucle, sauvegarde en échec, mise à jour réussie ou annulée ; bouton de test ; valeur possible dans `.env`.
- Thèmes sombre, clair et système ; mode daltonien ; barre latérale repliable.
- 17 langues, dont l'arabe (RTL), avec des fichiers de traduction par fonctionnalité.

### 1.15 Hôte et infrastructure
- Avertissement quand la RAM demandée dépasse celle de l'hôte, Docker via `docker-socket-proxy`, backend non-root, CSP nginx, health check.

---

## 2. Critique technique module par module

### 2.1 Architecture générale
| # | Constat | Source | Sév. |
|---|---|---|---|
| A1 | Douze boucles de fond indépendantes qui se recouvrent : Docker toutes les 2 s, RCON toutes les 15 s, historique toutes les 60 s, crashGuard 60 s, filet de sécurité des logs 60 s, pregen, scheduler 30 s, purge du journal, backups, updater, cache de veille par `decorate()`, polling frontend. Aucune source de vérité commune pour l'état d'un serveur. | `metrics.js`, `metricsHistory.js`, `crashGuard.js`, `websocket/logs.js:212`, `scheduler.js:5` | 🟠 |
| A2 | Événements Docker désactivés (`EVENTS=0` dans le proxy). L'état des conteneurs est donc deviné par polling (`inspect` à chaque `GET /api/servers`, `inspect` chaque minute dans crashGuard) et par la détection de la ligne `Done (` dans les logs. | `docker-compose.yml:13`, `lifecycle.js:53`, `crashGuard.js:32` | 🔴 |
| A3 | Migrations « idempotentes » par `ALTER TABLE` en aveugle, dont l'échec est avalé par une regex, sans numéro de version. Le schéma réel dépend de l'historique de chaque installation. `schema.sql` ne reflète que 20 % du schéma. | `config/database.js:29-113` | 🟠 |
| A4 | Contrat API non typé : `formatServer` renvoie `...row`, c'est-à-dire toute la ligne SQL. L'OpenAPI est écrite à la main dans `openapi/paths/*` et dérive du code réel. | `routes/servers/common.js:49`, `openapi/` | 🟠 |
| A5 | Node + Express + Socket.io + nginx : 3 runtimes et 2 conteneurs pour servir une SPA et une API. Au repos, environ 90–150 Mo de RAM côté Node, plus nginx et le proxy. Démarrage du backend en 1–2 s à cause de `require` synchrones en cascade. | `Dockerfile`, `index.js` | 🟡 |
| A6 | Extensions chargées par `readdirSync` et `require` dynamique, erreurs avalées (`[Craftarr] Routes … ignorées`). Une route qui ne se charge pas disparaît silencieusement. | `index.js:100-107`, `database.js:97` | 🟡 |

### 2.2 Docker et cycle de vie
| # | Constat | Source | Sév. |
|---|---|---|---|
| D1 | `getContainerStats({stream:false})` toutes les 2 s par serveur regardé. Docker échantillonne deux fois (environ 1 s bloquée côté démon) à chaque appel. Ouvrir un flux `stream:true` une seule fois coûterait bien moins. | `docker.js:620`, `metrics.js:78` | 🟠 |
| D2 | `pollDockerStats` interroge aussi les serveurs `stopped` et appelle `io.in(room).fetchSockets()` pour chaque serveur à chaque tick, plus un `UPDATE servers SET last_seen` toutes les 2 s (écriture WAL permanente). | `metrics.js:98-112` | 🟠 |
| D3 | `detectNeoForgeInstallerFromPack` parcourt **récursivement et en synchrone** tout le dossier du serveur, y compris `world/region` (des dizaines de milliers de fichiers), à chaque création de conteneur. Ça gèle la boucle d'événements. | `docker.js:150-167` | 🔴 |
| D4 | Mot de passe RCON en clair dans les variables d'environnement du conteneur (lisible via `docker inspect`), et réécrit dans `default-server.properties`. | `docker.js:261`, `docker.js:518` | 🟡 |
| D5 | Limite mémoire du conteneur fixée à `ram_mb × 2` : aucune protection réaliste contre l'OOM de l'hôte, et le « Recréer » obligatoire pour chaque réglage expose la mécanique Docker. | `docker.js:478`, `lifecycle.js:497` | 🟡 |
| D6 | `GET /api/servers` fait un `inspect` Docker par serveur à chaque appel, et le frontend refait ce GET toutes les 10 s (3 s pendant une transition). Avec 10 serveurs et 2 onglets ouverts, cela fait environ 120 `inspect` par minute pour rien. | `lifecycle.js:53`, `ServerDetailPage.jsx:86` | 🟠 |
| D7 | Le statut `running` n'est posé que si la ligne `Done (` passe pendant que le flux de logs est attaché. Si le flux est raccroché trop tard, le serveur reste en `starting` jusqu'au filet de 60 s. Aucun healthcheck de conteneur n'est exploité. | `websocket/logs.js:263` | 🟠 |

### 2.3 RCON et télémétrie
| # | Constat | Source | Sév. |
|---|---|---|---|
| R1 | **Faux zéros** : `getServerStats` attrape l'erreur et renvoie `{online:0}`. Le `catch` de `pollRconStats` n'est donc jamais atteint, et le cache affiche « 0 joueur » quand RCON est indisponible. `metricsHistory` enregistre ces 0 en base, ce qui fausse pics et moyennes. | `rcon.js:163`, `metrics.js:142`, `metricsHistory.js:34` | 🔴 |
| R2 | Une connexion TCP et une authentification RCON par relevé, sans réutilisation. Les « RCON Client started » polluent les logs (au point qu'il faut les filtrer par regex et relire 5 000 lignes pour en retrouver 300). | `rcon.js:35`, `websocket/logs.js:9,188` | 🟠 |
| R3 | Deux collecteurs RCON et Docker en parallèle (temps réel et historique) qui doublent les requêtes sans partager le résultat. | `metrics.js`, `metricsHistory.js:19` | 🟠 |
| R4 | `aggregateAndPurge` recalcule jusqu'à 47 heures de `GROUP BY` chaque minute, au lieu d'agréger uniquement l'heure qui vient de se terminer. | `metricsHistory.js:96-128` | 🟡 |
| R5 | Le timeout RCON de 8 s s'applique à `save-all flush`. Sur un gros pack, le flush dépasse 8 s : le `catch` « on continue quand même » lance la copie **sans `save-off`**, et la sauvegarde peut être incohérente. | `backup.js:80-89`, `rcon.js:35` | 🔴 |

### 2.4 Logs et temps réel
| # | Constat | Source | Sév. |
|---|---|---|---|
| L1 | Un message Socket.io par ligne de log (et 300 messages à l'abonnement), sans regroupement. Côté client, chaque ligne déclenche un `set` Zustand qui **recopie le tableau de 2 000 lignes** : coût O(n²) en rafale et re-rendu de la console à chaque ligne. | `logs.js:190,256`, `store/index.js:99-103` | 🔴 |
| L2 | Pas de tampon circulaire côté serveur : chaque abonnement relit 5 000 lignes de `docker logs` et les décode. | `logs.js:188` | 🟠 |
| L3 | Chaque ligne passe par 10 à 15 regex et plusieurs `db.prepare()` (requêtes préparées non mises en cache) dans `parsePlayerEvent`. | `logs.js:44-166` | 🟡 |
| L4 | `io.emit('player:status')` et `io.emit('server:status')` partent **à tous les sockets**, y compris aux utilisateurs sans permission sur ce serveur : fuite d'informations (pseudos des joueurs, activité). | `logs.js:113,127,267`, `crashGuard.js:54` | 🟠 |
| L5 | Fallback transport `polling` de Socket.io activé : connexions longues en double derrière un proxy. | `index.js:116` | 🟡 |

### 2.5 Téléchargements, installation et extraction
| # | Constat | Source | Sév. |
|---|---|---|---|
| T1 | Concurrence « par lots » (`for i += 6 … Promise.all(batch)`) : chaque lot attend son fichier le plus lent (blocage en tête de file), et la concurrence est fixée à 5 ou 6. | `installer/curseforge.js:289`, `installer/modrinth.js:105` | 🟠 |
| T2 | Aucune reprise HTTP `Range` : un `.part` interrompu est supprimé et retéléchargé depuis zéro (jusqu'à 3 fois). | `installer/download.js:45-80` | 🟠 |
| T3 | **Aucun cache global** : le même JAR (Sodium, JEI, Create…) est retéléchargé pour chaque serveur, chaque mise à jour et chaque réinstallation. Rien n'est dédupliqué entre serveurs ni entre versions. | `installer/*` | 🔴 |
| T4 | `AdmZip` charge **l'archive entière en RAM** (server packs de 300 Mo à 2 Go) : pic mémoire et risque d'OOM du backend. Les liens symboliques ne sont pas filtrés sur ce chemin (seul `zipStream.js` le fait). | `installer/curseforge.js:134,228`, `installer/modrinth.js:62`, `modJar.js:200` | 🔴 |
| T5 | `modJar` ouvre chaque JAR entièrement avec AdmZip pour lire `fabric.mod.json` ou `mods.toml`. Sur un pack de 400 mods, c'est des centaines de Mo alloués à chaque listing. | `modJar.js:200` | 🟠 |
| T6 | Mise à jour d'un modpack = **réinstallation complète** dans un dossier de staging, puis copie du monde. Aucun delta entre l'ancien et le nouveau manifeste, alors que 90 % des fichiers sont identiques d'une version à l'autre. | `updater.js:163-176` | 🔴 |
| T7 | `copyUserData` fait un `fs.cpSync` **synchrone** du monde (plusieurs Go), puis `execSync('chown -R')` également synchrone : toute l'API et tous les websockets sont gelés pendant plusieurs minutes. Un `rename` suffirait. | `updater.js:74-89,176-177` | 🔴 |
| T8 | ServerStarter est lancé dans un conteneur temporaire, puis arrêté sur `Done (` après démarrage complet du serveur (génération du monde comprise). | `installer.js:28-132` | 🟡 |

### 2.6 Sauvegardes
| # | Constat | Source | Sév. |
|---|---|---|---|
| B1 | Une sauvegarde complète en ZIP deflate niveau 6 toutes les 6 h : les fichiers `.mca` (déjà compressés en zlib par chunk) sont recompressés pour un gain quasi nul et beaucoup de CPU. Aucun incrémental ni déduplication localement, alors que restic est déjà embarqué pour le hors-site. | `backup.js:99-118` | 🔴 |
| B2 | `save-off` est maintenu pendant toute la durée du ZIP, ce qui peut faire des minutes sans sauvegarde du jeu. Il n'existe pas de chemin instantané (reflink ou CoW). | `backup.js:77-97` | 🟠 |
| B3 | Pause fixe de 2 s après `save-all flush`, au lieu d'attendre la ligne `Saved the game`. | `backup.js:84` | 🟡 |
| B4 | `POST /servers/:id/backup` est **synchrone** : la requête HTTP reste ouverte pendant toute la sauvegarde, sans progression, et un proxy peut couper au bout de 60 s. | `lifecycle.js:373` | 🟠 |
| B5 | `backups.server_id` a `ON DELETE CASCADE` alors que les fichiers sont volontairement conservés : la base perd la trace des sauvegardes, d'où le mécanisme d'« orphelins » reconstruit par scan disque. | `schema.sql:59`, `routes/backups.js:73` | 🟡 |
| B6 | Restic reçoit `process.env` entier, donc aussi `JWT_SECRET`, `ENCRYPTION_KEY` et `CURSEFORGE_API_KEY`. | `offsite.js:112` | 🟡 |

### 2.7 Sécurité
| # | Constat | Source | Sév. |
|---|---|---|---|
| S1 | **Fuite du mot de passe RCON** : `formatServer(row)` renvoie toutes les colonnes, dont `rcon_password` et `modpack_download_url`, à tout utilisateur qui a la permission `view` (et à toute clé API en lecture seule). | `routes/servers/common.js:49-61` | 🔴 |
| S2 | JWT en `localStorage` (`mcm_token`) : la moindre XSS donne une session de 7 jours. | `store/index.js:4` | 🟠 |
| S3 | Description CurseForge injectée en HTML brut (`dangerouslySetInnerHTML`) sans assainissement. La CSP nginx bloque les scripts, mais pas l'injection de formulaires ou de CSS, ni le mode dev sans CSP. | `ModpackDetail.jsx:193` | 🟠 |
| S4 | `GET /servers/:id/icon` ne demande pas d'authentification, ce qui permet d'énumérer les serveurs (faible risque). | `permissions.js:128` | 🟡 |
| S5 | Le jeton de setup s'obtient par `docker compose logs`, une démarche CLI pour l'utilisateur. | `en.json:27` | 🟡 |
| S6 | La permission `console` donne un RCON arbitraire (`op`, `stop`, `whitelist off`) : c'est une élévation de fait vers `players` et `power`. | `permissions.js:165` | 🟡 |
| S7 | Le cron du planificateur s'exécute dans le fuseau du conteneur (`TZ` venu de `.env`), sans fuseau par utilisateur ni par tâche. | `scheduler.en.json:50` | 🟡 |

### 2.8 Base de données
- Colonnes booléennes en `INTEGER` sans `CHECK`, dates en `TEXT` au format `datetime('now')` (sans fuseau) mélangées à de l'ISO avec `Z` (`metrics.js:111`) : la fonction `parseDbDate` côté client compense.
- Configuration de prégénération et d'extensions stockée à plat dans `servers` (`pregen_*`, `sleep_*`, `hostname`, `bluemap_*`, `geyser_*`) : environ 45 colonnes.
- `player_events` grandit sans limite (chaque message de chat est inséré, aucune rétention).
- Pas d'index sur `backups(server_id, created_at)` ni sur `activity_log(created_at)` dans le schéma de base.

### 2.9 Frontend
| # | Constat | Source | Sév. |
|---|---|---|---|
| F1 | Console non virtualisée, jusqu'à 2 000 nœuds DOM qui se re-rendent à chaque ligne (voir L1). | `Console.jsx`, `store/index.js:97` | 🔴 |
| F2 | Onglets d'extension importés en `eager: true` (`import.meta.glob`) : planificateur (38 Ko), profils (26 Ko), diagnostics (26 Ko) et doc API (36 Ko) sont dans le bundle principal même s'ils ne sont jamais ouverts. | `extensions/registry.js:31-34` | 🟠 |
| F3 | `recharts` (environ 400 Ko non compressé avec ses dépendances d3) pour quelques courbes ; `date-fns` complet ; `react-markdown` ; `qrcode` ; et 17 fichiers de langue. | `package.json` | 🟠 |
| F4 | Données en double : serveurs dans Zustand **et** dans React Query, synchronisés à la main (`patchStore` + `invalidateQueries`). | `ServerDetailPage.jsx:131` | 🟡 |
| F5 | Une quinzaine de `refetchInterval` (10 s, 15 s, 30 s, 60 s) qui doublonnent le temps réel. | grep `refetchInterval` | 🟠 |
| F6 | Historique des métriques reconstruit côté client : un nouvel objet de 300 points à chaque tick, re-rendu complet des graphiques. | `store/index.js:38-52` | 🟡 |
| F7 | Onglet courant gardé dans un `useState` : il n'est pas dans l'URL, ne se partage pas et se perd au rechargement. Même chose pour les sous-vues (profil joueur, dossier de l'explorateur, filtres du catalogue). | `ServerDetailPage.jsx:69` | 🟠 |

---

## 3. Critique UX / UI

### 3.1 Architecture de l'information
- **11 onglets plats** sur la page serveur : Console, Mods, Métriques, Sauvegardes, Fichiers, Joueurs, Liste blanche, Planificateur, Diagnostics, Profils, Paramètres. Aucune hiérarchie, et des frères qui devraient être fusionnés :
  - *Liste blanche* est séparée de *Joueurs*, alors que bannir, op et whitelist relèvent de la même gestion des accès ;
  - *Diagnostics* (crashs, Spark) est séparé de *Console* et de *Métriques*, alors qu'on y arrive justement depuis la console ;
  - *Profils* (installations), *Sauvegardes* et l'*import de monde* (caché dans Paramètres) touchent tous trois au monde ;
  - la mise à jour du modpack est une modale dans l'en-tête, sans lien avec l'onglet *Mods* ;
  - BlueMap, Geyser, Chunky, la veille, le hors-site et le sous-domaine sont des **blocs empilés en bas de Paramètres**, chacun avec son propre bouton « Enregistrer ».
- Pas de vraie page d'accueil « vue d'ensemble » par serveur : on arrive sur la console brute.
- La page Paramètres globale mélange préférences personnelles (thème, langue, mot de passe, 2FA) et administration de l'instance (sources, webhooks, hors-site, routeur, orphelins).

### 3.2 Enregistrement incohérent
- Trois modèles cohabitent :
  1. un formulaire `EditTab` avec un bouton Enregistrer ;
  2. des blocs d'extension qui enregistrent chacun leur part (`server-settings/*.jsx` font leur propre `PATCH`) ;
  3. des interrupteurs qui enregistrent immédiatement.
- On peut modifier deux blocs et n'en enregistrer qu'un, sans aucun avertissement de modifications non sauvegardées.
- Les changements « qui demandent une recréation » ne sont signalés que par un toast éphémère.

### 3.3 Jargon technique exposé (extraits réels de `en.json`)
- « Recreate container », « Recreate Docker container? », « These settings require recreating the Docker container », « container will be recreated on next restart ».
- « Shown in the backend logs: docker logs craftarr-backend » dès l'écran de setup.
- « Restic repository », « Environment variables `AWS_ACCESS_KEY_ID=…` » (variables saisies au format KEY=value brut).
- « RCON command », « Schedule (cron) », « Cron expression (5 fields) … (container local time) ».
- « mc-router starts it again », un routeur qu'il faut démarrer avec `docker compose --profile router up -d`.
- « JVM, mods » dans l'aide sur la RAM, `NOTIFY_WEBHOOK_URL` dans `.env`.

### 3.4 Retours et états
- Les actions longues (sauvegarde manuelle, restauration, recréation) n'ont **aucune progression** : un toast « en cours » puis un toast final.
- Les confirmations destructrices se font toutes avec la même `ConfirmDialog` (saisie du nom pour supprimer), sans gradation entre redémarrer et effacer un monde.
- « 0 joueur » ou « TPS — » affichés quand RCON ne répond pas (faux zéros, voir R1).
- Spinner générique en plein écran au chargement, squelettes approximatifs.

### 3.5 Visuel
- Thème « Monochrome » noir et blanc propre mais générique : pas d'identité, pas de typographie de caractère (Geist partout), pas de hiérarchie éditoriale, et chaque serveur n'est distingué que par son icône 64 px.
- La console reste sombre en mode clair (`--well-bg: #0C0C0C`) : rupture visuelle.
- Les noms de classes historiques (`glass`, `glass-strong`, `atmosphere`) sont des vestiges d'un ancien thème « Liquid Glass ».
- Le mode daltonien remplace seulement deux couleurs (vert et rouge).
- Les icônes Lucide sont toutes au trait 1,75, sans état actif rempli.

### 3.6 Navigation et URL
- Onglets, sous-onglets, profil joueur ouvert, dossier courant, fichier ouvert, filtres du catalogue et version sélectionnée **ne sont pas dans l'URL**.
- URLs fondées sur l'UUID (`/servers/3f2a…`) plutôt qu'un identifiant lisible.

---

## 4. Synthèse des priorités pour la v2
1. **Source de vérité événementielle** : flux d'événements Docker + RCON persistant + tampon de logs, poussés aux clients sur un seul canal temps réel.
2. **Cache de contenu global (CAS)** avec hardlinks, téléchargements en file continue avec reprise, **mises à jour delta** sans toucher au monde.
3. **Sauvegardes incrémentales dédupliquées** (restic en local et hors site), avec instantané quasi immédiat quand le système de fichiers le permet, et ZIP non recompressé à la demande pour l'export.
4. Contrat API **généré** (OpenAPI produite depuis les types), sessions par cookie `httpOnly`, sérialisation par liste blanche de champs.
5. Frontend léger et virtualisé, état dans l'URL, **8 espaces** au lieu de 11 onglets, un seul modèle d'enregistrement, zéro jargon Docker.

> ⚠️ Note : `v2/data/` contient déjà une base `craftarr.db` (WAL), un `.master.key` et des dossiers `cache/blobs` et `cache/restic`, issus d'une exécution antérieure. Je n'y ai pas touché ; à confirmer : faut-il les conserver ?
