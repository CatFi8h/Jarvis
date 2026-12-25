# T02 — Postgres foundation: connection, migrations, sqlc, schema

## Goal
Postgres becomes part of the stack: it's in compose, the binary migrates it on
start, and typed queries exist. Nothing reads from it yet (that's T03).

## Scope
1. `docker-compose.yml`: add a `postgres:17-alpine` service with a named volume,
   a healthcheck, and credentials from `.env` (`POSTGRES_PASSWORD`). The bot
   depends on it being healthy. Local dev: `docker compose up -d postgres`.
2. Config: `DATABASE_URL` (required from now on) and `DB_MAX_CONNS` (default 10).
3. `internal/platform/db`: a pgx/v5 pool, ping with retry on start (up to 30 s),
   closed on shutdown.
4. Migrations with goose, embedded (`internal/store/migrations/*.sql`):
   - run automatically on `serve` start (`MIGRATE_ON_START=true` by default)
   - also available as `jarvis migrate up|down|status`.
5. `0001_init.sql`: every table, constraint and index in the
   `docs/architecture.md` data model: `users`, `sessions`, `watches`,
   `poll_runs`, `seat_snapshots`, `notifications`, `app_settings`,
   `audit_log`. Use `CHECK` constraints for enums
   (status/role/plan/lang/kind), `bigint generated always as identity` ids, and
   `created_at default now()`. Seed `app_settings` defaults:
   `gr.check_interval` = "60s", `gr.max_rps` = 0.5, `alert_repeat` = "10m",
   `heartbeat_every` = "6h", `quota.free.max_active_watches` = 5,
   `retention.poll_runs_days` = 30, `retention.seat_snapshots_days` = 180,
   `retention.notifications_days` = 90.
6. sqlc: `sqlc.yaml` (engine postgresql, pgx/v5, `emit_json_tags`), with queries
   in `internal/store/queries/`. Add basic queries for users and app_settings
   now; T03 adds the rest. Generated code is committed; `make sqlc` regenerates
   it, and CI checks there's no diff.
7. CI: a Postgres 17 service, `TEST_DATABASE_URL` set; `make test` runs DB tests.
8. Test helper `internal/store/storetest`: creates a fresh schema per test
   (`CREATE SCHEMA test_<rand>` + `search_path`), migrates, drops it afterwards.

## Out of scope
Using the DB from bot/gr (T03).

## Acceptance criteria
- `docker compose up -d` from scratch: postgres healthy, bot starts and migrates.
- `jarvis migrate status` lists 0001 as applied.
- DB tests: migrate up → insert/select a user → settings defaults present →
  migrate down to zero works.
- README/AGENTS: how to run Postgres locally and run DB tests.
