# AGENTS.md

Guidance for AI coding agents working on this repo. Human-facing docs live in
`README.md`; this file covers what you need to change code safely.

## What this is

`jarvis-bot` — one Go process, one Telegram bot token. A generic **watch
framework** (`internal/watch`) runs one scheduler over several **providers**
(`internal/providers/<name>`); each provider also has a command package
(`internal/<name>`) with namespaced chat commands (`/<provider>_<action>`). All
state is in Postgres: a chat is a `users` row (users.telegram_id = chat id), a
GR search or Nike subscription is a `watches` row, every poll is a `poll_runs`
row, seat changes go to `seat_snapshots`, and alerts are `notifications` rows
sent by the outbox sender (`internal/notify`) with rate limits and action
buttons. The bot speaks **en / ru / ka** (`internal/i18n`, per-user
`users.lang`). Only the instance holding a Postgres advisory lock runs the
Telegram listener, scheduler and sender; every instance serves the GR **Mini
App** (button UI) over HTTP.

Providers today:

| Provider | Provider pkg / commands pkg | Watches | Config |
|---|---|---|---|
| `nike` | `internal/providers/nike` / `internal/nike` | Nike availability API; params `{group_key, style_color, sizes[], marketplace, language}` | product for `/nike_start` from env (`GROUP_KEY`, `STYLE_COLOR`, `TARGET_SIZES`, `MARKETPLACE`, `LANGUAGE`). **Off by default** (`DISABLED_PROVIDERS=nike`) |
| `gr` | `internal/providers/gr` / `internal/gr` | gr.com.ge free seats, Tbilisi↔Batumi; params `{from,to,date,dep_time,train_no}`, target `from-to-date` | request/passenger env vars; chat prefs on `users.gr_*` |

Intervals and limits are `app_settings`, not env: `<provider>.check_interval`
(gr 60s, nike 10m), `<provider>.max_rps` (gr 0.5, nike 0.2), `alert_repeat`
(10m), `heartbeat_every` (6h; "0s" = off). Read through a 30 s cache.

## Stack

- Go **1.26** (`go.mod`: module `jarvis-bot`). Deps: `github.com/joho/godotenv`,
  `github.com/jackc/pgx/v5` (Postgres pool), `github.com/pressly/goose/v3`
  (migrations). sqlc v1.31.1 is a codegen tool only (v1.32 needs Go 1.27) (`make sqlc`, via `go run`).
- Postgres **17** (`postgres:17-alpine` in compose).
- Standard library for everything else: `net/http` (Go 1.22+ pattern routing,
  `r.PathValue`), `embed`, `log/slog`. No frameworks.
- Tooling: `Makefile`, golangci-lint v2 (`.golangci.yml`), GitHub Actions CI
  (`.github/workflows/ci.yml`: Postgres 17 service, `make vet test lint build`,
  `make sqlc-check`).
- Frontend: `web/` — Vite + React 19 + TypeScript (strict), React Router,
  TanStack Query, Tailwind v4 + shadcn/ui-style components, ECharts (lazy),
  i18next (en/ru/ka, lazy JSON), `@tma.js/sdk-react` (the renamed
  `@telegram-apps/sdk-react`), `openapi-fetch` with types generated from
  `api/openapi.yaml`. Vitest + Testing Library, ESLint (strict type-checked) +
  Prettier. pnpm 12 (`npx pnpm@12.30.1`; corepack can't run it). Built into
  `internal/webui/dist` and embedded in the binary.

## Layout

```
cmd/jarvis/main.go       entrypoint: load .env, then subcommand
                           serve (default): config.FromEnv() (warns about
                             obsolete env vars), log.Setup(), db.Open,
                             migrate up if MIGRATE_ON_START, bot.New(cfg, pool),
                             Run until SIGINT/SIGTERM, close pool
                           migrate up|down|status: config.MigrateFromEnv() (DB +
                             Log only, no token needed)
                           import-json [--subscribers F] [--searches F] [--dry-run]:
                             migrate up, then internal/importjson.Run
                           seed-dev [--users N] [--db NAME]: internal/devseed —
                             local server only, wipes + fills NAME (default
                             jarvis_dev, must end in _dev), times admin queries
                             (fails over 100 ms)
Makefile                 build (bin/jarvis) | test | vet | lint | run | docker |
                         sqlc | sqlc-check | db-up | seed-dev | migrate-status | openapi-lint
                         | web | web-check | web-dev
web/                     React SPA (see Stack): src/api (typed client, query
                         hooks, schema.d.ts = pnpm gen:api), src/lib/platform.ts
                         (Telegram init, theme → CSS vars, back button, haptics,
                         browser theme toggle), src/i18n (+ locales), src/app
                         (routes, layout: bottom tabs / desktop top nav),
                         src/components (ui kit: button, card, pill, skeleton,
                         toast, dialog; Calendar, Sparkline, Chart/EChart lazy
                         wrapper themed from CSS vars), src/features (search:
                         TrainCard, Explore heatmap; watches: WatchCard,
                         HistoryChart), src/pages (Search ?dir&date&view,
                         Watches, watch detail, Alerts, Settings, Login landing
                         + Telegram Login Widget, lazy admin chunk
                         pages/admin: Dashboard (KPI tiles w/w, provider
                         cards, breaker banner, 3 charts), Users (search,
                         drawer, ban/role behind confirm), Watches (filters,
                         bulk cancel), Poll runs (+ top errors), Settings
                         (typed form from /admin/settings defs), Audit,
                         Broadcast (preview → confirm); api.ts infinite
                         queries over keyset pages, ui.tsx table/drawer);
                         src/test/utils.tsx = mock fetch + render helper
api/openapi.yaml         OpenAPI 3.1 contract for /api/v1 — JSON-compatible YAML
                         (Go tests load it with encoding/json); redocly lints it
sqlc.yaml                sqlc config: queries/*.sql → internal/store/storedb
.golangci.yml            govet, staticcheck, errcheck, ineffassign, unused, gofmt
.github/workflows/ci.yml CI on push/PR
.github/workflows/release.yml after CI passes on master: multi-arch image →
                         ghcr.io/<owner>/jarvis:<sha> + :latest; deploy job
                         (environment production, approval) SSHes to the VPS,
                         pins JARVIS_TAG in /opt/jarvis/.env, pulls, up -d,
                         waits for /readyz with that version; manual run with
                         a tag = rollback. Secrets VPS_HOST/USER/SSH_KEY
                         (+ VPS_KNOWN_HOSTS), var PUBLIC_URL
run.sh                   local runner: build (version via ldflags) + cloudflared
                         quick tunnel + bot (fg | start | stop | restart |
                         status | logs), state in .run/; `run.sh docker …` =
                         docker compose -f deploy/home/compose.yml --env-file .env
Dockerfile               node + Go stages on $BUILDPLATFORM (Go cross-compiles
                         for TARGETOS/ARCH), VERSION/COMMIT build args →
                         buildinfo ldflags; alpine runtime, user 10001,
                         HEALTHCHECK wget /healthz, state in /data
docker-compose.yml       dev Postgres only (make db-up); project name "jarvis"
deploy/vps/              compose.yml (GHCR image, postgres, caddy 80/443),
                         Caddyfile ({$DOMAIN} → jarvis:8090), .env.example,
                         backup.sh (pg_dump -Fc, 14 daily + 8 weekly, rclone
                         sync to RCLONE_REMOTE), restore.sh, systemd timer
deploy/home/             compose.yml (jarvis, postgres, cloudflared; profiles
                         named = TUNNEL_TOKEN + DOMAIN, quick = discovered URL),
                         same "jarvis" project/volume as the dev compose
docs/deploy-vps.md, deploy-home.md, runbook.md   ops guides
data/                    legacy JSON state (subscribers.json, gr_searches.json) for
                         `jarvis import-json`; gitignored
internal/
  api/                   REST API v1 + the Mini App at /: server.go routes and
                         Deps; middleware.go request id, access log (no
                         headers/query), panic recovery, security headers (all:
                         nosniff, Referrer-Policy, HSTS, Permissions-Policy;
                         API/ops: no-store, DENY, CSP none; SPA: appCSP = self
                         + telegram.org script + oauth.telegram.org frame,
                         frame-ancestors web.telegram.org), 64 KB body limit, per-user
                         token buckets (20 req/s burst 40; check 1 per 5 s);
                         user.go me/meta (public; bot_username from getMe)/
                         trains (+ book_url)/watches CRUD (+ last_checked_at)/
                         check/history (+ alerts, last_polled_at)/
                         availability/notifications; admin.go stats (kpis
                         with week-earlier values, provider health from
                         poll_runs + scheduler, top targets)/users (+ their
                         notifications)/watches (status, provider, date,
                         user filters; bulk cancel)/poll-runs (+ target
                         filter)/poll-errors/settings (settingDefs: type,
                         default, bounds, last changed by)/audit (actor,
                         action prefix)/broadcast (kind system via outbox);
                         tests validate every response against openapi.yaml
                         (schema_test.go)
  api/ops.go             GET /healthz, GET /readyz (ReadyFunc: db ping, pending
                         migrations, leader, version, uptime; 503 if not
                         ready); OpsServer = ops-only server when the Mini App
                         is off; shared serve() with graceful shutdown
  auth/                  telegram.go VerifyInitData / VerifyLoginWidget (moved
                         from webapp; widget key = SHA-256(token), 24 h);
                         session.go Service: POST /api/v1/auth/telegram-webapp
                         | telegram-login | logout, GET /api/v1/me, GET
                         /api/v1/auth/telegram-login/callback (Login Widget
                         redirect mode — data-onauth needs eval, which the CSP
                         forbids; 303 to / or /login?error=<code>); Middleware
                         (tma header, else jarvis_session cookie; sliding 30 d;
                         CSRF double submit X-CSRF-Token == jarvis_csrf for
                         cookie mutations; banned → 403 account_banned),
                         Principal, RequireUser/RequireAdmin, WriteError
                         {"error":{"code","message"}}; quota.go Quotas
                         (quota.<plan>.max_active_watches, QuotaError)
  platform/config/       the ONLY place env is read: Config{Telegram, Providers,
                         WebApp, GR, Nike, Log, DB}, defaults, validation collecting
                         all errors; Load(lookup) for tests, FromEnv() for main,
                         LoadMigrate/MigrateFromEnv, TestDatabaseURL()
  platform/db/           pgx pool: Open (ping retry up to 30 s), SQL(pool) →
                         *sql.DB for goose (closing it leaves the pool open);
                         leader.go RunAsLeader: pg_try_advisory_lock on a
                         dedicated conn, followers retry every 10 s, ping
                         detects a lost lock
  store/
    migrate.go           MigrateUp / MigrateDown / MigrateDownTo / Status (goose
                         Provider API over the embedded FS)
    migrations/          goose SQL files, embedded (0001_init.sql = full Phase 1
                         schema + app_settings seed; 0002_chat_prefs.sql =
                         users.gr_subscribed/gr_muted/gr_heartbeat_off,
                         watches.warned_not_found; 0003 = nike settings;
                         0004 = watches.last_result_key/args,
                         notifications.next_attempt_at; 0005 = sessions
                         expiry index, quota.free.min_check_interval;
                         0006 = poll_runs (provider, target_key, started_at) index;
                         0007 = user_activity_days (DAU history) + admin
                         filter indexes)
    queries/             sqlc SQL (users, watches, polls, notifications, app_settings)
    users.go             Users repo: UpsertFromTelegram (lang only on insert),
                         Ensure, ByID, ByTelegramID, SetLang, TouchLastSeen,
                         MarkBlockedBot, Unblock (+ resume paused watches),
                         GR prefs + GRTargets, ImportLegacy, WithAdmins
                         (ADMIN_TELEGRAM_IDS → role admin on upsert), Ban /
                         Unban (audited)
    sessions.go          Sessions repo (SHA-256 token hash only), DeleteExpired
    audit.go             Audit repo: Log(actor, action, entity, data), Recent
    reads.go             API/admin read models (keyset pages, history, latest
                         seats for the heatmap, admin stats, settings, audit)
    watches.go           Watches repo (all user-scoped): Create, Get, ListActive*,
                         CountActiveByUser, Cancel, CancelAll, ExpireBefore,
                         UpdateResult, SetLastAlert, SetWarned, SetMuted, …;
                         Watch = row + owner TelegramID; ListSchedulable /
                         GetSchedulable (all owners, effective mute/heartbeat
                         flags incl. users.gr_*) for the scheduler only
    polls.go             Polls repo: poll_runs insert/count, latest snapshot per
                         (train, class), snapshot insert
    notifications.go     Notifications repo (Insert) + Outbox.Process: claims due
                         pending rows FOR UPDATE SKIP LOCKED in one tx and
                         applies Sent/Retry/Defer/Fail/Blocked outcomes
                         (Blocked = blocked_bot_at + pause watches + fail
                         the user's pending rows)
    settings.go          Settings repo: GetSetting[T], Set; 30 s read cache
    repo.go              ErrNotFound, DBTX (pool or tx)
    storedb/             sqlc-generated code — DO NOT EDIT, `make sqlc`
    storetest/           test helper: fresh schema per test in TEST_DATABASE_URL,
                         migrated, dropped on cleanup; skips if unset
  platform/buildinfo/    Version/Commit (ldflags -X), Started()
  platform/log/          slog setup (LOG_FORMAT text|json, LOG_LEVEL); For(name)
                         = default logger with component attr
  bot/bot.go             composition root: takes *config.Config + pool, builds tg
                         client + repos, enabled providers (DISABLED_PROVIDERS),
                         one watch.Scheduler, notify.Sender, command handlers
                         (bot.Commands: Name/Handle(lang,…)/StatusLine(lang,…));
                         Run: Mini App (or the ops-only server) on every
                         instance, lead() under the leader lock (sets the
                         leader flag for /readyz; command menus, menu button /
                         tunnel, scheduler, sender, jobs: expired sessions +
                         store.Retention daily, Listen); ready() for /readyz
  bot/commands.go        dispatch (upserts the sender in private chats, unblocks
                         returning users, picks reply language), /start
                         (welcome + Open app), /help, /status, /lang [en|ru|ka]
                         + picker, callbacks stop:<id> (owner-checked, cancels
                         + edits the alert) and lang:<code>, setMyCommands per
                         language
  bot/tunnel.go          discovers the quick-tunnel URL from cloudflared's
                         metrics /quicktunnel, re-checks every minute
  watch/
    provider.go          Provider interface (Name, ValidateParams, TargetKey,
                         Poll, Match), Observation/SeatItem/MatchResult,
                         optional Renderer (alert/warning/expired texts, Label),
                         Registry
    scheduler.go         Scheduler: Tick every 5 s — daily expiry (Tbilisi date),
                         load active watches, group by (provider, target_key),
                         poll each due target once (interval ±20 % jitter),
                         record poll_runs, diff → seat_snapshots, Match →
                         UpdateResult, alert/warning/heartbeat → notifications;
                         CheckNow(ids…) for commands/API (rate-limited, no
                         alerts); States() for /status
    limits.go            token bucket per provider (<provider>.max_rps, burst =
                         max(1, rate)), circuit breaker (5 failures → open 5 min,
                         half-open trial), per-target backoff (×2, cap 15 min)
    pgstore.go           Postgres Store adapter (+ notification Payload{msg,
                         link}) and SettingsFrom (app_settings)
  providers/gr/          gr.com.ge provider: request building (default POST /
                         API_URL / API_CURL_FILE overrides), ride parsing,
                         findRide/diagnose, Poll/Match/Renderer, schedule.go
                         (schedules/core), trains.go Trains() (timetable merged
                         with seats), stations/ParseDirection/RouteLabel;
                         testdata/ = real captured responses
  providers/nike/        Nike provider (discover availability API); testdata/
  notify/sender.go       outbox sender: 25 msg/s global, 1 msg/s per chat (not
                         ready → Defer), 429 → pause for retry_after, 5xx/net →
                         backoff (failed after 5), 403 → Blocked, other 4xx →
                         Fail; renders payload in users.lang (HTML), alert
                         buttons 🎟 Book (link) / ⏹ Stop (stop:<id>) / 📱 Open app
  i18n/                  catalogs locales/{en,ru,ka}.json, named {placeholders},
                         nested messages (Msg{Key,Args}, also after JSON round
                         trip), T / Render / RenderHTML (escapes args only);
                         test enforces identical keys + placeholders
  tg/tg.go               Bot API client: SendMessage (HTML, inline keyboard),
                         EditMessageText, AnswerCallbackQuery, SetMyCommands,
                         SetMenuButton, APIError{Code, RetryAfter}, Escape;
                         Listen → Update{Message | Callback{ID, From, ChatID,
                         MessageID, Data}}; APIBase for fake servers in tests
  store/retention.go     Retention.Run: batched deletes of poll_runs,
                         seat_snapshots, non-pending notifications older than
                         retention.*_days; store.Pending (goose HasPending)
  devseed/               `make seed-dev`: fake users/watches/poll runs/alerts in a
                         local *_dev database + admin query timings
  importjson/            one-time import of subscribers.json + gr_searches.json
                         (one tx, idempotent, dry-run = rollback)
  nike/nike.go           /nike_* commands (App) over the scheduler
  nike/storage.go        nike.Store interface + DBStore (subscription = watch row)
  gr/
    gr.go                /gr_* commands (App): search/list/cancel/check/trains/
                         prefs/status; checks go through Checker (= scheduler
                         CheckNow), trains through the provider
    storage.go           Search type, gr.Store interface (consumer-side, faked
                         in tests by memstore_test.go) and DBStore: Search ↔
                         watches row, chat prefs ↔ users.gr_*
    api.go               structured API used by internal/api (Directions,
                         TrainsFor, CreateSearch with typed errors, BookURL)
  webui/                 embeds web's build (dist/, only .gitkeep tracked); SPA
                         handler: files as-is (/assets/* immutable, 1 y), other
                         non-/api paths → index.html (no-cache); "not built" page
                         when dist is empty
```

## Key flows

- **Command dispatch** (`bot.dispatch`): global commands first (`start`, `help`,
  `app`, `trains`, `status`, `lang`); otherwise split `cmd` on the first `_` →
  `commands[name].Handle(lang, chatID, action, args)`. Empty reply = unknown command.
- **Languages**: every user-facing string is a key in `internal/i18n/locales/*.json`
  (en is the source; ru/ka must have the same keys and placeholders). Stored
  texts are messages, not strings: `watches.last_result_key/args` and
  notification payloads `{"msg":{"key","args"},"link","link_hint"}` are rendered
  per reader. `link` may contain `{lang}` (`watch.LocalizeLink` fills it; gr's
  shared poll result uses `grprov.LangTemplate`); `link_hint` ("N812 17:10")
  labels the Book button (`btn.book_train`).
  The Mini App API still answers in English (T09).
- **Leader**: `db.RunAsLeader` — only the lock holder long-polls Telegram, runs
  the scheduler and sender; a standby takes over within ~10 s when the leader's
  DB session ends.
- **Polling** (`watch.Scheduler`): one request per (provider, target) per
  interval no matter how many users watch it. A target is skipped while not
  due, while the provider's breaker is open, or when the rate limiter has no
  token (retried next tick). Bad params / disabled providers are skipped.
- **Alerts**: a watch alerts its owner when it becomes available, or when
  `alert_repeat` passed since `last_alert_at`, unless effectively muted (watch
  muted, or for gr the user's `gr_muted` / not `gr_subscribed`). "Train not
  found" warns once (`warned_not_found`). Expiry and heartbeats
  (`heartbeat_every`, one summary per user, skips heartbeat-off) are
  notifications too. Everything lands in `notifications` and `notify.Sender`
  sends it (see notify/sender.go for limits and error handling). The Stop
  button cancels the watch only if the presser owns it.
- **Persistence**: command packages depend on their own `Store` interface; production
  adapters (`gr.DBStore`, `nike.DBStore`) wrap the `internal/store` repos. Every
  call gets its own ≤10 s context; a storage error is logged and the user gets
  "⚠️ Storage problem". Cancel/expire set `watches.status`, rows are never deleted.
- **GR train listing** (`providers/gr.Trains`): schedules/core is source of
  truth, enriched with seats from ticket-search; either may fail alone.
- **Auth** (`internal/auth`): the Mini App sends `Authorization: tma <initData>`
  (HMAC with the bot token, max age 12 h) on every request — no cookie, no
  CSRF. The web logs in once (`/api/v1/auth/telegram-login` with Login Widget
  fields, or `telegram-webapp` with initData) and gets `jarvis_session`
  (HttpOnly, Secure, SameSite=Lax, 30-day sliding; only SHA-256 stored) +
  `jarvis_csrf`; cookie mutations must send `X-CSRF-Token`. The principal
  (user id, Telegram id, role, plan, lang) comes from the context — never trust
  a user id from the request. Login, logout, ban, unban and admin promotion are
  in `audit_log`. Expired sessions are deleted daily (leader job).
- **Quotas**: `quota.<plan>.max_active_watches` (free = 5) is checked when a
  watch is created (bot, Mini App, nike subscribe) over all providers →
  `auth.QuotaError` / "quota_exceeded". The old fixed 10-per-chat limit is gone.
- **Mini App only exists if** `WEBAPP_URL` or `WEBAPP_TUNNEL_METRICS` is set
  **and** gr is enabled. Fixed `WEBAPP_URL` wins; otherwise the URL is
  discovered from cloudflared (`--metrics` → `GET /quicktunnel`) and stays ""
  until found (`/app` then replies "still starting").

## Build / test / run

```sh
make vet test lint build   # what CI runs (plus make sqlc-check and make openapi-lint)
go test ./...          # tests in internal/gr, webapp, platform/*, store (DB tests
                       # run only with TEST_DATABASE_URL set, else skipped)
make sqlc              # regenerate internal/store/storedb after editing queries/migrations
make web               # build the SPA into internal/webui/dist (then go build embeds it)
make web-check         # SPA lint + typecheck + tests + API types up to date (CI)
make web-dev           # Vite on :5173, proxying /api to :8090
go run ./cmd/jarvis migrate status   # also: up | down
cp .env.example .env   # then fill TELEGRAM_BOT_TOKEN, POSTGRES_PASSWORD, DATABASE_URL
make db-up             # Postgres only, from docker-compose.yml (needed by run.sh / go run)
./run.sh               # local: bot + tunnel, foreground (start/stop for background)
./run.sh docker up -d  # full stack in Docker (deploy/home), this .env
make docker            # local image with VERSION/COMMIT
go run ./cmd/jarvis    # bare bot, no tunnel (Mini App only if WEBAPP_URL set)
```

The bot needs `TELEGRAM_BOT_TOKEN`, `DATABASE_URL` (reachable Postgres) and at
least one enabled provider; nike commands are skipped with a warning when its
product env vars are missing. Mini App needs a
public HTTPS URL — `run.sh` / compose provide one via cloudflared automatically.

Only one `getUpdates` listener per token can run — don't start a second bot
instance against the same token while one is running (Telegram returns 409).

## Config (env, see `.env.example`)

- Shared: `TELEGRAM_BOT_TOKEN` (required), `TELEGRAM_CHAT_ID` (optional bootstrap
  subscriber), `ADMIN_TELEGRAM_IDS` (comma-separated user ids → admin role), `DISABLED_PROVIDERS` (comma-separated; legacy `DISABLED_PARSERS`
  still accepted),
  `WEBAPP_URL`, `WEBAPP_TUNNEL_METRICS`, `WEBAPP_ADDR` (default `:8090`),
  `LOG_FORMAT` (`text`|`json`), `LOG_LEVEL` (`debug`|`info`|`warn`|`error`).
- DB: `DATABASE_URL` (required), `DB_MAX_CONNS` (default 10), `MIGRATE_ON_START`
  (default true), `POSTGRES_PASSWORD` / `POSTGRES_PORT` (compose only),
  `TEST_DATABASE_URL` (DB tests).
- Nike: `GROUP_KEY`, `STYLE_COLOR`, `TARGET_SIZES`, `MARKETPLACE`, `LANGUAGE`.
- GR: `ROUTE_TYPE`, `PASSENGERS`, `CHILD_PASSENGERS`,
  `DISABLED_PASSENGERS`, optional request overrides `API_CURL_FILE` > `API_URL`/`API_METHOD`/`API_BODY`/
  `API_HEADERS_JSON`.

All env is read in `internal/platform/config` — nowhere else calls
`os.Getenv`. Empty value = unset for most vars (run.sh relies on exporting
`WEBAPP_URL=""`); GR string vars honour set-but-empty (e.g. `API_CURL_FILE=`).
Invalid values fail startup with all problems listed; a provider named in
`DISABLED_PROVIDERS` isn't validated; missing Nike product vars only skip the
nike commands. `CHECK_INTERVAL`, `ALERT_REPEAT`, `HEARTBEAT_EVERY`,
`POLL_INTERVAL`, `NOTIFY_ON_START` are obsolete (app_settings now): if set,
startup logs a warning and ignores them.

When adding an env var: add a field to the right section in
`internal/platform/config`, a default/validation in `Load`, a test case, an
entry in `.env.example` with a comment, and README if user-facing.

## Conventions

- New source = a provider in `internal/providers/<name>` implementing
  `watch.Provider` (+ `watch.Renderer` for its texts) with fixture tests, plus a
  commands package `internal/<name>` implementing `bot.Commands`; register both
  in `bot.New` and seed `<name>.check_interval` / `<name>.max_rps` in a
  migration. Commands are `/<name>_<action>`; update `bot.helpText` and
  README's command list when adding commands.
- Providers never poll on their own and never send Telegram messages; the
  scheduler polls, `notifications` carries messages. Keep in-memory shared
  state behind mutexes.
- Persisted state is Postgres only. Keep `watches.params` JSON keys stable
  (existing rows depend on them). Define the persistence interface in the
  consuming package and fake it in tests; DB tests cover the adapter.
- Logging via `log/slog` with attributes, never `fmt.Sprintf` into the
  message; get a logger with `platformlog.For("<component>")`. Never log tokens,
  initData or session ids. User-facing text is emoji-led and short, and always
  goes through `i18n` (add the key to en, ru and ka).
- Comments explain *why* (package docs at top of each file are thorough — keep
  that style). Stdlib-first; don't add dependencies without a reason.
- Tests are table/fixture style against real captured responses in
  `testdata/`; add a fixture rather than hitting live APIs in tests.
- DB: schema changes = a new `internal/store/migrations/NNNN_name.sql` (goose,
  with Up and Down); never edit a merged one. SQL goes in
  `internal/store/queries/*.sql`, then `make sqlc` and commit `storedb/` (CI
  fails on a stale diff). DB tests use `storetest.New(t)`. Enums are
  `text` + `CHECK`; ids `bigint generated always as identity`; times `timestamptz`.
- Dates are `YYYY-MM-DD` strings (compared lexically), times `HH:MM`; GR uses
  Tbilisi local time. GR dates are limited to the online sales window,
  today .. today+19 (`grprov.SalesWindowDays`, `LastSaleDate`; `gr.App.DateRange`
  and `parseDate`). Direction tokens: `tb` = Tbilisi→Batumi, `bt` = Batumi→Tbilisi.
  Station codes: ticket-search `56014`/`57151`, schedules/core `98`/`309`.

## Do not commit

- `.env` (gitignored; holds the real bot token).
- `data/`, `.run/`, `subscribers.json`, `gr_searches.json` — legacy state with
  real chat ids and local run files (all gitignored).

## Roadmap

Target architecture: `docs/architecture.md`. Phase 2 (buying tickets) research and the
proposed tasks T13–T18: `docs/purchase-research.md` (draft; nothing built). Work is split into ordered tasks
in `docs/tasks/` (start with `00-engineer-brief.md`). If you are implementing
one, follow its task file; this AGENTS.md describes the code **as it is now**
and must be updated as tasks land.

## Known gaps / current state (as of 2026-12-26)

- Admin: provider breaker state comes from the scheduler, which only runs on
  the leader; a follower serving the API shows breakers "closed" (the
  poll_runs-based last OK / error rate are right everywhere). Active watches
  have no week-earlier value (no history of watch states). DAU counts from
  T10 on (user_activity_days is filled on every upsert / touch).
- Station/train names from gr.com.ge and the watch label ("#12 Tbilisi→Batumi
  …") are not translated; ka/ru catalogs were written by the engineer, not a
  native speaker.
- The Login Widget needs BotFather
  `/setdomain` for the serving domain. `GET /api/v1/meta` is public (the
  signed-out landing needs `bot_username`). Charts/dates use `Intl`; desktop
  Chrome has no Georgian locale data, so dates fall back to English there.
- Search ids are global watch ids (renumbered by the import).
- No tests for the `nike` commands package.
- Nike is still configured process-wide via env (one product for all chats);
  roadmap is per-chat `/nike_watch` like GR.
- Mini App covers GR only. Quick-tunnel URL changes on every tunnel restart
  (handled automatically). `run.sh` doesn't auto-start after reboot; the
  Docker stacks do (`restart: unless-stopped`).
- Production (T11): the VPS, DNS, BotFather `/setdomain`, GitHub environment
  + secrets and GHCR package visibility are set up by hand per
  docs/deploy-vps.md; the repo only carries the files and workflows. The GHCR
  package is private until made public (or the VPS logs in).
