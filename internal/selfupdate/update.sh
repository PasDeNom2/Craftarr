# Mise à jour de Craftarr, exécutée par un container temporaire (voir selfupdate.go).
# Craftarr ne peut pas se remplacer lui-même : son propre arrêt couperait l'opération.
#
# UPD_DIR      dossier d'installation (monté)      UPD_STATE  dossier d'état (<données>/update, monté)
# UPD_DATA     dossier des données (monté)         UPD_PROJECT nom du projet Compose
# UPD_REPO     dépôt git officiel                  UPD_FROM / UPD_TO  versions (3.1.0) ; UPD_TAG : étiquette git
# UPD_WIN_DIR  chemin Windows de l'installation, UPD_WIN_DATA et UPD_WIN_V1 ceux des données (Docker Desktop)
#
# Rien n'est arrêté avant la fin de la construction. Ensuite, tout échec remet l'ancienne version.
set -u
umask 022
LOG="$UPD_STATE/update.log"
NEW=/tmp/new
PREV="$UPD_DIR/.craftarr-previous"
TAG="$UPD_TAG"
STEP=download
OLD_COMMIT=""; FILES_CHANGED=""; SWITCHED=""; IMAGES_KEPT=""

exec >"$LOG" 2>&1

# status <état> [code d'erreur] [ancienne version remise : true/false]
status() {
  printf '{"state":"%s","step":"%s","code":"%s","rolledBack":%s,"from":"%s","to":"%s","updatedAt":%s000}\n' \
    "$1" "$STEP" "${2:-}" "${3:-false}" "$UPD_FROM" "$UPD_TO" "$(date +%s)" > "$UPD_STATE/status.tmp"
  mv "$UPD_STATE/status.tmp" "$UPD_STATE/status.json"
}
step() { STEP="$1"; echo "== $1"; status running; }

dc() {
  if [ -n "${UPD_WIN_DIR:-}" ]; then
    docker compose -p "$UPD_PROJECT" --progress plain -f "$UPD_DIR/docker-compose.yml" -f /tmp/windows.yml "$@"
  else
    docker compose -p "$UPD_PROJECT" --progress plain "$@"
  fi
}
service_image() {
  id="$(docker ps -aq --filter "label=com.docker.compose.project=$UPD_PROJECT" --filter "label=com.docker.compose.service=$1" --filter "label=com.docker.compose.oneoff=False" | head -n 1)"
  [ -n "$id" ] && docker inspect -f '{{.Image}}' "$id"
}
# Sans nom, l'ancienne image est effacée dès que la nouvelle prend sa place (stockage containerd)
keep_images() {
  old="$(service_image craftarr)"
  [ -n "$old" ] && docker tag "$old" "$UPD_PROJECT-craftarr:previous"
}
restore_images() {
  if [ -n "$IMAGES_KEPT" ]; then
    docker tag "$UPD_PROJECT-craftarr:previous" "$UPD_PROJECT-craftarr:latest"
  elif [ -n "$SWITCHED" ]; then
    dc build # ancien code déjà remis en place
  fi
}
drop_previous_images() {
  docker rmi "$UPD_PROJECT-craftarr:previous" >/dev/null 2>&1
}
save_db() {
  rm -rf "$UPD_STATE/db" && mkdir -p "$UPD_STATE/db" || return 1
  for f in craftarr.db craftarr.db-wal craftarr.db-shm; do
    [ ! -e "$UPD_DATA/$f" ] || cp -p "$UPD_DATA/$f" "$UPD_STATE/db/" || return 1
  done
}
restore_db() {
  [ -e "$UPD_STATE/db/craftarr.db" ] || return 0
  rm -f "$UPD_DATA/craftarr.db-wal" "$UPD_DATA/craftarr.db-shm"
  cp -p "$UPD_STATE"/db/craftarr.db* "$UPD_DATA/"
}
# Les fichiers écrits ici appartiennent à root : on les rend au propriétaire de l'installation
restore_owner() {
  owner="$(stat -c '%u:%g' "$UPD_DIR")"
  [ "$owner" = "0:0" ] && return 0
  find "$UPD_DIR" \( -path "$UPD_DIR/data" -o -path "$UPD_DIR/craftarr-data" -o -path "$UPD_DATA" -o -name node_modules \) -prune -o -user 0 -exec chown -h "$owner" {} + 2>/dev/null
  return 0
}
restore_files() {
  [ -n "$FILES_CHANGED" ] || return 0
  if [ -n "$OLD_COMMIT" ]; then
    git reset -q --keep "$OLD_COMMIT" || return 1
  else
    # Seulement les éléments réellement remplacés
    while read -r entry; do
      rm -rf "${UPD_DIR:?}/$entry"
      [ ! -e "$PREV/$entry" ] || mv "$PREV/$entry" "$UPD_DIR/$entry"
    done < /tmp/swapped
    rm -rf "$PREV"
  fi
}
fail() {
  echo "== échec : $1"
  back=true
  restore_files || back=false
  if [ -n "$SWITCHED" ]; then
    echo "== retour à la version $UPD_FROM"
    dc logs --tail 40 craftarr
    dc stop -t 20 craftarr
    restore_images || back=false
    restore_db || back=false
    dc up -d --no-build --wait --wait-timeout 300 || back=false
  else
    # Construction interrompue à mi-chemin : une image déjà remplacée serait prise au prochain démarrage
    restore_images
  fi
  [ "$back" = false ] || drop_previous_images
  restore_owner
  status failed "$1" "$back"
  exit 1
}
trap 'fail interrupted' TERM INT

# ─── 1. Récupérer la version ─────────────────────────────────
step download
cd "$UPD_DIR" || fail layout
[ -f docker-compose.yml ] && [ -d cmd ] && [ -d web ] || fail layout
if [ -n "${UPD_WIN_DIR:-}" ]; then
  for f in docker-compose.override.yml docker-compose.override.yaml compose.override.yml compose.override.yaml; do
    [ ! -e "$f" ] || fail custom_compose
  done
  # Sous Windows, « ./craftarr-data » serait résolu dans ce container : chemins d'origine imposés
  printf 'services:\n  craftarr:\n    labels:\n      craftarr.install-dir: '\''%s'\''\n    volumes:\n      - type: bind\n        source: '\''%s'\''\n        target: /data\n' \
    "$UPD_WIN_DIR" "$UPD_WIN_DATA" > /tmp/windows.yml
  [ -z "${UPD_WIN_V1:-}" ] || printf '      - type: bind\n        source: '\''%s'\''\n        target: /v1\n        read_only: true\n' "$UPD_WIN_V1" >> /tmp/windows.yml
fi
git config --global --add safe.directory '*'
# Droits ignorés (sous Windows, tout est 0777) ; en option de commande, car la configuration d'un dépôt cloné l'emporterait
git() { command git -c core.fileMode=false "$@"; }
git config --global advice.detachedHead false

if [ -e .git ]; then
  OLD_COMMIT="$(git rev-parse HEAD)" || fail git
  if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
    git status --short --untracked-files=no
    fail local_changes
  fi
  git fetch -q --no-tags "$UPD_REPO" "+refs/tags/$TAG:refs/tags/$TAG" || fail download
  FILES_CHANGED=1
  git merge -q --ff-only "$TAG" || fail diverged
else
  # Installation depuis une archive : comparée à sa version d'origine pour ne rien écraser
  git clone -q --depth 1 --branch "$TAG" "$UPD_REPO" "$NEW" || fail download
  old="$UPD_FROM" # étiquettes avec ou sans « v »
  git -C "$NEW" fetch -q --depth 1 --no-tags "$UPD_REPO" "+refs/tags/$old:refs/tags/$old" 2>/dev/null \
    || { old="v$UPD_FROM"; git -C "$NEW" fetch -q --depth 1 --no-tags "$UPD_REPO" "+refs/tags/$old:refs/tags/$old"; } || fail download
  # Index à part, relu sur les fichiers en place : sans lui, git liste aussi des fichiers au contenu identique
  changed="$(cd "$NEW" && export GIT_INDEX_FILE=/tmp/old.index && git read-tree "$old" && { git --work-tree="$UPD_DIR" update-index -q --refresh >/dev/null; git --work-tree="$UPD_DIR" diff-files --name-only --diff-filter=M; })" || fail git
  if [ -n "$changed" ]; then echo "$changed"; fail local_changes; fi
  rm -rf "$PREV"; mkdir "$PREV" || fail layout
  : > /tmp/swapped
  FILES_CHANGED=1
  ls -A "$NEW" > /tmp/entries
  while read -r entry; do
    case "$entry" in .git|.env|data|craftarr-data) continue ;; esac
    [ ! -e "$entry" ] || mv "$entry" "$PREV/$entry" || fail layout
    echo "$entry" >> /tmp/swapped
    cp -a "$NEW/$entry" "$entry" || fail layout
  done < /tmp/entries
fi

# ─── 2. Construire, Craftarr toujours en service ─────────────
step build
if keep_images; then IMAGES_KEPT=1; fi
dc build || fail build
dc pull --ignore-buildable --policy missing || fail build

# ─── 3. Basculer ─────────────────────────────────────────────
step restart
sleep 3 # l'interface affiche cette étape avant de perdre la connexion
SWITCHED=1
dc stop -t 20 craftarr || fail start
save_db || fail start
dc up -d --no-build --wait --wait-timeout 600 || fail start

# ─── 4. Ranger ───────────────────────────────────────────────
trap '' TERM INT
rm -rf "$PREV" "$UPD_STATE/db"
restore_owner
drop_previous_images
STEP=done
echo "== Craftarr $UPD_TO est en service"
status done
