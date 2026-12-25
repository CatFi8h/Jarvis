# T07 — REST API v1 + OpenAPI

## Goal
The full, documented JSON API the SPA (T08–T10) is built on. It replaces the
old `/api/*` routes in `internal/webapp/server.go`.

## Context
- Current handlers: `internal/webapp/server.go`; view models in
  `internal/gr/api.go` (`Direction`, `TrainInfo`, `SeatClassInfo`,
  `SearchView`, `DateRange`). Reuse their shapes where sensible.

## Scope
1. `api/openapi.yaml` (OpenAPI 3.1) is the contract; write it first, then the
   handlers. Error shape: `{"error":{"code":"quota_exceeded","message":"…"}}`.
   Pagination: `?limit=&cursor=` → `{"items":[…],"next_cursor":…}`.
2. User endpoints (RequireUser):
   - `GET /api/v1/me`, `PATCH /api/v1/me` (lang, heartbeat prefs)
   - `GET /api/v1/meta` (directions, date range, providers enabled, Mini App URL)
   - `GET /api/v1/trains?dir=tb&date=2027-01-15` (gr `Trains`, marks watched)
   - `GET/POST /api/v1/watches`, `GET/PATCH/DELETE /api/v1/watches/{id}`
     (PATCH: muted, paused), `POST /api/v1/watches/{id}/check`
   - `GET /api/v1/watches/{id}/history?from=&to=`: seat_snapshots series
     grouped by class, ready for charting
   - `GET /api/v1/availability?dir=tb&from=…&to=…`: date × train matrix of
     latest known free seats (for the heatmap)
   - `GET /api/v1/notifications`
3. Admin endpoints (RequireAdmin) under `/api/v1/admin`:
   - `GET stats` (users total/new 7d/DAU, active watches by provider,
     alerts/day 30d, poll success rate + p50/p95 latency per hour 48h,
     breaker state)
   - `GET users?q=` + `PATCH users/{id}` (role, plan, banned) → audit
   - `GET watches?status=&provider=&user_id=`
   - `GET poll-runs?provider=&ok=`
   - `GET/PUT settings` (validated keys only) → audit
   - `GET audit`
4. Middleware: request id, slog access log (no auth headers), panic recovery,
   per-user token-bucket rate limit (20 req/s burst 40; `check` endpoint
   1 req/5 s), JSON body limit of 64 KB, security headers.
5. Serve the old vanilla Mini App from the new routes until T08 replaces it:
   update `internal/webapp/static/app.js` to call `/api/v1` (small change) so
   nothing breaks in between, then delete `internal/webapp/server.go`.
6. `make openapi-lint` (e.g. redocly via npx) in CI.

## Acceptance criteria
- httptest handler tests for each endpoint: happy path, authz (another user's
  watch → 404), validation errors, admin endpoints → 403 for a normal user.
- OpenAPI lints clean, and responses in tests are validated against the schema
  (kin-openapi in tests only is acceptable, or a checked-in golden JSON).
- The Mini App keeps working end-to-end on the new API.
