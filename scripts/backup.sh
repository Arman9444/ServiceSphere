#!/bin/sh
# Logical PostgreSQL backup (pg_dump custom format) with retention.
# Uses the standard libpq variables: PGHOST, PGPORT, PGUSER, PGPASSWORD, PGDATABASE.
#
#   BACKUP_DIR=./backups BACKUP_KEEP_DAYS=14 scripts/backup.sh
#
# Custom-format dumps are compressed and restorable table by table with
# pg_restore. Copy them off the host (object storage, another machine):
# a backup on the same disk as the database is not a backup.
set -eu

BACKUP_DIR="${BACKUP_DIR:-./backups}"
KEEP_DAYS="${BACKUP_KEEP_DAYS:-14}"
DB="${PGDATABASE:-servicesphere}"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
FILE="$BACKUP_DIR/${DB}_${STAMP}.dump"

mkdir -p "$BACKUP_DIR"
pg_dump --format=custom --no-owner --no-privileges --file="$FILE.partial" "$DB"
# Verify the archive is readable before publishing it.
pg_restore --list "$FILE.partial" > /dev/null
mv "$FILE.partial" "$FILE"
echo "backup written: $FILE ($(du -h "$FILE" | cut -f1))"

find "$BACKUP_DIR" -name "${DB}_*.dump" -type f -mtime +"$KEEP_DAYS" -print -delete
