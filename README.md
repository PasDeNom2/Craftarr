# Craftarr

Gestionnaire de serveurs Minecraft auto-hébergé, dans Docker, piloté depuis le navigateur.

- **Serveurs** : Vanilla, Paper, Purpur, Fabric, Forge, NeoForge, ou un modpack Modrinth / CurseForge (recherche ou lien collé)
- **Modpacks** : liste des mods avant d'installer, mise à jour préparée pendant que le serveur tourne, retour arrière, réparation des fichiers manquants ou abîmés
- **Console en direct**, joueurs, liste blanche, fichiers, réglages du jeu
- **Sauvegardes** incrémentales et chiffrées (restic), copie hors site
- **Automatisations**, veille quand personne ne joue, sous-domaines, carte BlueMap, joueurs Bedrock
- **Comptes** avec droits par serveur, double authentification, clés d'API, journal d'activité
- **Interface** en français et en anglais

Le détail de chaque fonction est dans [docs/04-fonctions.md](docs/04-fonctions.md).

## Installer

Il faut Docker avec Compose v2 (Docker Desktop sous Windows et macOS) et git.

```sh
git clone https://github.com/PasDeNom2/Craftarr.git
cd Craftarr
./setup.sh        # Linux, macOS
setup.bat         # Windows
```

Le script construit Craftarr, le démarre et affiche un lien vers `http://localhost:1024`. Ce lien contient le **code de premier démarrage**, demandé pour créer le compte administrateur : sans lui, le premier venu sur votre réseau pourrait prendre la main. Pour le retrouver :

```sh
docker compose logs craftarr
```

Sans le script, `docker compose up -d --build` suffit sous Docker Desktop. Sous Linux, passez par `setup.sh` : il règle le propriétaire du dossier des données.

## Passer de Craftarr 2.x à 3

La version 3 est une réécriture. Le bouton de mise à jour de la 2.x ne la propose pas : le passage se fait à la main, une fois.

1. Arrêtez vos serveurs Minecraft depuis l'ancienne interface.
2. Dans le dossier de Craftarr : `git pull`, puis `./setup.sh` ou `setup.bat`.
3. Ouvrez le lien affiché. L'écran d'accueil propose de **reprendre** l'ancienne installation : comptes et mots de passe, serveurs, mondes, réglages, joueurs, automatisations, clé CurseForge.

Les serveurs sont **copiés** de `data/` vers `craftarr-data/` : prévoyez la place. `data/` n'est jamais modifié ; supprimez-le vous-même quand tout vous convient.

Pour revenir en arrière : `docker compose down`, puis `git checkout v2.14.0` et `./setup.sh`. Le code de l'ancienne version est aussi gardé dans [v1/](v1/).

L'import peut aussi se faire en ligne de commande : voir [docs/05-import.md](docs/05-import.md).

## Mettre à jour

Dans **Réglages → Mise à jour** (ou d'un clic sur le numéro de version). Craftarr suit la dernière [release GitHub](https://github.com/PasDeNom2/Craftarr/releases/latest) et la signale dans la barre latérale ; un bouton l'installe. Craftarr construit la nouvelle version pendant que l'actuelle tourne, bascule, et remet l'ancienne si la nouvelle ne démarre pas. Les serveurs Minecraft restent en marche.

À la main : `git pull`, puis `./setup.sh` ou `setup.bat`.

## Réglages (`.env`)

Le script crée `.env` depuis [.env.example](.env.example). Tout est facultatif.

| Variable | Rôle |
|---|---|
| `UI_PORT` | Port de l'interface (1024). `127.0.0.1:1024` la réserve à cette machine |
| `TZ` | Fuseau horaire des automatisations, ex. `Europe/Paris` |
| `CRAFTARR_LANG` | Langue des messages dans le jeu et sur Discord : `fr` ou `en` |
| `CURSEFORGE_API_KEY` | Clé CurseForge ; elle peut aussi être saisie dans l'interface |
| `MINECRAFT_IMAGE_VERSION` | Version figée de l'image `itzg/minecraft-server` |
| `CRAFTARR_DATA_DIR` | Dossier des données, à côté du fichier Compose (`craftarr-data`) |
| `PUID`, `PGID` | Propriétaire des données sous Linux |
| `CRAFTARR_TRUST_PROXY` | `true` derrière un proxy inverse HTTPS |

Après un changement : `docker compose up -d`.

### Deux installations sur la même machine

Développement et production, par exemple : un dossier chacun, et dans le `.env` de la seconde :

```sh
COMPOSE_PROJECT_NAME=craftarr-dev
CRAFTARR_NAME=craftarr-dev
UI_PORT=1025
```

### Proxy inverse

Transmettez les WebSockets (`Upgrade`), `X-Forwarded-Proto` et `X-Forwarded-For`, mettez `CRAFTARR_TRUST_PROXY=true`, et `UI_PORT=127.0.0.1:1024` si le proxy est sur la même machine. N'activez pas cette option sans proxy : ces en-têtes seraient crus sur parole.

## En cas de problème

- **Mot de passe perdu** : `docker compose exec craftarr /craftarr reset-password <compte>`
- **Port déjà pris** : changez `UI_PORT` dans `.env`, puis `docker compose up -d`.
- **Un serveur manque de mémoire sous Docker Desktop** : donnez à Docker la mémoire du serveur Minecraft plus 1 Go (Paramètres → Resources ; avec WSL 2, `memory=` dans `%UserProfile%\.wslconfig`).
- **Latence sous Windows** : ajoutez `networkingMode=mirrored` sous `[wsl2]` dans `%UserProfile%\.wslconfig`, puis `wsl --shutdown` et relancez Docker Desktop (tous les conteneurs s'arrêtent).
- **Voice Chat ou Bedrock** : ouvrez aussi le port en UDP sur votre box.
- **Autre** : `docker compose logs craftarr`.

## Développer

Go 1.27 et Node 22 au minimum ; commandes et variables dans [docs/04-fonctions.md](docs/04-fonctions.md), architecture dans [docs/03-architecture.md](docs/03-architecture.md).

**Publier une version** : mettre le numéro dans `VERSION`, faire un commit `release: 3.1.0 — titre` (son message est la note affichée par les versions 3.1.0 et antérieures), pousser une étiquette du même nom, puis publier la release GitHub correspondante : c'est elle que l'interface propose, avec son texte. Étiquette **sans `v`** : les Craftarr 2.x ne regardent que les étiquettes `vX.Y.Z` et ne sauraient pas installer la version 3.
