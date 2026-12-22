#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${BOXES_ENV_FILE:-/mnt/user/appdata/boxes/env/boxes.env}"

dc() {
  docker compose --env-file "$ENV_FILE" -f "${SCRIPT_DIR}/compose.yml" "$@"
}

echo "[deploy] Pulling latest images..."
dc pull

echo "[deploy] Starting database..."
dc up -d db

echo "[deploy] Running database migrations..."
dc run --rm migrate

echo "[deploy] Starting app and cloudflared sidecar..."
dc up -d app cloudflared

echo "[deploy] Verifying container health..."
for _ in $(seq 1 20); do
  if dc exec -T app curl -fsS http://127.0.0.1:8080/healthz 2>/dev/null; then
    echo ""
    echo "[deploy] Done."
    exit 0
  fi
  sleep 2
done
echo "[deploy] Health check timed out." >&2
exit 1
