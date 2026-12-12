#!/bin/sh
# Restore a dump made by scripts/backup.sh into an EMPTY database.
#
#   PGHOST=... PGUSER=... PGPASSWORD=... scripts/restore.sh backups/servicesphere_20261212T000000Z.dump servicesphere_restore
#
# Restore into a new database first, check it, then switch the application's
# DATABASE_URL — never restore over the live database.
set -eu

FILE="${1:?usage: restore.sh <dump-file> <target-database>}"
TARGET="${2:?usage: restore.sh <dump-file> <target-database>}"

createdb "$TARGET"
pg_restore --no-owner --no-privileges --exit-on-error --dbname="$TARGET" "$FILE"
psql --dbname="$TARGET" -Atc "SELECT 'restored: ' || count(*) || ' users, ' || (SELECT count(*) FROM bookings) || ' bookings' FROM users"
