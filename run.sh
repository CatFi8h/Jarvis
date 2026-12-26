#!/usr/bin/env bash
# One-command runner for jarvis-bot on this machine: builds the bot, starts a
# cloudflared quick tunnel for the Mini App, and runs both. The bot discovers the
# tunnel's random URL by itself (WEBAPP_TUNNEL_METRICS), so nothing needs to be
# pasted into .env.
#
#   ./run.sh            run in the foreground (Ctrl-C stops bot + tunnel)
#   ./run.sh start      run in the background, logs to .run/jarvis.log
#   ./run.sh stop       stop the background run
#   ./run.sh restart    stop + start (rebuilds)
#   ./run.sh status     is it running?
#   ./run.sh logs       follow the log
#   ./run.sh docker …   the full stack in Docker instead (deploy/home/compose.yml,
#                       with this .env): ./run.sh docker up -d | logs -f | down
#
# Set NO_TUNNEL=1 to skip cloudflared and use WEBAPP_URL from .env as-is.
# Postgres is started from docker-compose.yml (service "postgres") if Docker is
# available; set NO_DB=1 to skip that and use your own DATABASE_URL.
# Docker mode: COMPOSE_PROFILES=named (TUNNEL_TOKEN, DOMAIN) or quick in .env —
# see docs/deploy-home.md.
set -euo pipefail

cd "$(dirname "$0")"
RUN_DIR=.run
PID_FILE=$RUN_DIR/jarvis.pid
LOG_FILE=$RUN_DIR/jarvis.log
BIN=$RUN_DIR/jarvis
METRICS_ADDR=127.0.0.1:20241
mkdir -p "$RUN_DIR"

running() { [[ -f $PID_FILE ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; }

find_cloudflared() {
  command -v cloudflared 2>/dev/null && return
  [[ -x $HOME/bin/cloudflared ]] && echo "$HOME/bin/cloudflared" && return
  return 1
}

# fg runs bot (+ tunnel) in the foreground and cleans up both on exit.
fg() {
  if running; then
    echo "already running (pid $(cat "$PID_FILE")) — ./run.sh stop first" >&2
    exit 1
  fi
  [[ -f .env ]] || { echo "no .env — cp .env.example .env and fill it in" >&2; exit 1; }

  if [[ -z ${NO_DB:-} ]]; then
    if command -v docker >/dev/null 2>&1; then
      echo "starting postgres (docker compose)…"
      docker compose up -d --wait postgres
    else
      echo "docker not found — expecting Postgres at DATABASE_URL from .env" >&2
    fi
  fi

  if command -v npx >/dev/null 2>&1; then
    echo "building web UI…"
    make web >/dev/null
  else
    echo "node/npx not found — serving the 'web UI not built' page (run make web elsewhere)" >&2
  fi

  echo "building…"
  local version
  version=$(git describe --tags --always --dirty 2>/dev/null || echo dev)
  go build -ldflags "-X jarvis-bot/internal/platform/buildinfo.Version=$version" -o "$BIN" ./cmd/jarvis

  # Globals, not locals: the EXIT trap runs after fg has returned.
  cf_pid="" bot_pid=""
  cleanup() {
    [[ -n $bot_pid ]] && kill "$bot_pid" 2>/dev/null && wait "$bot_pid" 2>/dev/null || true
    [[ -n $cf_pid ]] && kill "$cf_pid" 2>/dev/null && wait "$cf_pid" 2>/dev/null || true
    rm -f "$PID_FILE"
  }
  trap cleanup EXIT
  trap 'exit 130' INT TERM
  echo $$ > "$PID_FILE"

  if [[ -z ${NO_TUNNEL:-} ]]; then
    local cf
    if cf=$(find_cloudflared); then
      "$cf" tunnel --no-autoupdate --metrics "$METRICS_ADDR" \
        --url "http://localhost:${WEBAPP_PORT:-8090}" >"$RUN_DIR/cloudflared.log" 2>&1 &
      cf_pid=$!
      # Exported empty values win over .env (godotenv never overrides).
      export WEBAPP_URL="" WEBAPP_TUNNEL_METRICS="http://$METRICS_ADDR"
      echo "tunnel starting (log: $RUN_DIR/cloudflared.log)"
    else
      echo "cloudflared not found — Mini App will use WEBAPP_URL from .env, if any" >&2
    fi
  fi

  # Background + wait so a TERM from ./run.sh stop is handled immediately.
  "$BIN" &
  bot_pid=$!
  wait "$bot_pid"
}

case "${1:-fg}" in
  fg) fg ;;
  start)
    if running; then echo "already running (pid $(cat "$PID_FILE"))"; exit 0; fi
    nohup "$0" fg >>"$LOG_FILE" 2>&1 &
    sleep 1
    if running; then echo "started (pid $(cat "$PID_FILE")), logs: ./run.sh logs"
    else echo "failed to start — see $LOG_FILE" >&2; tail -n 20 "$LOG_FILE" >&2; exit 1; fi
    ;;
  stop)
    if running; then
      kill "$(cat "$PID_FILE")"
      for _ in $(seq 1 20); do running || break; sleep 0.5; done
      if running; then echo "still shutting down (pid $(cat "$PID_FILE"))" >&2; exit 1; fi
      echo "stopped"
    else
      echo "not running"; rm -f "$PID_FILE"
    fi
    ;;
  restart) "$0" stop; "$0" start ;;
  status)
    if running; then echo "running (pid $(cat "$PID_FILE"))"; else echo "not running"; exit 1; fi
    ;;
  logs) touch "$LOG_FILE"; tail -n 50 -f "$LOG_FILE" ;;
  docker)
    shift
    [[ -f .env ]] || { echo "no .env — cp .env.example .env and fill it in" >&2; exit 1; }
    if running; then echo "the bare bot is running (./run.sh stop first): one listener per token" >&2; exit 1; fi
    exec docker compose -f deploy/home/compose.yml --env-file .env "$@"
    ;;
  *) sed -n '2,20p' "$0"; exit 2 ;;
esac
