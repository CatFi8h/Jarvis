# jarvis-bot

One Telegram bot, several independent parsers. Each parser runs its own poll
loop and its own set of chat commands; every chat opts in to whichever parsers
it wants and receives only that parser's messages. All state (chats, searches,
settings) lives in Postgres.

## Parsers

- **nike** — polls Nike's availability API for a product group and alerts when a
  target size restocks.
- **gr** — polls gr.com.ge for free seats on Tbilisi↔Batumi trains. Each chat
  creates its own searches from Telegram (direction + date + departure time
  and/or train number) and can run several at once; searches survive restarts.

## Telegram Mini App

The GR parser has a button-driven Mini App (no typing): pick a direction → pick
a date → tap a train from the live list to start watching it. Active watches are
managed in the same app (check now / stop / book link); seat alerts still arrive
as chat messages from the watcher loop.

Telegram requires the app to be served over **public HTTPS**. Both ways of
running below start a cloudflared quick tunnel and the bot discovers its random
URL by itself (via cloudflared's `--metrics` `/quicktunnel` endpoint), so
there's nothing to paste into `.env`. If the tunnel restarts with a new URL the
bot picks it up within a minute and re-points the menu button.

For a stable URL (your own domain behind Caddy/nginx, a Cloudflare named
tunnel, ngrok static domain…) set `WEBAPP_URL=https://…` in `.env` and run with
`NO_TUNNEL=1 ./run.sh`; a fixed `WEBAPP_URL` always wins over discovery.

The bot then sets its menu button (next to the message input) to open the app,
and `/app` (or `/start`) sends an "Open Train Watch" button. Requests are
authenticated with the Mini App `initData` signature, so the backend knows the
Telegram user without any login. With neither `WEBAPP_URL` nor
`WEBAPP_TUNNEL_METRICS` set the app is off; text commands keep working either way.

## Layout

```
cmd/jarvis/main.go     # entrypoint: load .env, config, logging, run the bot
run.sh                 # local runner (bot + quick tunnel)
Makefile               # build / test / vet / lint / run / docker
Dockerfile, docker-compose.yml
.github/workflows/     # CI: make vet test lint build
internal/
  platform/config/     # all env vars → one typed, validated Config
  platform/log/        # log/slog setup (LOG_FORMAT, LOG_LEVEL)
  platform/db/         # Postgres pool (pgx), ping-with-retry on start
  store/               # goose migrations (embedded), sqlc queries + generated code, test helper
  bot/                 # parser wiring, command dispatch, tunnel URL discovery
  tg/                  # Telegram Bot API client (send + long-poll + web_app buttons)
  importjson/          # one-time import of the old subscribers.json / gr_searches.json
  parser/              # Parser interface (Name/Run/Handle/StatusLine)
  nike/                # Nike parser
  gr/                  # GR ticket parser (+ api.go: structured API for the Mini App)
  webapp/              # Mini App: static frontend (embedded) + JSON API + initData auth
```

## Run

First time: `cp .env.example .env` and fill in `TELEGRAM_BOT_TOKEN`,
`POSTGRES_PASSWORD` and `DATABASE_URL` (same password), plus each parser's
config. State lives in Postgres, which is migrated on start
(`MIGRATE_ON_START=true`).

### Upgrading from the JSON files

Before Postgres the bot kept state in `data/subscribers.json` and
`data/gr_searches.json`. Import them once (safe to re-run; existing rows are
skipped; searches whose date has passed are dropped; search ids get renumbered):

```sh
go run ./cmd/jarvis import-json --dry-run      # see what would happen
go run ./cmd/jarvis import-json                # defaults: data/subscribers.json, data/gr_searches.json
# in Docker (./data is mounted at /data):
docker compose run --rm bot import-json --subscribers /data/subscribers.json --searches /data/gr_searches.json
```

### Postgres

The bot needs Postgres 17. `docker compose up` starts it for you. For `./run.sh`
or `go run`, start just the database:

```sh
make db-up                              # = docker compose up -d --wait postgres (127.0.0.1:5432)
go run ./cmd/jarvis migrate status      # also: migrate up | migrate down
docker compose exec postgres psql -U jarvis   # SQL shell
```

DB tests run when `TEST_DATABASE_URL` is set (they skip otherwise); each test
creates its own schema and drops it afterwards, so pointing it at the dev
database is fine:

```sh
make db-up
TEST_DATABASE_URL=postgres://jarvis:<password>@localhost:5432/jarvis?sslmode=disable make test
```

After editing `internal/store/queries/*.sql` or a migration, run `make sqlc` and
commit the regenerated `internal/store/storedb/`.

Config is read and validated once at startup; if anything is wrong (missing
token, unparseable duration, …) the bot exits with one error listing every
problem. Logs go to stderr via `log/slog`: `LOG_FORMAT=text|json` (default
text), `LOG_LEVEL=debug|info|warn|error` (default info).

### Development

```sh
make build          # → bin/jarvis
make test vet lint  # lint needs golangci-lint v2
make sqlc           # regenerate sqlc code (first run compiles sqlc, ~1 min)
make run            # go run ./cmd/jarvis (bare bot, no tunnel)
make docker         # docker build -t jarvis-bot .
```

### On this machine — `./run.sh`

Needs Go, Docker (for Postgres; `NO_DB=1` to use your own `DATABASE_URL`) and
`cloudflared` (on `PATH` or at `~/bin/cloudflared`).

```sh
./run.sh            # foreground; Ctrl-C stops bot + tunnel
./run.sh start      # background (logs in .run/jarvis.log)
./run.sh stop | restart | status | logs
```

### Anywhere with Docker — `docker compose`

Runs Postgres, the bot and a cloudflared tunnel as three containers (the bot
waits for Postgres to be healthy and migrates it); works the same on a
laptop or a VPS. `restart: unless-stopped` brings it back after crashes and
reboots (as long as Docker starts on boot).

```sh
docker compose up -d --build   # start / update after code changes
docker compose logs -f bot     # watch logs
docker compose down            # stop
```

To move to a server: copy the repo and `.env`, `pg_dump` the database and
restore it there, then `docker compose up -d --build`.
Postgres data lives in the `jarvis_pgdata` Docker volume (`docker compose down -v` deletes it).

Only one copy of the bot may run per token (Telegram allows a single
`getUpdates` listener) — stop the local one before starting it elsewhere.

### Turning parsers off

A parser whose config is missing is skipped with a warning. To switch one off
even though it's configured, list it in `DISABLED_PARSERS` (e.g.
`DISABLED_PARSERS=nike`). The bot needs at least one parser running.

## Telegram commands

- `/start`, `/help` — list parsers and their commands
- `/status` — state of all parsers
- Per parser (`nike`, `gr`):
  - `/<parser>_start` — subscribe and show current state
  - `/<parser>_stop` / `/<parser>_continue` — pause / resume alerts
  - `/<parser>_status` — current state
  - `/<parser>_check` — check right now
- GR only:
  - `/gr_trains tb|bt <date>` — list trains, times and seats
    (`tb` = Tbilisi→Batumi, `bt` = Batumi→Tbilisi; date = `YYYY-MM-DD`,
    `today` or `tomorrow`)
  - `/gr_search tb|bt <date> <HH:MM and/or train №>` — start watching a train;
    repeat for as many concurrent searches as you like, e.g.
    `/gr_search tb 2026-08-20 06:00`, `/gr_search tb 2026-08-20 08:00`,
    `/gr_search bt 2026-08-21 14:00`
  - `/gr_list` — your active searches (with ids)
  - `/gr_cancel <id|all>` — stop a search
  - `/gr_check [id]` — poll now
  - `/gr_heartbeat_off`, `/gr_heartbeat_on`

Subscriptions, per-chat flags and searches are stored in Postgres and survive
restarts.

## Roadmap

Jarvis is becoming a public platform at `trains.yurchenko.dev`: Postgres,
React Mini App + web UI (EN/RU/KA) with charts, an admin panel, and Hetzner VPS
or home deploys. Ticket purchase comes after that. Target design:
[`docs/architecture.md`](docs/architecture.md); step-by-step tasks:
[`docs/tasks/`](docs/tasks/README.md).
