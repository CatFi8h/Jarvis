#!/usr/bin/env bash
# Restore a backup made by backup.sh into the app database (replacing it).
#
#   ./restore.sh /var/backups/jarvis/daily/jarvis-2027-01-15.dump
#   ./restore.sh --yes FILE          no confirmation prompt
#
# Stops the app, recreates the database, restores the dump, starts the app and
# waits for /readyz. Overrides for testing: COMPOSE_FILE, DB_NAME (default
# jarvis), NO_APP=1 (don't stop/start the app container).
set -euo pipefail
cd "$(dirname "$0")"

yes=0
if [[ ${1:-} == --yes ]]; then yes=1; shift; fi
file=${1:?usage: restore.sh [--yes] FILE.dump}
[[ -f $file ]] || { echo "no such file: $file" >&2; exit 1; }
DB_NAME=${DB_NAME:-jarvis}
[[ $DB_NAME =~ ^[a-z_][a-z0-9_]*$ ]] || { echo "bad DB_NAME" >&2; exit 1; }
compose() { docker compose -f "${COMPOSE_FILE:-compose.yml}" "$@"; }
psql_admin() { compose exec -T postgres psql -U jarvis -d postgres -v ON_ERROR_STOP=1 -q "$@"; }

compose exec -T postgres pg_restore --list <"$file" >/dev/null || { echo "not a pg_dump custom-format file: $file" >&2; exit 1; }
if [[ $yes != 1 ]]; then
  read -r -p "Replace database '$DB_NAME' with $file? Everything in it now is lost. [y/N] " a
  [[ $a == y || $a == Y ]] || exit 1
fi

[[ ${NO_APP:-0} == 1 ]] || compose stop jarvis
psql_admin -c "DROP DATABASE IF EXISTS $DB_NAME WITH (FORCE)"
psql_admin -c "CREATE DATABASE $DB_NAME OWNER jarvis"
compose exec -T postgres pg_restore -U jarvis -d "$DB_NAME" --no-owner --exit-on-error <"$file"
echo "restore: $file → $DB_NAME"

if [[ ${NO_APP:-0} != 1 ]]; then
  compose start jarvis
  for _ in $(seq 1 30); do
    body=$(compose exec -T jarvis wget -qO- http://127.0.0.1:8090/readyz 2>/dev/null || true)
    if [[ $body == *'"ok":true'* ]]; then
      echo "restore: app is ready"
      exit 0
    fi
    sleep 2
  done
  echo "restore: app did not become ready — check: docker compose logs jarvis" >&2
  exit 1
fi
