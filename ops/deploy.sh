#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${BOXES_ENV_FILE:-/mnt/user/appdata/boxes/env/boxes.env}"
APPDATA_ROOT="$(dirname "$(dirname "$(dirname "$ENV_FILE")")")"
SHARED_OAUTH_ENV="${HOMELAB_GOOGLE_OAUTH_ENV:-${APPDATA_ROOT}/homelab-google-oauth.env}"

dc() {
  local env_args=()
  if [ -f "$SHARED_OAUTH_ENV" ]; then
    env_args+=(--env-file "$SHARED_OAUTH_ENV")
  fi
  env_args+=(--env-file "$ENV_FILE")
  docker compose "${env_args[@]}" -f "${SCRIPT_DIR}/compose.yml" "$@"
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
