#!/bin/sh
# Installe ou met à jour Craftarr (Linux, macOS). Peut être relancé sans risque.
set -e
cd "$(dirname "$0")"

fail() { echo "Erreur : $1" >&2; exit 1; }

command -v docker >/dev/null 2>&1 || fail "Docker n'est pas installé — https://docs.docker.com/engine/install/"
docker compose version >/dev/null 2>&1 || fail "Docker Compose v2 est absent — installez le paquet docker-compose-plugin"
docker info >/dev/null 2>&1 || fail "Docker ne répond pas : démarrez-le, ou ajoutez votre compte au groupe « docker » (sudo usermod -aG docker \$USER, puis reconnectez-vous)"

[ -f .env ] || cp .env.example .env
chmod 600 .env   # peut contenir des clés API

# Lit une variable du .env (vide si absente)
env_value() { sed -n "s/^$1=//p" .env | tail -n 1 | tr -d '\r'; }
# Écrit une variable dans le .env
env_set() {
  { grep -v "^$1=" .env || true; echo "$1=$2"; } > .env.tmp
  cat .env.tmp > .env
  rm -f .env.tmp
}

# Fuseau horaire de l'hôte pour les automatisations, s'il n'est pas déjà choisi
if [ -z "$(env_value TZ)" ]; then
  HOST_TZ="$(cat /etc/timezone 2>/dev/null || true)"
  [ -n "$HOST_TZ" ] || HOST_TZ="$(readlink /etc/localtime 2>/dev/null | sed 's|.*zoneinfo/||' || true)"
  [ -z "$HOST_TZ" ] || env_set TZ "$HOST_TZ"
fi

DATA="$(env_value CRAFTARR_DATA_DIR)"; DATA="${DATA:-craftarr-data}"
OLD="$(env_value CRAFTARR_V1_DIR)"; OLD="${OLD:-data}"
owner() { stat -c "%$2" "$1" 2>/dev/null || stat -f "%$2" "$1"; }

# Craftarr tourne avec le compte qui l'installe (1000 depuis root), ou celui qui possède l'ancienne installation
# (Docker Desktop gère lui-même les droits)
if [ "$(uname -s)" = Linux ] && [ -z "$(env_value PUID)" ]; then
  if [ -f "$OLD/craftarr.db" ]; then U="$(owner "$OLD/craftarr.db" u)"; G="$(owner "$OLD/craftarr.db" g)"; else U="$(id -u)"; G="$(id -g)"; fi
  [ "$U" != 0 ] || { U=1000; G=1000; }
  [ "$U:$G" = "1000:1000" ] || { env_set PUID "$U"; env_set PGID "$G"; }
fi
U="$(env_value PUID)"; U="${U:-1000}"; G="$(env_value PGID)"; G="${G:-1000}"

mkdir -p "$DATA" "$OLD"
echo "Construction de Craftarr (quelques minutes la première fois)…"
docker compose build
if [ "$(uname -s)" = Linux ] && [ "$(owner "$DATA" u)" != "$U" ]; then
  # Rendre le dossier à ce compte peut demander des droits que l'on n'a pas : Docker les a
  docker compose pull --quiet docker-proxy
  docker run --rm -u 0 --entrypoint chown -v "$PWD/$DATA:/d" "$(docker compose config --images | grep docker-socket-proxy)" -R "$U:$G" /d
fi
echo "Démarrage…"
# --remove-orphans : retire les conteneurs de l'interface 2.x (leurs données ne sont pas touchées)
docker compose up -d --no-build --wait --remove-orphans || { docker compose logs --tail 30 craftarr; fail "Craftarr n'a pas démarré (détails ci-dessus)"; }

PORT="$(env_value UI_PORT)"; PORT="${PORT:-1024}"; PORT="${PORT##*:}"
# Code du dernier démarrage, affiché seulement tant qu'aucun compte n'existe
CODE="$(docker compose logs --no-log-prefix craftarr 2>/dev/null | awk '/code de premier d/ { c = $0; sub(/.*=/, "", c) } /Craftarr d.*marr/ { out = c; c = "" } END { print out }')"
if [ -n "$CODE" ] && command -v curl >/dev/null 2>&1 && ! curl -fs "http://localhost:$PORT/api/setup" | grep -q '"needed":true'; then CODE=""; fi
echo ""
if [ -n "$CODE" ]; then
  echo "Craftarr est prêt. Créez votre compte : http://localhost:$PORT/#code=$CODE"
  echo "(code de premier démarrage : $CODE)"
else
  echo "Craftarr est prêt : http://localhost:$PORT"
fi
