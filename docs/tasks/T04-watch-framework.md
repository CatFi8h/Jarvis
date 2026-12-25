# T04 — Generic watch framework + port gr and nike

## Goal
Replace each parser's own poll loop with one scheduler and a `Provider`
interface. Polling is deduplicated across users, polite to gr.com.ge, and every
poll and seat change is recorded for charts and admin.

## Context
- `internal/parser/parser.go`: the `Parser` interface (Name/Run/Handle/StatusLine).
- `internal/gr/gr.go`: `buildRequest`, `applyOverrides`, `parseCurl`, `fetch`,
  `parseRides`, `findRide`, `seatInfo`, `diagnose`, `evaluate`, `checkAll`
  (already groups by `routeKey`), `maybeAlert`, `heartbeat`, and the `Run` loop.
- `internal/gr/schedule.go` + `api.go` `mergedTrains`: the timetable merged
  with seats (schedules/core is the source of truth).
- `internal/nike/nike.go`: a process-wide env-configured monitor.

## Scope
1. `internal/watch`:
   ```go
   type Provider interface {
       Name() string
       ValidateParams(raw json.RawMessage) (Params, error)
       TargetKey(p Params) string
       Poll(ctx context.Context, targetKey string) (Observation, error)
       Match(p Params, o Observation) MatchResult // Available bool, Summary string, Details any
   }
   type Observation struct { At time.Time; Items []SeatItem; Raw any } // SeatItem{TrainNo, DepTime, Class, Free, Price}
   ```
   - Registry of providers; disabled ones come from `DISABLED_PARSERS`
     (rename the env var to `DISABLED_PROVIDERS` but still accept the old name).
   - `Scheduler.Run(ctx)`: every tick, load active watches, group by
     (provider, target_key), and poll each unique target whose interval has
     elapsed. Per-provider token bucket (`<provider>.max_rps`), ±20 % jitter,
     exponential backoff per target (cap 15 min), and a provider circuit breaker
     (5 consecutive failures → open for 5 min, logged + exposed as state).
   - After each poll: insert `poll_runs`; diff the observation against the
     latest snapshot per (target, train, class) and insert only changed rows
     into `seat_snapshots`; evaluate each watch → `UpdateResult`; when it
     becomes available or `alert_repeat` has passed → insert a `notifications`
     row (kind `alert`). The heartbeat (`heartbeat_every`) also becomes
     notification rows (kind `heartbeat`), respecting `heartbeat_off`/muted.
   - `CheckNow(ctx, watchID)` for the API/bot "check" action (skips the
     schedule but still takes a token from the rate limiter).
   - Daily expiry job: `ExpireBefore(today in Asia/Tbilisi)`.
2. `internal/providers/gr`: move the request/parse code out of `internal/gr`
   unchanged where possible; implement Provider. Keep `Trains(ctx, from, to,
   date)` (the `mergedTrains` logic) as a provider method used by the API.
   Move `testdata/` along; all existing tests keep passing.
3. `internal/providers/nike`: params `{group_key, style_color, sizes[],
   marketplace, language}`; target key = group+style; Match on requested sizes.
   Still disabled by default.
4. Bot commands keep working: `/gr_search`, `/gr_list`, `/gr_cancel`,
   `/gr_check`, `/gr_trains`, `/status` now call the watch service. Since
   alert sending moves to the outbox (T05), add a **temporary** direct
   sender in this task: a minimal loop that sends pending notifications so
   alerts don't stop between T04 and T05.

## Out of scope
Rate-limited outbox sender, inline buttons, i18n (T05).

## Acceptance criteria
- With 3 users watching the same route+date, gr.com.ge gets exactly one request
  per interval (unit test with a fake provider + fake clock, and a log check).
- Provider failing 5 times → breaker opens; recovers after the cooldown (test).
- `seat_snapshots` gets a row only when free seats change (test with fixtures).
- Manual: create a watch from Telegram on a train with seats → alert arrives;
  `poll_runs` fills up.
- `internal/parser` and the old per-parser `Run` loops are removed.
