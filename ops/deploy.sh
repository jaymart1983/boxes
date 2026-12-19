#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_DIR="${MOVING_ENV_DIR:-/mnt/user/appdata/moving-management/env}"
HOST_ENV="${ENV_DIR}/host.env"

dc() {
  if [[ -f "$HOST_ENV" ]]; then
    docker compose --env-file "$HOST_ENV" -f "${SCRIPT_DIR}/compose.yml" "$@"
  else
    docker compose -f "${SCRIPT_DIR}/compose.yml" "$@"
  fi
}

echo "[deploy] Pulling latest images..."
dc pull

echo "[deploy] Starting database..."
dc up -d db

echo "[deploy] Running database migrations..."
dc run --rm migrate

echo "[deploy] Starting app..."
dc up -d app

echo "[deploy] Verifying container health..."
for _ in $(seq 1 20); do
  if dc exec -T app python -c "import urllib.request as u; print(u.urlopen('http://127.0.0.1:8000/healthz', timeout=4).read().decode())" 2>/dev/null; then
    echo "[deploy] Done."
    exit 0
  fi
  sleep 2
done
echo "[deploy] Health check timed out." >&2
exit 1
