#!/usr/bin/env bash
# Rehearse a database restore into a throwaway database on the running
# PostgreSQL service, verify the restored schema and core rows, then drop it.
#
# Usage:
#   scripts/restore-drill.sh [DUMP] [--keep]
#
#   DUMP    backups/suncrow-db-<ts>.sql.gz (default: newest in backups/)
#   --keep  keep the drill database for manual inspection; prints its name
#
# The production database is never touched. The drill database is created with
# a unique name, so concurrent or interrupted drills do not collide.
set -euo pipefail
cd "$(dirname "$0")/.."

KEEP=0
DUMP=""
while [ $# -gt 0 ]; do
  case "$1" in
    --keep) KEEP=1; shift ;;
    -h|--help) sed -n '2,14p' "$0" | sed -E 's/^# ?//'; exit 0 ;;
    -*) echo "unknown option: $1" >&2; exit 2 ;;
    *) DUMP="$1"; shift ;;
  esac
done

if [ -f .env ]; then
  set -a
  # shellcheck disable=SC1091
  . ./.env
  set +a
fi
PGUSER_NAME="${POSTGRES_USER:-suncrow}"
PGDATABASE_NAME="${POSTGRES_DB:-suncrow}"

if [ -z "$DUMP" ]; then
  DUMP=$(ls -1t backups/suncrow-db-*.sql.gz 2>/dev/null | head -n 1 || true)
fi
if [ -z "$DUMP" ] || [ ! -f "$DUMP" ]; then
  echo "no database dump found; run scripts/backup.sh first" >&2
  exit 2
fi

case "$(basename "$DUMP")" in
  *.sql.gz) ;;
  *) echo "expected a .sql.gz dump, got $DUMP" >&2; exit 2 ;;
esac

DRILL_DB="suncrow_restore_drill_$(date -u +%Y%m%d%H%M%S)_$$"
created=0
cleanup() {
  if [ "$created" -eq 1 ] && [ "$KEEP" -eq 0 ]; then
    docker compose exec -T postgres env DRILL_DB="$DRILL_DB" \
      psql -v ON_ERROR_STOP=1 -U "$PGUSER_NAME" -d postgres \
      -c 'DROP DATABASE IF EXISTS "'"$DRILL_DB"'"' >/dev/null || true
  fi
}
trap cleanup EXIT

echo "restore drill: $DUMP -> $DRILL_DB"
docker compose exec -T postgres env DRILL_DB="$DRILL_DB" \
  psql -v ON_ERROR_STOP=1 -U "$PGUSER_NAME" -d postgres \
  -c 'CREATE DATABASE "'"$DRILL_DB"'"' >/dev/null
created=1

gunzip -c "$DUMP" | docker compose exec -T postgres \
  psql -v ON_ERROR_STOP=1 -q -U "$PGUSER_NAME" -d "$DRILL_DB" >/dev/null

echo "restored; checking schema and core rows"
docker compose exec -T postgres env DRILL_DB="$DRILL_DB" \
  psql -v ON_ERROR_STOP=1 -U "$PGUSER_NAME" -d "$DRILL_DB" -Atc "
SELECT 'migrations=' || count(*) || ' latest=' || COALESCE(max(version)::text, '-')
FROM schema_migrations;
SELECT 'tasks=' || count(*) FROM tasks;
SELECT 'assets=' || count(*) FROM assets;
SELECT 'scan_jobs=' || count(*) FROM scan_jobs;"

if [ "$KEEP" -eq 1 ]; then
  echo "kept drill database $DRILL_DB; drop it with:"
  echo "  docker compose exec -T postgres dropdb -U $PGUSER_NAME $DRILL_DB"
else
  echo "restore drill passed; dropping $DRILL_DB"
fi
