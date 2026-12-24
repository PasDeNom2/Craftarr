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

# Fuseau horaire de l'hôte pour les tâches planifiées, s'il n'est pas déjà choisi
if [ -z "$(env_value TZ)" ]; then
  HOST_TZ="$(cat /etc/timezone 2>/dev/null || true)"
  [ -n "$HOST_TZ" ] || HOST_TZ="$(readlink /etc/localtime 2>/dev/null | sed 's|.*zoneinfo/||' || true)"
  if [ -n "$HOST_TZ" ]; then
    { grep -v '^TZ=' .env || true; echo "TZ=$HOST_TZ"; } > .env.tmp
    cat .env.tmp > .env
    rm -f .env.tmp
  fi
fi

mkdir -p data

echo "Construction et démarrage de Craftarr (quelques minutes la première fois)…"
docker compose up -d --build --wait

PORT="$(env_value UI_PORT)"
echo ""
echo "Craftarr est prêt : http://localhost:${PORT:-1024}"
TOKEN="$(docker compose logs --no-log-prefix backend 2>/dev/null | sed -n 's/.*Jeton de configuration : *\([0-9A-F]*\).*/\1/p' | tail -n 1)"
if [ -n "$TOKEN" ] && docker compose exec -T backend wget -qO- http://127.0.0.1:3000/api/auth/setup-needed 2>/dev/null | grep -q '"needed":true'; then
  echo "Jeton pour créer le compte administrateur : $TOKEN"
fi
