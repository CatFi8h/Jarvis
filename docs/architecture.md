# Jarvis platform — architecture

Status: **target architecture for Phase 1** (decided 2026-12-25). The current
code (see `AGENTS.md`) is the starting point; `docs/tasks/` turns it into this,
step by step.

## Goals

- Public product (anyone can join via the Telegram bot), designed so paid tiers
  can be added later without schema rewrites.
- Watch gr.com.ge (Tbilisi ↔ Batumi trains) for free seats and alert users fast.
- One UI codebase serving both the **Telegram Mini App** and a **web app** at
  `https://trains.yurchenko.dev`, in **English, Russian, Georgian**, with charts.
- Postgres as the single source of truth; admin panel for operating the service.
- Two deploy targets: **Hetzner VPS** (primary) and **home machine** (secondary).
- Phase 2 (later, separate): buying tickets on gr.com.ge. Phase 1 must not block
  it (keep provider code isolated, keep a box where headless browsers can run).

Non-goals for Phase 1: payments/billing, horizontal scaling, mobile native apps,
ticket purchase.

## Shape: modular monolith, one binary

```mermaid
flowchart LR
  subgraph Clients
    TG[Telegram app<br/>chat + Mini App]
    WEB[Browser<br/>trains.yurchenko.dev]
  end
  subgraph Edge
    CADDY[Caddy - VPS<br/>or cloudflared - home]
  end
  subgraph jarvis[jarvis binary]
    HTTP[HTTP server<br/>/api/v1 + embedded SPA]
    BOT[Bot<br/>long-poll getUpdates]
    SCHED[Watch scheduler]
    PROV[Providers<br/>gr, nike]
    OUT[Notification sender]
    JOBS[Jobs<br/>expiry, retention]
  end
  PG[(Postgres 17)]
  GR[gr.com.ge APIs]
  TGAPI[Telegram Bot API]

  TG -- Mini App HTTPS --> CADDY
  WEB --> CADDY --> HTTP
  BOT <--> TGAPI
  OUT --> TGAPI
  SCHED --> PROV --> GR
  HTTP & BOT & SCHED & OUT & JOBS --> PG
```

Why a monolith: one deploy unit, one process to monitor, costs one small VPS.
Package boundaries (below) keep it splittable later if ever needed.

**Single active instance.** Telegram allows one `getUpdates` consumer per token,
and the scheduler must not double-poll or double-alert. On start the process
takes a Postgres **advisory lock** (`pg_try_advisory_lock`); only the holder
runs bot/scheduler/sender/jobs. A second instance serves HTTP only, or waits.
This makes blue/green restarts safe.

## Package layout (target)

```
cmd/jarvis/            main: subcommands `serve` (default), `migrate`, `import-json`
internal/platform/     config (env → typed struct), log (slog), db (pgx pool), leader lock
internal/store/        sqlc-generated queries + repository wrappers; migrations/ (goose, embedded)
internal/watch/        Provider interface, Scheduler, evaluation → notifications
internal/providers/gr/ gr.com.ge client: request building, ride parsing, schedules (ported from internal/gr)
internal/providers/nike/
internal/notify/       outbox sender, Telegram rate limiting, message rendering
internal/bot/          command + callback handling, per-user language
internal/tg/           Telegram Bot API client (+ callback_query, inline keyboards, editMessage)
internal/auth/         initData + Login Widget verification, sessions, CSRF, roles, quotas
internal/api/          /api/v1 handlers (user + admin), OpenAPI in api/openapi.yaml
internal/i18n/         bot message catalogs en/ru/ka
internal/webui/        go:embed of web/dist
web/                   React SPA (Vite)
deploy/vps/, deploy/home/
```

## Watch framework

```go
type Provider interface {
    Name() string                                     // "gr", "nike"
    ValidateParams(raw json.RawMessage) (Params, error)
    TargetKey(p Params) string                        // dedup key, gr: "56014-57151-2027-01-15"
    Poll(ctx context.Context, targetKey string) (Observation, error)
    Match(p Params, o Observation) MatchResult        // available? what to say?
}
```

- The **scheduler** loads active watches, groups them by `(provider, target_key)`,
  and polls each unique target once per interval. Load on gr.com.ge therefore
  grows with *unique route+date pairs*, not with users.
- Politeness: global token bucket per provider (setting `gr.max_rps`, default
  0.5 req/s), ±20 % jitter, exponential backoff on errors/429/5xx, circuit
  breaker that pauses a provider after N consecutive failures (admin-visible).
- Each poll writes a `poll_runs` row; the observation is diffed against the last
  snapshot and only **changes** are written to `seat_snapshots`.
- Matching watches produce rows in `notifications` (outbox); repeat alerts are
  throttled per watch (`alert_repeat` setting) exactly like `ALERT_REPEAT` today.
- Watches auto-expire after their date (Tbilisi time), as `ExpireBefore` does today.

## Notifications

Outbox table → sender loop: picks `pending` rows (`FOR UPDATE SKIP LOCKED`),
sends via Telegram with limits ≈ 25 msg/s global and 1 msg/s per chat, retries
with backoff, marks `sent`/`failed`. 403 "bot was blocked" → mark user inactive.
Alert messages carry inline buttons: **Book** (URL to gr.com.ge) and **Stop**
(callback → cancels the watch).

## Identity, auth, roles, plans

- Identity = Telegram user id. `users` row is created on `/start`, on first Mini
  App open, or on first web login.
- **Mini App**: `Authorization: tma <initData>`, HMAC verified (existing
  `internal/webapp/auth.go` logic). Max age 12 h.
- **Web**: Telegram Login Widget on `trains.yurchenko.dev` (BotFather
  `/setdomain`), hash verified server-side → session.
- Sessions: random 32-byte token in an `HttpOnly; Secure; SameSite=Lax` cookie;
  only its SHA-256 is stored. 30-day sliding expiry. Cookie-authenticated
  mutations require a CSRF header (double-submit token).
- Roles: `user`, `admin`. Admins bootstrapped from `ADMIN_TELEGRAM_IDS`.
- Plans: `free` today (column `users.plan`), quotas in `app_settings`
  (`quota.free.max_active_watches` = 5, etc.). Billing plugs in later by
  changing `plan`.

## Data model

```mermaid
erDiagram
  users ||--o{ sessions : has
  users ||--o{ watches : owns
  users ||--o{ notifications : receives
  watches ||--o{ notifications : triggers
  users {
    bigint id PK
    bigint telegram_id UK
    text username
    text first_name
    text lang "en|ru|ka"
    text role "user|admin"
    text plan "free"
    timestamptz banned_at
    timestamptz blocked_bot_at
    timestamptz created_at
    timestamptz last_seen_at
  }
  sessions {
    bytea token_hash PK
    bigint user_id FK
    timestamptz expires_at
    text user_agent
  }
  watches {
    bigint id PK
    bigint user_id FK
    text provider
    jsonb params
    text target_key
    text status "active|paused|expired|cancelled"
    bool muted
    bool heartbeat_off
    timestamptz last_alert_at
    text last_result
    bool available
    date expires_on
    timestamptz created_at
  }
  poll_runs {
    bigint id PK
    text provider
    text target_key
    timestamptz started_at
    int duration_ms
    int http_status
    bool ok
    text error
  }
  seat_snapshots {
    bigint id PK
    text provider
    text target_key
    text train_no
    text dep_time
    text seat_class
    int free_seats
    numeric price
    timestamptz observed_at
  }
  notifications {
    bigint id PK
    bigint user_id FK
    bigint watch_id FK
    text kind "alert|heartbeat|system"
    jsonb payload
    text status "pending|sent|failed"
    int attempts
    timestamptz sent_at
  }
  app_settings {
    text key PK
    jsonb value
  }
  audit_log {
    bigint id PK
    bigint actor_user_id
    text action
    text entity
    jsonb data
    timestamptz at
  }
```

Indexes: `watches(status, provider, target_key)`, `watches(user_id)`,
`seat_snapshots(target_key, observed_at)`, `poll_runs(provider, started_at)`,
`notifications(status, id)`. Retention job: `poll_runs` 30 days,
`seat_snapshots` 180 days, `notifications` 90 days (all configurable).

## API

REST JSON under `/api/v1`, described in `api/openapi.yaml`; the SPA uses a
client generated with `openapi-typescript`. Errors: `{"error":{"code","message"}}`.
User endpoints: `me`, `meta`, `trains`, `watches` (CRUD, `check`, `history`),
`notifications`, `settings`. Admin endpoints under `/api/v1/admin/*`. Per-user
rate limit (token bucket in memory, fine for one instance).

## Frontend

`web/`: React 19 + TypeScript + Vite, React Router, TanStack Query, Tailwind +
shadcn/ui, Apache ECharts, i18next (en/ru/ka), `@telegram-apps/sdk-react`.

- One SPA. When opened inside Telegram it uses initData auth, Telegram theme
  colors, the back button and safe areas; in a browser it shows a landing page
  and the Telegram Login Widget.
- Built into `web/dist`, embedded into the Go binary (`internal/webui`), served
  with SPA fallback to `index.html`, long cache for hashed assets.
- Charts: seat availability timeline per class (line/step), availability
  heatmap (date × train), admin poll success rate/latency, KPI tiles.

## Deployment

```mermaid
flowchart TB
  subgraph A[Option A - Hetzner VPS, primary]
    DNS1[GoDaddy DNS<br/>A trains → VPS IP] --> C[Caddy :443<br/>auto Let's Encrypt]
    C --> J1[jarvis :8090]
    J1 --> P1[(postgres)]
    BK[nightly pg_dump → offsite]
  end
  subgraph B[Option B - home machine]
    CF[Cloudflare named tunnel<br/>trains.yurchenko.dev] --> J2[jarvis :8090]
    J2 --> P2[(postgres)]
    QT[fallback: quick tunnel<br/>random URL, Mini App only]
  end
```

- **A, VPS (recommended):** Hetzner CX22 (x86) or CAX11 (ARM), ~€4–6/month,
  Ubuntu LTS, Docker Compose: `jarvis`, `postgres`, `caddy`. GoDaddy DNS: `A
  trains → <VPS IP>`. CI builds a multi-arch image to GHCR; deploy =
  `docker compose pull && docker compose up -d` over SSH. Nightly `pg_dump` to a
  Hetzner Storage Box or Backblaze B2, with a documented restore test.
- **B, home:** Docker Compose: `jarvis`, `postgres`, `cloudflared`. For a stable
  `trains.yurchenko.dev` move the domain's **nameservers** from GoDaddy to
  Cloudflare (free plan; registration stays at GoDaddy), then create a named
  tunnel. Without that, it falls back to today's quick-tunnel URL discovery
  (`internal/bot/tunnel.go`), which supports only the Mini App (the web login
  widget needs a fixed domain).
- Only **one** of A/B may run the bot at a time (same token). The leader lock
  protects against a mistake within one DB, not across two databases.

## Phase 2 preview: buying tickets

gr.com.ge has no public API. Expect a logged-in web flow: seat selection →
passenger data → order hold → card payment with 3-D Secure. 3DS usually needs
the cardholder, so the realistic target is **assisted checkout**: on alert we
pre-select or hold the seat and hand the user a deep link / Mini App screen to
pay, rather than fully unattended purchase. Research (HAR capture, ToS review)
is task T12; the implementation will be designed after that.
