#!/usr/bin/env bash
set -euo pipefail

# Nightly backup script for Unraid User Scripts (PostgreSQL dump + media rsync).
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${BOXES_ENV_FILE:-/mnt/user/appdata/boxes/env/boxes.env}"
BACKUP_DIR="${BOXES_BACKUP_DIR:-/mnt/main/backups/boxes}"
MEDIA_DIR="${BOXES_MEDIA_DIR:-/mnt/main/data/boxes/media}"
KEEP_DAYS="${KEEP_DAYS:-14}"

mkdir -p "${BACKUP_DIR}/db" "${BACKUP_DIR}/media"
STAMP="$(date -u +%Y%m%d-%H%M%S)"
DUMP_FILE="${BACKUP_DIR}/db/boxes-${STAMP}.sql.gz"

echo "[backup] Dumping PostgreSQL to ${DUMP_FILE}..."
docker compose --env-file "$ENV_FILE" -f "${SCRIPT_DIR}/compose.yml" exec -T db \
  sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" --no-owner --no-privileges' \
  | gzip -c > "${DUMP_FILE}.tmp"
mv "${DUMP_FILE}.tmp" "${DUMP_FILE}"

echo "[backup] Syncing media from ${MEDIA_DIR}..."
if [[ -d "$MEDIA_DIR" ]]; then
  rsync -a --delete "${MEDIA_DIR}/" "${BACKUP_DIR}/media/"
fi

echo "[backup] Pruning DB dumps older than ${KEEP_DAYS} days..."
find "${BACKUP_DIR}/db" -type f -name 'boxes-*.sql.gz' -mtime "+${KEEP_DAYS}" -delete

echo "[backup] Completed successfully."
