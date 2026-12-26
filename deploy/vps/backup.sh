#!/usr/bin/env bash
# Nightly database backup: pg_dump (custom format) of the app database into
# $BACKUP_DIR, keeping 14 daily and 8 weekly dumps, then (if RCLONE_REMOTE is
# set) mirrors that directory off-site with rclone.
#
#   ./backup.sh                 run from /opt/jarvis (systemd timer: jarvis-backup.timer)
#
# Settings come from .env next to this script: BACKUP_DIR, RCLONE_REMOTE.
# Overrides for testing: COMPOSE_FILE, DB_NAME (default jarvis).
set -euo pipefail
cd "$(dirname "$0")"

# Read one KEY=value from .env without sourcing it (values may contain JSON).
env_get() { [[ -f .env ]] && sed -n "s/^$1=//p" .env | tail -n1 || true; }

BACKUP_DIR=${BACKUP_DIR:-$(env_get BACKUP_DIR)}
BACKUP_DIR=${BACKUP_DIR:-/var/backups/jarvis}
RCLONE_REMOTE=${RCLONE_REMOTE-$(env_get RCLONE_REMOTE)}
DB_NAME=${DB_NAME:-jarvis}
KEEP_DAILY=${KEEP_DAILY:-14}
KEEP_WEEKLY=${KEEP_WEEKLY:-8}
compose() { docker compose -f "${COMPOSE_FILE:-compose.yml}" "$@"; }

umask 077
mkdir -p "$BACKUP_DIR/daily" "$BACKUP_DIR/weekly"
stamp=$(date +%F)
out="$BACKUP_DIR/daily/jarvis-$stamp.dump"
tmp="$out.partial"

compose exec -T postgres pg_dump -U jarvis -d "$DB_NAME" -Fc --no-owner >"$tmp"
# A dump that pg_restore can't list is not a backup.
compose exec -T postgres pg_restore --list <"$tmp" >/dev/null
mv "$tmp" "$out"
echo "backup: $out ($(du -h "$out" | cut -f1))"

# Sundays also go to weekly/.
if [[ $(date +%u) == 7 ]]; then
  cp "$out" "$BACKUP_DIR/weekly/jarvis-$(date +%G-W%V).dump"
fi

prune() { # keep the newest $2 files in $1
  find "$1" -maxdepth 1 -name 'jarvis-*.dump' -type f -print0 | xargs -0 -r ls -1t | tail -n +"$(($2 + 1))" | xargs -r rm -f --
}
prune "$BACKUP_DIR/daily" "$KEEP_DAILY"
prune "$BACKUP_DIR/weekly" "$KEEP_WEEKLY"

if [[ -n $RCLONE_REMOTE ]]; then
  # sync mirrors the local retention (deleted locally → deleted remotely).
  docker run --rm -v "$BACKUP_DIR":/data:ro -v "${RCLONE_CONFIG_DIR:-$HOME/.config/rclone}":/config/rclone \
    rclone/rclone:1 sync /data "$RCLONE_REMOTE" --log-level NOTICE
  echo "backup: synced to $RCLONE_REMOTE"
fi
