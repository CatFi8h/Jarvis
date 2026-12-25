# T05 — Notification outbox, Telegram improvements, i18n, leader lock

## Goal
Reliable, rate-limited alerts with action buttons; the bot speaks EN/RU/KA;
only one instance runs the background parts.

## Context
- `internal/tg/tg.go`: `SendTo`, `Broadcast`, `SendWebAppButton`,
  `SetMenuButton`, long-poll `Listen` (only handles text commands).
- The temporary sender from T04.

## Scope
1. `internal/notify` sender (replaces the T04 temporary one):
   - Claims rows with `SELECT … FOR UPDATE SKIP LOCKED LIMIT 50` where
     `status='pending'`; global limiter of 25 msg/s and 1 msg/s per chat.
   - Telegram 429 → wait for `retry_after`; 5xx/network → retry with backoff
     (max 5 attempts, then `failed`); 403 blocked → `users.blocked_bot_at`, and
     the user's watches are paused.
   - Renders the message from `kind` + `payload` + user lang via `internal/i18n`.
2. `internal/tg`: `SendMessage` with inline keyboards and parse mode HTML
   (escaping helper), `AnswerCallbackQuery`, `EditMessageText`; `Listen`
   delivers messages and `callback_query` updates (with `from`).
3. Alert message: train, time, seat classes with counts, price. Buttons:
   `🎟 Book` (URL to gr.com.ge, reuse `Config.bookURL`), `⏹ Stop` (callback
   `stop:<watchID>`; verify the watch belongs to the caller; edit the message to
   "stopped"), `📱 Open app` (web_app button when the Mini App URL is known).
4. `internal/i18n`: a tiny catalog (Go maps or embedded JSON per lang) with
   `T(lang, key, args…)`; move every bot string (help, errors, alerts,
   heartbeat, status) into en/ru/ka. `/lang en|ru|ka` command + inline
   picker; default from Telegram `language_code`.
5. `/start`: creates the user, short welcome in their language, and the
   "Open app" button.
6. Leader lock (`internal/platform/db`): `pg_try_advisory_lock(<const>)` on a
   dedicated connection; only the leader runs bot listen, scheduler, sender
   and jobs; others retry every 10 s. Log leadership changes.
7. Bot command menu: `setMyCommands` per language on start.

## Acceptance criteria
- Sender tests with a fake Telegram server: rate limits respected, 429 retry
  honours `retry_after`, 403 marks the user and pauses watches.
- Two `jarvis` processes against one DB: only one long-polls (no 409 in logs);
  killing it → the other takes over within ~10 s.
- Manual: alert shows buttons; Stop cancels the watch and edits the message;
  `/lang ru` switches all bot texts.
- Every i18n key exists in all three languages (test).
