# T06 — Auth, sessions, roles, quotas

## Goal
One auth layer for the Mini App and the web, with server sessions, admin role
and plan-based quotas. It's the base for API v1 (T07).

## Context
- `internal/webapp/auth.go` `validateInitData` (HMAC with the bot token, max age
  12 h) + tests in `auth_test.go`: reuse them as they are.

## Scope
1. `internal/auth`:
   - `VerifyInitData` (moved from webapp) → Telegram user.
   - `VerifyLoginWidget(fields, botToken)`: Telegram Login Widget check (key =
     SHA-256(bot token), HMAC-SHA-256 of the sorted data-check-string,
     `auth_date` at most 24 h old).
   - Sessions: `POST /api/v1/auth/telegram-webapp` (body: initData) and
     `POST /api/v1/auth/telegram-login` (widget fields) → upsert user →
     create a session (random 32 bytes, SHA-256 stored, 30-day sliding
     expiry) → `Set-Cookie: jarvis_session=…; HttpOnly; Secure;
     SameSite=Lax; Path=/`. `POST /api/v1/auth/logout`.
   - The Mini App may also keep sending `Authorization: tma <initData>` on each
     request (no cookie needed inside Telegram): the middleware accepts either
     a valid tma header or a valid session cookie.
   - CSRF: for cookie-authenticated non-GET requests, require an
     `X-CSRF-Token` header equal to the `jarvis_csrf` cookie (double submit).
     tma-header requests are exempt.
   - Middleware puts `auth.Principal{UserID, TelegramID, Role, Plan, Lang}` in
     the context; `RequireUser`, `RequireAdmin`. Banned users → 403
     `account_banned`.
2. Admin bootstrap: `ADMIN_TELEGRAM_IDS` (comma list) → role `admin` on upsert.
3. Quotas (`internal/auth` or `internal/watch`): `quota.<plan>.max_active_watches`
   checked on watch create (API and bot) → error `quota_exceeded` with the
   limit in the message; `quota.<plan>.min_check_interval` reserved for later.
4. Session cleanup job (expired sessions are deleted daily).
5. Audit: login, logout and ban/unban write to `audit_log`.

## Acceptance criteria
- Unit tests: login widget hash (valid / tampered / expired), initData (existing
  tests moved), CSRF accept/reject, banned user rejected, quota exceeded.
- Session token never appears in logs or DB in plain text.
- Manual: the Mini App still works (tma header); the web login sets the cookie
  and `/api/v1/me` returns the user.
