#!/usr/bin/env bash
# Creates a timestamped PostgreSQL dump and optional media rsync copy to BACKUP_DIR.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_DIR="${MOVING_ENV_DIR:-/mnt/user/appdata/moving-management/env}"
HOST_ENV="${ENV_DIR}/host.env"
BACKUP_DIR="${MOVING_BACKUP_DIR:-/mnt/main/backups/moving-management}"
MEDIA_DIR="${MOVING_MEDIA_DIR:-/mnt/main/data/moving-management/media}"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"

mkdir -p "${BACKUP_DIR}/db" "${BACKUP_DIR}/media"

dc() {
  if [[ -f "$HOST_ENV" ]]; then
    docker compose --env-file "$HOST_ENV" -f "${SCRIPT_DIR}/compose.yml" "$@"
  else
    docker compose -f "${SCRIPT_DIR}/compose.yml" "$@"
  fi
}

echo "[backup] Dumping PostgreSQL database to ${BACKUP_DIR}/db/moving-${STAMP}.sql.gz"
dc exec -T db sh -c 'pg_dump -U "$POSTGRES_USER" "$POSTGRES_DB"' | gzip -9 > "${BACKUP_DIR}/db/moving-${STAMP}.sql.gz"

if command -v rsync >/dev/null 2>&1 && [[ -d "$MEDIA_DIR" ]]; then
  echo "[backup] Syncing media directory to ${BACKUP_DIR}/media/"
  rsync -a "${MEDIA_DIR}/" "${BACKUP_DIR}/media/"
fi

# Retain last 14 database dumps
ls -1t "${BACKUP_DIR}/db"/moving-*.sql.gz 2>/dev/null | tail -n +15 | xargs -r rm -f
echo "[backup] Completed."
