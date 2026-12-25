# T03 — Repositories + JSON import; drop file persistence

## Goal
Every piece of persistent state goes through Postgres. Users and watches
replace `subs.Registry` (`subscribers.json`) and the `gr.store`
(`gr_searches.json`). Existing users' data is migrated once.

## Context
- `internal/subs/registry.go`: chat → parser → Prefs{subscribed, muted,
  heartbeat_off}. Used through `reg.Targets(parser, wantAlert)`, `Get`,
  `Subscribe`, `Mute`, `SetHeartbeat`, `Count`.
- `internal/gr/store.go`: the `Search` list with `Add`, `Remove`, `RemoveAll`,
  `ExpireBefore`, `Snapshot`, `ForChat`, `CountForChat`, `Update`.
  `LastResult`/`Available` are runtime-only today.

## Scope
1. sqlc queries + a thin repository layer in `internal/store`:
   - `Users`: `UpsertFromTelegram(tgID, username, firstName, lang)`, `ByID`,
     `ByTelegramID`, `SetLang`, `TouchLastSeen`, `MarkBlockedBot`.
   - `Watches`: `Create`, `ListActiveByUser`, `CountActiveByUser`,
     `ListActive(provider)`, `Get(userID, id)` (always scoped to the user),
     `Cancel(userID, id)`, `CancelAll(userID, provider)`,
     `ExpireBefore(date)`, `UpdateResult(id, lastResult, available)`,
     `SetLastAlert`, `SetMuted`, `SetHeartbeatOff`.
   - `Settings`: `Get[T](key)`, `Set(key, v)`, cached in memory for 30 s.
2. Define interfaces in the consuming packages (`gr` needs a `WatchStore`, etc.)
   so tests can use fakes.
3. Rewire `internal/gr` and `internal/bot` to the repos. A gr `Search` maps to a
   `watches` row: `provider='gr'`,
   `params={"from":"56014","to":"57151","date":"2027-01-15","dep_time":"07:45","train_no":"803"}`,
   `target_key="56014-57151-2027-01-15"`, `expires_on=date`. Per-chat
   mute/heartbeat moves to `watches` (muted / heartbeat_off) plus the user.
   Persist `last_result`/`available` (needed by the UI later).
4. `jarvis import-json --subscribers data/subscribers.json --searches
   data/gr_searches.json`: idempotent (skips existing rows), with a dry-run
   flag, printing a summary. Chat ids become `users.telegram_id`.
5. Delete `internal/subs` and `internal/gr/store.go`. Remove `SUBSCRIBERS_FILE`
   and `GR_SEARCHES_FILE` from config, `.env.example`, Dockerfile and compose.
6. Telegram user info: on every command, upsert the user (username, first name,
   `language_code` → lang if en/ru/ka, else en). `internal/tg` must expose
   `from` in the update callback.

## Out of scope
The generic scheduler (T04) — keep the existing gr poll loop, just reading
from repos.

## Acceptance criteria
- After `import-json` against a copy of real `data/`, `/gr_list` shows the same
  searches as before, and alerts still reach the right chat.
- Restarting the bot keeps all searches and settings.
- Repo tests (DB) cover user scoping: user A can't Get/Cancel user B's watch.
- Existing gr tests still pass (adapted to fakes where they used `store`).
