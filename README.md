# jarvis-bot

One Telegram bot, several watch providers. One scheduler polls every watched
target (a route+date, a product) once per interval no matter how many people
watch it, stays polite to the upstream site (rate limit, jitter, backoff,
circuit breaker), records every poll and seat change, and queues alerts for the
owners; alerts arrive with 🎟 Book / ⏹ Stop / 📱 Open app buttons. The bot
speaks English, Russian and Georgian (`/lang`). Each provider has its own chat
commands. All state (chats, watches, polls, settings) lives in Postgres.

You can run two instances against one database (e.g. during a redeploy): only
the one holding the leader lock talks to Telegram and polls; the other stands
by and takes over within ~10 s.

## Providers

- **nike** — Nike's availability API for a product group; alerts when a target
  size restocks. Off by default.
- **gr** — gr.com.ge free seats on Tbilisi↔Batumi trains. Each chat
  creates its own searches from Telegram (direction + date + departure time
  and/or train number) and can run several at once; searches survive restarts.

## Telegram Mini App

GR has a button-driven Mini App (no typing), also usable in a normal browser:

- **Search** — direction with swap, a 14-day date strip plus a calendar, train
  cards (departure → arrival, duration, seats per class, lowest price, "on
  sale soon" / "watched" badges) with Watch and Book. A **Calendar** view shows
  a heatmap of known free seats per train and day; tap a cell to open that day.
  Dates go up to 20 days ahead, the window gr.com.ge sells online (the bot's
  `/gr_search` rejects later dates too).
- **Book** buttons (Mini App and Telegram alerts) open gr.com.ge's results for
  that route and date, in your language, and name the train to pick there
  ("🎟 Book N812 17:10") — the site can't preselect a train.
- **Watches** — grouped by date: status, last checked, a seat sparkline,
  check now / pause / mute / stop, and your quota ("3 / 5"). Each watch has a
  detail page with a free-seats timeline per class and markers for alerts sent.
- **Alerts** — the messages the bot sent you. **Settings** — language, pause
  all alerts, periodic summaries, theme (browser), log out, Open in Telegram.

Seat alerts still arrive as chat messages from the watcher loop. Screenshots:
[`docs/screenshots/t09/`](docs/screenshots/t09/).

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
  bot/                 # wiring (providers, scheduler, sender, commands), dispatch, tunnel URL discovery
  watch/               # Provider interface + scheduler (dedup, rate limit, breaker, snapshots, alerts)
  providers/gr/        # gr.com.ge provider (requests, parsing, matching, train lists)
  providers/nike/      # Nike provider
  notify/              # outbox sender: rate limits, retries, blocked users, buttons
  i18n/                # en / ru / ka message catalogs
  tg/                  # Telegram Bot API client (send + long-poll + web_app buttons)
  importjson/          # one-time import of the old subscribers.json / gr_searches.json
  nike/                # /nike_* commands
  gr/                  # /gr_* commands (+ api.go: structured API for the Mini App)
  api/                 # REST API v1 (contract: api/openapi.yaml) + serves the Mini App
  auth/                # Telegram initData / Login Widget, sessions, CSRF, quotas
  webui/               # embeds the built SPA (web/ → internal/webui/dist)
web/                   # React + TypeScript SPA (Mini App + web), see web/ README section
```

## Run

First time: `cp .env.example .env` and fill in `TELEGRAM_BOT_TOKEN`,
`POSTGRES_PASSWORD` and `DATABASE_URL` (same password), plus each provider's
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

### API

The JSON API lives under `/api/v1`; `api/openapi.yaml` is the contract
(`make openapi-lint`). Inside Telegram send `Authorization: tma <initData>`;
on the web log in via `POST /api/v1/auth/telegram-login` and use the session
cookie plus the `X-CSRF-Token` header. Admin endpoints are under
`/api/v1/admin/*`.

### Web UI (SPA)

`web/` is a React + TypeScript app built with Vite and embedded into the Go
binary. It runs inside Telegram (Mini App: Telegram theme, back button) and in
a normal browser (own light/dark toggle). In a browser, `/login` signs in
with the Telegram Login Widget — it only works on the domain registered for the
bot with BotFather `/setdomain` (the quick-tunnel URL changes, so use a fixed
`WEBAPP_URL` for web login).

```sh
make web        # build into internal/webui/dist (Docker does this itself)
make web-dev    # dev server on http://localhost:5173, /api proxied to :8090
make web-check  # lint, typecheck, unit tests
cd web && npx pnpm@12.30.1 gen:api   # regenerate API types after editing api/openapi.yaml
```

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

### In Docker at home — `./run.sh docker`

`deploy/home/compose.yml`: Postgres, the bot and a Cloudflare tunnel (named on
your domain, or a quick tunnel), using this repo's `.env`. Containers restart
on crashes and come back with Docker after a reboot.

```sh
./run.sh docker up -d          # start (image from GHCR; add --build to build here)
./run.sh docker logs -f jarvis
./run.sh docker down
```

Step by step, incl. Cloudflare setup: [docs/deploy-home.md](docs/deploy-home.md).

### Production on a VPS

`deploy/vps/`: the GHCR image + Postgres + Caddy (automatic HTTPS) at
`https://trains.yurchenko.dev`, nightly backups (`backup.sh` / `restore.sh`,
systemd timer), deploys from GitHub Actions (`.github/workflows/release.yml`:
image on every merge to master, deploy after approval). Beginner guide:
[docs/deploy-vps.md](docs/deploy-vps.md); operations (deploy, roll back,
restore, rotate the token, breaker open, API changed):
[docs/runbook.md](docs/runbook.md).

Health: `GET /healthz` (process up) and `GET /readyz` (database, migrations,
leader, version) — point an uptime monitor at `/healthz`.

Postgres data lives in the `jarvis_pgdata` Docker volume locally (`make
db-up`, `./run.sh docker` share it). Only one copy of the bot may run per
token (Telegram allows a single `getUpdates` listener) — stop the local one
before starting it elsewhere.

### Turning providers off

List them in `DISABLED_PROVIDERS` (e.g. `DISABLED_PROVIDERS=nike`; the old
`DISABLED_PARSERS` still works). Nike's commands are also skipped when its
product env vars are missing. The bot needs at least one provider running.

### Accounts, admins, quotas

Users are identified by Telegram. The Mini App signs every request with
Telegram's initData; the web (from T08) logs in with the Telegram Login Widget
and gets a session cookie. `ADMIN_TELEGRAM_IDS` (comma-separated user ids)
makes those users admins. Each plan has a quota of active watches
(`quota.free.max_active_watches`, default 5, in `app_settings`).

Admins get an **Admin** tab (web and Mini App, `/admin`): a dashboard (users,
DAU, active watches, alerts today with week-over-week change; provider health
with a banner when a circuit breaker is open; alerts/day, poll success + p95
latency, most watched routes), user moderation (ban/unban, admin role —
confirmed and audited), watches with filters and bulk cancel, poll runs with
the top errors, a settings form for `app_settings` (changes apply within 30 s,
no restart), the audit log, and a broadcast to all users through the outbox.
Screenshots: [`docs/screenshots/t10/`](docs/screenshots/t10/).

To try it at size: `make db-up && make seed-dev` creates a separate local
`jarvis_dev` database with 10k fake users, watches, 48 h of poll runs and 30
days of alerts, then prints how long each admin query takes (budget 100 ms).
It only works against a local Postgres and never touches your real database;
point `DATABASE_URL` at `jarvis_dev` to browse it.

### Intervals, rate limits, heartbeat

These live in the `app_settings` table (changes apply within 30 s, no restart):
`gr.check_interval` (60s), `gr.max_rps` (0.5), `nike.check_interval` (10m),
`nike.max_rps` (0.2), `alert_repeat` (10m), `heartbeat_every` (6h; `"0s"` = off).
The old env vars `CHECK_INTERVAL`, `ALERT_REPEAT`, `HEARTBEAT_EVERY`,
`POLL_INTERVAL`, `NOTIFY_ON_START` are ignored (a warning is logged if set).

```sh
docker compose exec postgres psql -U jarvis -c "SELECT key, value FROM app_settings ORDER BY key"
docker compose exec postgres psql -U jarvis -c "UPDATE app_settings SET value='\"0s\"' WHERE key='heartbeat_every'"
```

## Telegram commands

- `/start` — welcome + "Open app" button
- `/help` — list providers and their commands
- `/lang [en|ru|ka]` — change language (no argument: buttons)
- `/status` — state of everything you watch
- Per provider (`nike`, `gr`):
  - `/<provider>_start` — subscribe and show current state
  - `/<provider>_stop` / `/<provider>_continue` — pause / resume alerts
  - `/<provider>_status` — current state
  - `/<provider>_check` — check right now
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
