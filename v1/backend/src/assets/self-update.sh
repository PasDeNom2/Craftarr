# Mise à jour de Craftarr, exécutée par un container temporaire (voir services/selfUpdate.js).
# Le backend ne peut pas se remplacer lui-même : son propre arrêt couperait l'opération.
#
# UPD_DIR      dossier d'installation (monté)      UPD_STATE  dossier d'état (data/update, monté)
# UPD_DATA     dossier data/ (monté)               UPD_PROJECT nom du projet Compose
# UPD_REPO     dépôt git officiel                  UPD_FROM / UPD_TO  versions (2.13.0)
# UPD_WIN_DIR  chemin Windows de l'installation, UPD_WIN_DATA celui de data/ (Docker Desktop)
#
# Rien n'est arrêté avant la fin de la construction. Ensuite, tout échec remet l'ancienne version.
set -u
umask 022
LOG="$UPD_STATE/update.log"
NEW=/tmp/new
PREV="$UPD_DIR/.craftarr-previous"
TAG="v$UPD_TO"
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
  for s in backend frontend; do
    old="$(service_image $s)"
    [ -n "$old" ] && docker tag "$old" "$UPD_PROJECT-$s:previous" || return 1
  done
}
restore_images() {
  if [ -n "$IMAGES_KEPT" ]; then
    for s in backend frontend; do docker tag "$UPD_PROJECT-$s:previous" "$UPD_PROJECT-$s:latest" || return 1; done
  elif [ -n "$SWITCHED" ]; then
    dc build # ancien code déjà remis en place
  fi
}
drop_previous_images() {
  docker rmi "$UPD_PROJECT-backend:previous" "$UPD_PROJECT-frontend:previous" >/dev/null 2>&1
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
  find "$UPD_DIR" \( -path "$UPD_DIR/data" -o -path "$UPD_DATA" -o -name node_modules \) -prune -o -user 0 -exec chown -h "$owner" {} + 2>/dev/null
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
    dc logs --tail 40 backend
    dc stop -t 15 backend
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
[ -f docker-compose.yml ] && [ -d backend ] && [ -d frontend ] || fail layout
if [ -n "${UPD_WIN_DIR:-}" ]; then
  for f in docker-compose.override.yml docker-compose.override.yaml compose.override.yml compose.override.yaml; do
    [ ! -e "$f" ] || fail custom_compose
  done
  # Sous Windows, « ./data » serait résolu dans ce container : chemins d'origine imposés
  printf 'services:\n  backend:\n    labels:\n      craftarr.install-dir: '\''%s'\''\n    volumes:\n      - type: bind\n        source: '\''%s'\''\n        target: /data\n' \
    "$UPD_WIN_DIR" "$UPD_WIN_DATA" > /tmp/windows.yml
fi
git config --global --add safe.directory '*'
git config --global core.fileMode false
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
  git -C "$NEW" fetch -q --depth 1 --no-tags "$UPD_REPO" "+refs/tags/v$UPD_FROM:refs/tags/v$UPD_FROM" || fail download
  changed="$(cd "$NEW" && git --work-tree="$UPD_DIR" diff --name-only --diff-filter=M "v$UPD_FROM" --)" || fail git
  if [ -n "$changed" ]; then echo "$changed"; fail local_changes; fi
  rm -rf "$PREV"; mkdir "$PREV" || fail layout
  : > /tmp/swapped
  FILES_CHANGED=1
  ls -A "$NEW" > /tmp/entries
  while read -r entry; do
    case "$entry" in .git|.env|data) continue ;; esac
    [ ! -e "$entry" ] || mv "$entry" "$PREV/$entry" || fail layout
    echo "$entry" >> /tmp/swapped
    cp -a "$NEW/$entry" "$entry" || fail layout
  done < /tmp/entries
fi

# ─── 2. Construire, Craftarr toujours en service ─────────────
step build
if keep_images; then IMAGES_KEPT=1; fi
if [ -n "$(docker ps -q --filter "label=com.docker.compose.project=$UPD_PROJECT" --filter "label=com.docker.compose.service=mc-router")" ]; then
  export COMPOSE_PROFILES=router
fi
dc build || fail build
dc pull --ignore-buildable --policy missing || fail build

# ─── 3. Basculer ─────────────────────────────────────────────
step restart
sleep 3 # l'interface affiche cette étape avant de perdre la connexion
SWITCHED=1
dc stop -t 15 backend || fail start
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
