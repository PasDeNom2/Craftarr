# Craftarr v2

L'original (`../Craftarr-main/`) n'a pas été modifié : toute la v2 vit dans ce dossier.

| Livrable | Fichier |
|---|---|
| Audit complet (inventaire, critique technique, critique UX/UI) | [docs/01-audit.md](docs/01-audit.md) |
| Matrice de parité fonctionnelle (~120 capacités, 0 retirée) | [docs/02-parite.md](docs/02-parite.md) |
| Architecture cible (Go + SolidJS, événements Docker, cache CAS, mises à jour delta, restic) | [docs/03-architecture.md](docs/03-architecture.md) |
| Maquettes interactives haute fidélité (validées) | [mockups/index.html](mockups/index.html) |
| Implémentation (phase 3, en cours) | `cmd/`, `internal/`, `web/` |

## Phase 3 — avancement

| Lot | Contenu | État |
|---|---|---|
| 1 | Binaire Go unique, SQLite + migrations, authentification (argon2id, sessions révocables, CSRF, limitation des tentatives), API typée + OpenAPI, interface SolidJS (initialisation, connexion, coque), Dockerfile distroless, Compose à 2 services | **fait** |
| 2 | Docker (événements), superviseur par serveur, création vanilla/Paper/Fabric, démarrage/arrêt, console en direct (WebSocket multiplexé) | **fait** |
| 3 | Portage de l'interface validée : moteur de mouvement, pochettes, tableau de bord, workspace, mesures en direct | **fait** |
| 4 | Contenu : cache CAS, téléchargements, CurseForge/Modrinth, modpacks, mises à jour delta, tâches | **fait** |
| 5 | Sauvegardes restic, joueurs, automatisations, fichiers, réglages, droits, clés API, notifications | **fait** |
| 6a | Import d'une installation v1 (`craftarr import-v1`) | **fait** |
| 6b | Automatisations complètes : suites d'étapes, cron, événements, condition sur les joueurs | **fait** |
| 6c | Comptes : double authentification et codes de secours, journal d'activité (filtres, export CSV), clés limitées à des serveurs, documentation de l'API | **fait** |
| 6d | Monde : import d'un ZIP, profils d'installation, prégénération, sauvegarde hors site, stockage, conversion des ZIP de la v1 | **fait** |
| 6e | Diagnostics et métriques : rapports de crash, mclo.gs, Spark, historique 24 h / 7 j / 30 j, profil joueur (inventaire), édition NBT | **fait** |
| 6f | Réseau et modules : routeur de sous-domaines, veille, BlueMap, Geyser, Voice Chat, MOTD et icône, réinstaller, mise à jour auto du modpack, sources personnalisées | **fait** |
| 6g | Interface : français et anglais, mode daltonien, animations réduites | **fait** |
| 6h | Mesure des budgets (RAM, CPU au repos, démarrage, JS initial, console) | **fait** |

Le lot 6 a été découpé après un inventaire : la matrice de parité ([docs/02-parite.md](docs/02-parite.md)) sert de référence. Toutes les fonctions prévues sont en place.

### Lancer avec Docker
```sh
cd v2
docker compose up -d --build      # interface sur http://localhost:1024
```
Les données vont dans `./data` (autre dossier : `CRAFTARR_DATA_DIR=data-v2`). Une base de la v1 y est détectée et refusée sans être modifiée (voir « Importer une installation v1 »). Au premier lancement, l'interface propose de créer le compte administrateur. Mot de passe perdu :
```sh
docker compose exec craftarr /craftarr reset-password <compte>
```

### Importer une installation v1
Arrêtez la v1 (ses serveurs Minecraft utilisent les mêmes ports) et la v2, puis montez le dossier de données de la v1 en lecture seule :
```sh
docker compose stop craftarr
docker compose run --rm --no-deps -v /chemin/vers/v1/data:/v1:ro craftarr import-v1 /v1            # à blanc : rapport seul
docker compose run --rm --no-deps -v /chemin/vers/v1/data:/v1:ro craftarr import-v1 /v1 --apply    # import
docker compose start craftarr
```
- **Repris** : comptes (le mot de passe v1 reste valable et passe en argon2id à la première connexion ; un compte de même nom déjà présent dans la v2 est conservé tel quel), rôles et comptes désactivés, droits par serveur, clés d'API (`cra_…` toujours valables ; une clé limitée à des serveurs le reste), double authentification (secret rechiffré, codes de secours de la v1 toujours valables), serveurs avec leurs fichiers (copiés, jamais liés : la v1 reste un retour arrière intact), réglages de jeu, ports (un autre est attribué en cas de conflit), joueurs et temps de jeu, journal d'activité (actions préfixées `v1.`), automatisations (étapes, cron, événements et condition sur les joueurs repris tels quels ; un intervalle de moins de 15 min devient une expression cron ; seules celles qui se redéclencheraient sans fin sont écartées), webhook, clé CurseForge (déchiffrée avec la clé de `secrets.json`, ou `CRAFTARR_V1_ENCRYPTION_KEY`, puis rechiffrée).
- **Repris aussi (lot 6d)** : profils d'installation rangés (dossiers copiés) et nom du profil actif ; prégénération (réglages et avancement : une tâche Chunky en cours reprend où elle en était) ; sauvegardes ZIP converties en instantanés restic, datées de leur création (le format zst n'est pas converti) ; dépôt hors site (mot de passe et variables déchiffrés puis rechiffrés, rétention reprise). La restauration complète d'une sauvegarde convertie ne remplace que ce que contenait le ZIP (mondes, listes des joueurs, réglages), jamais les mods. Les instantanés convertis gardent chacun leur propre groupe de rétention : la rétention de la v2 ne les supprime pas, supprimez-les à la main quand ils ne servent plus.
- **Repris aussi (lots 6e et 6f)** : veille, sous-domaines et routeur, carte BlueMap, Bedrock (Geyser, Floodgate), mise à jour automatique du modpack, catalogues personnalisés avec leur clé, mesures horaires des 30 derniers jours. Un port déjà pris est remplacé par le suivant, et le rapport le signale.
- **Signalé, non repris** : clés d'API limitées à certains usages (portées), double authentification dont le secret est illisible (à réactiver), catalogues d'un autre format que « custom ». Dans la v1, chaque serveur choisissait s'il partait hors site ; la v2 envoie tous les serveurs.
- La base v1 est ouverte en lecture seule stricte ; l'import est relançable (une table de correspondance évite les doublons).

### Docker Desktop (Windows, macOS)
- Donnez à Docker assez de mémoire (Paramètres → Resources) : au moins la RAM du serveur Minecraft + 1 Go. Avec les 2 Go par défaut, un serveur réglé à 2 Go sature la machine et le chien de garde de Paper le relance.
- Sous Windows, `HOST_DATA_PATH` doit être le chemin Windows du dossier de données, par exemple `$env:HOST_DATA_PATH = "$PWD\data"` avant `docker compose up`. Craftarr le détecte et utilise alors un journal SQLite classique : le mode WAL n'est pas fiable sur ces dossiers partagés.

### Ce que fait le lot 2
- Créer un serveur (Vanilla, Paper, Purpur, Fabric, Forge, NeoForge ; version tirée du manifeste de Mojang ; Java choisi selon la version), le démarrer, l'arrêter proprement, le redémarrer, le supprimer (conteneur retiré, fichiers conservés).
- L'état suit les événements Docker sans aucune interrogation périodique : démarrage, prêt (ligne « Done » ou healthcheck), arrêt, plantage, manque de mémoire. Après 3 plantages en 10 minutes, le redémarrage automatique est suspendu.
- Un serveur arrêté par `stop` dans la console reste arrêté. Les serveurs qui tournaient sont relancés au démarrage de Craftarr.
- Console en direct : tampon de 10 000 lignes par serveur, envoi groupé toutes les 50 ms, reprise sans doublon après une reconnexion, filtres et recherche. Les commandes passent par RCON, sur une connexion persistante.

### Ce que fait le lot 3
- L'interface reprend les maquettes validées : une seule boucle d'animation, arrêtée dès que rien ne bouge (0 image par seconde au repos), et `prefers-reduced-motion` respecté partout.
- Pochettes génératives (7 paysages, 5 techniques d'impression), choisies à la création et tirées du nom par défaut, avec la loupe au survol.
- Barres LED, chiffres animés, jauges en trame et glissière de confirmation pour la suppression. La pastille des sélecteurs et de la barre latérale file vers sa cible. Un changement d'onglet se fait en morphing halftone, un changement de page par une révélation en trame.
- Tableau de bord : bandeau machine (processeur, mémoire, serveurs en ligne, joueurs), filtres, grille ou liste.
- Workspace : onglets « Vue d'ensemble » et « Console », jauges processeur et mémoire, réseau, places, joueurs connectés.
- Mesures en direct : le flux `stats` de Docker n'est ouvert que pour les serveurs en marche, et seulement tant qu'une page affiche des mesures. Les joueurs connectés viennent des lignes « joined/left the game » de la console, plus un `list` RCON au démarrage, sans interrogation périodique.

### Ce que fait le lot 4
- Créer un serveur à partir d'un modpack Modrinth ou CurseForge (recherche, choix de la version). Le loader (Fabric, Forge, NeoForge, Quilt) est installé par l'image ; Craftarr pose les mods et les réglages. Les mods « client seulement » ne sont pas installés.
- Cache adressé par contenu (`data/cache/blobs/sha256/…`) : chaque fichier est téléchargé une fois pour toute l'instance, vérifié pendant le flux (sha1/sha512 publiés par l'éditeur), puis lié dans les serveurs (lien physique ; copie en repli, et toujours copie pour les fichiers de réglages). Reprise des téléchargements interrompus, 16 en parallèle dont 6 par hôte.
- Archives extraites en flux : chemins hors du dossier, liens symboliques et archives anormalement compressées refusés.
- Mise à jour en deux temps : « Préparer » télécharge la nouvelle version et calcule le plan pendant que le serveur tourne ; « Appliquer » l'arrête proprement, remplace les fichiers un par un (retour arrière complet en cas d'échec), recrée le conteneur si Minecraft ou le loader changent, puis le relance. Les réglages modifiés depuis l'installation, le monde et les mods déposés à la main ne sont pas touchés. Une sauvegarde est faite avant application (réglable, lot 5).
- Onglet « Contenu » : fiche du pack, plan lisible (ajoutés, remplacés avec versions, retirés), liste des mods ou plugins avec filtres, activation par renommage en `.jar.disabled`, retrait, ajout depuis les catalogues avec les dépendances requises.
- Tâches persistantes (une à la fois par serveur, les suivantes en file) : progression, débit et temps restant en direct, annulation. Une tâche interrompue par un redémarrage de Craftarr est marquée en échec.
- CurseForge demande une clé d'API : variable `CURSEFORGE_API_KEY`, ou saisie dans l'interface par un administrateur (chiffrée en base, AES-256-GCM, jamais renvoyée par l'API). Les fichiers dont l'auteur interdit le téléchargement par l'API sont signalés plutôt que contournés.

### Ce que fait le lot 5
- **Sauvegardes restic** (dépôt `data/backups/repo`, chiffré, dédupliqué) : à chaud pendant que le serveur tourne (`save-off`, `save-all flush`, puis `save-on` : la pause des écritures est mesurée et affichée), planifiées, avant chaque mise à jour de modpack, et avant chaque restauration. Rétention par règles (dernières, quotidiennes, hebdomadaires, mensuelles). Restauration du monde seul ou de tout le serveur, échange atomique des dossiers, relance automatique. Export ZIP.
- **Joueurs** : en ligne en direct, historique (première et dernière connexion, temps de jeu), liste blanche, opérateurs, bannis. Les actions passent par RCON si le serveur tourne, sinon par les fichiers de listes (UUID tiré de l'historique, sinon de Mojang).
- **Réglages** : les principales clés de `server.properties`, validées, appliquées par l'image à chaque démarrage. Un changement qui touche le conteneur le signale (« redémarrer pour appliquer ») et le conteneur est recréé au démarrage suivant.
- **Fichiers** : arborescence confinée au dossier du serveur (`os.Root`), éditeur avec détection de conflit, historique des 20 dernières écritures, dépôt (512 Mio max.) et téléchargement. Les fichiers qui contiennent le mot de passe RCON (`.rcon-cli.*`) sont invisibles ; `rcon.password` est masqué dans `server.properties` (lecture, téléchargement, historique) et conservé à l'enregistrement.
- **Comptes et droits** (Réglages → Comptes) : un administrateur a tous les droits. Un utilisateur ne voit que les serveurs qui lui sont ouverts, avec la lecture toujours acquise et des droits à la carte : démarrer et arrêter, console (et opérateurs), joueurs, sauvegarder, restaurer, lire ou modifier les fichiers, mods et modpack, réglages. Préréglages « Lecture », « Modération », « Gestion ». Restent réservés aux administrateurs : créer ou supprimer un serveur, changer sa mémoire, supprimer ou exporter une sauvegarde (l'archive contient tous les secrets du serveur), gérer les comptes. Il reste toujours au moins un administrateur actif ; désactiver un compte ferme ses sessions et suspend ses clés.
- **Clés d'API** (Réglages → Clés d'API) : `Authorization: Bearer cft_…`, en lecture seule ou avec les droits du compte, expiration au choix. Affichée une seule fois, seule l'empreinte SHA-256 est gardée. Une clé ne peut ni créer de clé, ni gérer les comptes, ni changer de mot de passe ; le journal d'audit indique la clé utilisée (« alix · clé ci »). Une clé peut être limitée à certains serveurs : elle ne voit et ne touche qu'eux, et perd tout droit d'administration de l'instance, même créée par un administrateur.
- **Mon compte** : changement de mot de passe (ferme les autres sessions).
- **Double authentification** (Réglages → Double authentification) : TOTP (RFC 6238, codes à 6 chiffres sur 30 s, toute application d'authentification). QR code produit par Craftarr lui-même, secret chiffré en AES-256-GCM, un code ne sert qu'une fois. 10 codes de secours à usage unique, affichés une seule fois (seule leur empreinte est gardée), régénérables avec le mot de passe. À la connexion, le mot de passe donne un ticket de 5 minutes et 5 essais pour le code. L'activer ferme les autres sessions ; la désactiver demande le mot de passe et un code. Un administrateur peut la retirer d'un autre compte qui a perdu son téléphone (ses sessions sont alors fermées).
- **Activité** : journal de toutes les actions (connexions et échecs, comptes, accès, serveurs, sauvegardes, fichiers, automatisations…), avec auteur, cible, adresse IP et détail. Filtres par recherche, auteur, famille et période, pagination, export CSV (séparateur `;`, ouvrable dans Excel, 10 000 lignes au plus ; les cellules qui ressembleraient à une formule sont neutralisées). Un utilisateur ne voit que ses propres actions.
- **Documentation de l'API** (`/docs`, lien depuis Réglages → Clés d'API) : toutes les opérations par thème, avec paramètres, corps, réponses et un exemple `curl`, générées depuis la description OpenAPI 3.1 (`/api/openapi.json`).
- **Automatisations** (onglet du serveur) : une action (redémarrer, arrêter, démarrer, sauvegarder, commande) ou une suite de 20 étapes au plus (annonce, attente, commande, démarrer/arrêter/redémarrer, sauvegarde ; une étape attend la fin d'une sauvegarde ou le nouvel état du serveur avant la suivante, et la suite s'arrête à la première erreur). Déclencheurs : heure fixe (jours au choix, fuseau `TZ` du fichier `.env`, UTC par défaut ; voir `.env.example`), intervalle, serveur vide depuis N minutes, expression cron à 5 champs (5 minutes d'écart au moins), ou événement (démarrage, arrêt, plantage, arrivée ou départ d'un joueur, dernier joueur parti ; une fois par minute au plus, et les boucles comme « au démarrage, redémarrer » sont refusées). Condition facultative : seulement si des joueurs sont connectés, ou seulement si personne ne l'est (un passage ignoré est noté dans l'historique). Historique des 50 dernières exécutions, avec le détail de chaque étape. Préavis dans le jeu avant un redémarrage ou un arrêt (au début du préavis, à 1 min, à 10 s ; une annonce déjà dépassée n'est pas envoyée). Une échéance manquée pendant que Craftarr était arrêté n'est pas rattrapée. Chaque exécution est notée (résultat, journal d'audit « automatisation · nom »). Créer une automatisation demande le droit de chaque action qu'elle contient : démarrer et arrêter, sauvegarder, ou console pour une commande ou une annonce. « Exécuter » lance tout de suite, sans préavis ni condition.
- **Notifications** (Réglages → Notifications, administrateurs) : webhooks Discord ou JSON générique, par événement (plantage, démarrage, arrêt, sauvegarde réussie ou en échec, automatisation exécutée ou en échec, arrivée et départ de joueurs) et par serveur. L'URL est chiffrée en base et jamais réaffichée ; pas de redirection suivie ; le proxy Docker est refusé comme destination. Envoi asynchrone, trois tentatives, `Retry-After` respecté ; le dernier résultat s'affiche, et « Tester » envoie un message d'essai.

### Ce que fait le lot 6d
- **Monde** (onglet du serveur) : téléchargement du monde en ZIP (monde principal et dimensions séparées ; un serveur en marche suspend ses écritures le temps d'une copie locale) et import d'un ZIP (16 Gio au plus) : le dossier du monde ou son contenu, repéré par son level.dat, avec ses voisins _nether et _the_end. Le monde actuel est sauvegardé d'abord, le serveur arrêté le temps de l'échange puis relancé ; en cas d'échec, l'ancien monde est remis en place. Les envois passent par le disque des données (data/cache/tmp), jamais par la mémoire.
- **Profils d'installation** : plusieurs installations sur un même serveur (un modpack et un monde Paper, par exemple), une seule active. « Copie » range un instantané de l'installation actuelle qui reste active ; « Nouvelle installation » range l'actuelle et repart de zéro (Vanilla, Paper, Purpur, Fabric ou modpack, installé ensuite). Activer un profil échange les dossiers par renommage (rien n'est recopié) et met à jour le type du serveur. Supprimer un profil rangé est réservé aux administrateurs.
- **Prégénération** avec Chunky (Paper, Purpur, Fabric, Forge, NeoForge, modpacks Forge, NeoForge, Fabric, Quilt) : à l'activation, Chunky est installé depuis Modrinth dans la version compatible ; un redémarrage le charge. Rayon de 100 à 50 000 blocs, dimensions au choix (le monde principal centré sur le point d'apparition, le Nether et l'End sur 0,0), pause automatique dès qu'un joueur est connecté et reprise quand le serveur se vide, progression et temps restant toutes les 30 s. pause-when-empty-seconds est mis à 0 (sinon un serveur 1.21.2+ vide ne génère plus rien). Changer le rayon ou les dimensions, importer un monde ou changer de profil recommence la prégénération.
- **Hors site** (Réglages → Hors site, administrateurs) : un dépôt restic distant (S3 et compatibles, B2, Azure, Google Cloud Storage, serveur REST de restic, ou dossier monté ; SFTP et rclone ne sont pas disponibles dans l'image). Le dépôt est vérifié, et créé s'il n'existe pas, avant d'être enregistré ; mot de passe et identifiants sont chiffrés en base et jamais réaffichés, et les messages d'erreur de restic en sont expurgés. Envois automatiques (de 6 h à une semaine) des serveurs qui ont une nouvelle sauvegarde, ou « Envoyer » à la demande ; restic copy ne transfère que les données absentes, puis la rétention distante s'applique (quotidiennes, hebdomadaires, mensuelles ; la dernière toujours gardée). Dans l'espace Sauvegardes, la liste des sauvegardes distantes et « Rapatrier » : l'instantané revient dans le dépôt local et se restaure comme les autres.
- **Stockage** (Réglages → Stockage, administrateurs) : occupation du disque des données, du dépôt de sauvegarde et du cache des mods ; taille de chaque serveur (installation, profils, historique) ; fichiers des serveurs supprimés, effaçables un par un ; nettoyage des restes d'opérations interrompues (jamais ceux d'un serveur occupé par une tâche).

### Ce que font les lots 6e à 6h
- **Diagnostic** (onglet du serveur) : rapports de crash et journaux, avec cause probable et mod en cause ; partage d'un rapport sur mclo.gs (public, seulement quand vous cliquez) ; analyse des performances avec spark (le rapport est hébergé par spark.lucko.me).
- **Historique** (vue d'ensemble) : processeur, mémoire, fluidité (TPS) et joueurs sur 1 h, 6 h, 24 h, 7 et 30 jours. Une mesure inconnue laisse un trou, jamais un faux zéro. Minute par minute pendant 48 h, puis par heure pendant 30 jours.
- **Joueurs** : fiche complète (inventaire, armure, coffre de l'Ender, statistiques, succès, position, sessions), heures d'affluence.
- **Fichiers NBT** (`level.dat`, joueurs…) : modifiables en texte SNBT, serveur arrêté, avec historique.
- **Réseau** (Réglages du serveur) : veille (pause ou arrêt après N minutes sans joueur, réveil à la connexion) ; modules en un clic : carte BlueMap, Bedrock, Simple Voice Chat, spark.
- **Bedrock** : Geyser et Floodgate, plus ViaVersion sur Paper et Purpur. Le port est ouvert **en TCP et en UDP**. Renseignez les « adresses annoncées » (adresse locale de la machine, et adresse publique pour les joueurs extérieurs), sinon les joueurs du réseau local risquent de ne pas pouvoir se connecter.
- **Routeur de sous-domaines** (Réglages) : une seule adresse pour tous les serveurs (`survie.mc.exemple.fr`). Craftarr crée et arrête lui-même le conteneur `itzg/mc-router` ; un serveur en veille se réveille quand un joueur se connecte.
- **Contenu** : catalogues personnalisés (API JSON), mise à jour automatique du modpack quand personne ne joue, réinstallation, icône et aperçu de la description du serveur, prégénération proposée dès la création.
- **Interface** : français et anglais (Réglages → Affichage, sinon la langue du navigateur), mode daltonien, animations réduites. Les messages dans le jeu et sur Discord suivent `CRAFTARR_LANG` (`fr` ou `en`). La description de l'API et l'outil `import-v1` restent en français.
- **Budgets mesurés** (Debian, 8 cœurs) : démarrage en 40 à 60 ms ; 13 Mo de mémoire au lancement, moins de 60 Mo après usage ; 0 % de processeur au repos ; 46 Ko de JavaScript initial compressé ; 10 000 lignes de console arrivées d'un coup affichées à 60 images par seconde en médiane (pire image : 100 ms).

### Traduire
Le français est écrit dans le code ; `web/src/i18n/en.json` donne l'anglais de chaque texte et `npm run build` produit une interface par langue. `npm run i18n` liste les textes sans traduction, inutilisés ou aux trous `{0}` différents. Les messages du serveur sont dans `web/src/i18n/server.en.json`.

### Développer sans Docker (Go 1.27+ et Node 22+)
```sh
cd v2/web && npm install && npm run build     # interface → web/dist (embarquée dans le binaire)
cd v2 && go test ./... && go run ./cmd/craftarr serve
```
Variables utiles : `CRAFTARR_DATA` (dossier des données, défaut `/data`), `CRAFTARR_ADDR` (défaut `:8080`), `CRAFTARR_TRUST_PROXY`, `CRAFTARR_COOKIE_SECURE` (`auto`, `always`, `never`), `CRAFTARR_LOG_FORMAT` (`text` ou `json`).

Interface en rechargement à chaud : lancer le binaire avec `CRAFTARR_ADDR=127.0.0.1:8080`, puis `npm run dev` dans `web/` (Vite redirige `/api` vers le binaire). Après un changement d'API : `npm run api:types` régénère le client TypeScript depuis l'OpenAPI.

## Ouvrir les maquettes
Double-cliquer sur `mockups/index.html`. Aucune installation n'est nécessaire : les polices Zodiak, Inter et JetBrains Mono viennent d'un CDN, avec des polices de repli hors ligne.

Écrans disponibles (tout l'état est dans l'URL) :
- `#/` — flotte : pochettes génératives, statistiques de l'hôte, filtres.
- `#/s/atm10` — workspace complet, 8 espaces : vue d'ensemble, console virtualisée en direct, joueurs, contenu (190 mods virtualisés + plan de mise à jour delta), monde et sauvegardes, fichiers, automatisations, réglages avec barre d'enregistrement.
- `#/s/bmc4` — serveur planté. Le bouton « Passer à 10 Go et démarrer » montre le morphing halftone et la progression dot-matrix.
- `#/new`, `#/activity`, `#/settings`.
- `#/lab` — Motion Lab : barres dot-matrix, chiffres animés, jauge halftone, slide-to-confirm, morphing halftone, changement d'onglet en morphing halftone, chargement « pending » et révélation de page en halftone, 5 techniques de pochette (halftone, dither, scanline, hatch, riso), icônes, tokens.
- `Ctrl K` — palette de commandes. Le thème clair/sombre se bascule en haut à droite.

L'indicateur en bas de la barre latérale affiche l'état de la boucle d'animation. Elle tourne pendant les transitions et les chargeurs visibles, puis repasse « au repos — 0 % CPU ».

Tous les éléments à points réagissent au survol : pochettes (loupe fisheye : la trame reste fixe, l'image gonfle dessous), barres dot-matrix, jauges, graphes (réticule, valeur au point), slide-to-confirm et chargeurs « pending ». Les points grossissent et s'allument autour du curseur ; l'effet ne s'anime que lorsque la souris bouge.

Sélecteurs (Jungle / Plaines…, Joueurs / TPS / CPU, filtres) : au clic, la pastille sélectionnée se dissout en points et file vers le bouton cliqué, le bord avant en tête, puis se recompose. Au survol, une pastille de points suit le bouton visé. La barre latérale (menu et flotte) a le même comportement, verticalement : la pastille active file vers la nouvelle page, quelle que soit la façon de naviguer.
