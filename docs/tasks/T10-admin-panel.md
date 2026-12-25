# T10 — Admin panel

## Goal
Operate the public service from the browser (and the Mini App for admins):
health at a glance, user moderation, settings without redeploys.

## Scope (`/admin/*`, lazy chunk, RequireAdmin on the API)
1. **Dashboard**: KPI tiles (total users, new 7 d, DAU, active watches,
   alerts today) with week-over-week deltas; charts: alerts/day (30 d bars),
   poll success rate + p95 latency (48 h line, dual axis), active watches by
   route/date (top 10 bar); provider status cards (breaker state, last OK
   poll, error rate) with a red banner when a breaker is open.
2. **Users**: searchable/paginated table (telegram id, username, lang, plan,
   role, watches, created, last seen, blocked-bot flag). Row drawer: their
   watches and notifications; actions ban/unban, role, plan (confirm dialog,
   audited).
3. **Watches**: filters (status, provider, date, user), bulk cancel (audited).
4. **Poll runs**: recent runs table with filters + error grouping (top error
   messages last 24 h).
5. **Settings**: form for the known `app_settings` keys with types and
   validation (durations, numbers), showing current value, default and who
   changed it last.
6. **Audit log**: table, filter by actor/action.
7. Optional broadcast: send a system message to all/filtered users through
   the outbox (kind `system`), with a preview + confirm. Rate limited by the
   sender.

## Acceptance criteria
- A non-admin can't see the admin nav, and `/api/v1/admin/*` returns 403 (test).
- Changing `gr.check_interval` in Settings takes effect without a restart
  (within the settings cache TTL).
- Every mutation shows in Audit with its actor.
- Tables stay usable with 10k users (server-side pagination, query < 100 ms on
  seeded data — add `make seed-dev` that inserts fake users/watches/runs into a
  dev DB).
