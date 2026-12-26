# Runbook

Operations for the production deployment (`/opt/jarvis` on the VPS, see
[deploy-vps.md](deploy-vps.md)). Home setups: the same commands with
`./run.sh docker …` instead of `docker compose …`.

> **Only one instance per bot token.** Telegram allows one `getUpdates`
> listener per token; a second one gets `409 Conflict` and the two steal
> messages from each other. Before starting the bot somewhere else (laptop,
> home, a test VPS), stop it here: `docker compose stop jarvis`.
> (Several replicas against the *same* database are safe — a Postgres lock
> keeps all but one on standby — but there's no reason to run them.)

## Health

```sh
curl -s https://trains.yurchenko.dev/healthz    # "ok" = process up
curl -s https://trains.yurchenko.dev/readyz     # {"ok":true,"db":"ok","migrations":"ok","leader":true,"version":"<sha>",…}
docker compose ps                               # jarvis "(healthy)"
docker compose logs --since 1h jarvis           # JSON logs (LOG_FORMAT=json)
```

`/readyz` 503 means the database is unreachable (`"db":"error"`) or the
schema is behind (`"migrations":"pending"` — the app migrates on start, so
this usually means a failed migration: read the logs). The admin dashboard
footer shows the running version and uptime.

## Deploy

Normal path: merge to `master` → CI → **Release** workflow builds
`ghcr.io/catfi8h/jarvis:<sha>` → approve the **deploy** job (environment
`production`) → it sets `JARVIS_TAG=<sha>` in `.env`, pulls, restarts and
waits for `/readyz` to report that version.

By hand on the VPS:

```sh
cd /opt/jarvis
sed -i 's/^JARVIS_TAG=.*/JARVIS_TAG=<sha>/' .env    # or "latest"
docker compose pull jarvis && docker compose up -d
curl -s http://127.0.0.1:8090/readyz 2>/dev/null || docker compose exec jarvis wget -qO- http://127.0.0.1:8090/readyz
```

## Roll back

Images are tagged by commit sha, so any earlier build can be started again:

1. Find the previous good sha: GitHub → Actions → Release runs, or
   `git log --oneline master`, or `grep JARVIS_TAG /opt/jarvis/.env` before
   changing it.
2. GitHub → Actions → **Release → Run workflow** → `tag` = that sha
   (approval required), **or** on the VPS:
   ```sh
   sed -i 's/^JARVIS_TAG=.*/JARVIS_TAG=<previous sha>/' .env
   docker compose pull jarvis && docker compose up -d
   ```

Migrations only go forward on start; an older binary runs fine on a newer
schema as long as the new migration only added things (the rule for this repo:
add columns/tables, never drop or rename in the same release). If a release
must be undone *including* its migration: stop the app, `docker compose run
--rm jarvis migrate down` (one step per run), then start the older image.

## Restore a backup

Dumps: `/var/backups/jarvis/daily/jarvis-YYYY-MM-DD.dump` (14 days) and
`weekly/jarvis-YYYY-Www.dump` (8 weeks); off-site copies in `RCLONE_REMOTE`.

```sh
cd /opt/jarvis
ls -lt /var/backups/jarvis/daily | head
./restore.sh /var/backups/jarvis/daily/jarvis-2027-01-15.dump
```

It asks for confirmation, stops the app, drops and recreates the database,
restores the dump, starts the app and waits for `/readyz`. From off-site:

```sh
sudo docker run --rm -v /root/.config/rclone:/config/rclone -v /tmp/r:/data rclone/rclone:1 \
  copy storagebox:jarvis/daily/jarvis-2027-01-15.dump /data
./restore.sh /tmp/r/jarvis-2027-01-15.dump
```

**Tested** (T11, 2026-12-26) on a local copy of `deploy/vps` with the
release image:

```
before: 250 users, 250 watches, 250 notifications, 1 audit, schema v7
backup: …/backups/daily/jarvis-2026-12-26.dump ( 32K)
--- destroy the stack and its volumes (fresh, empty database)
empty: 0 users, 0 watches, 0 notifications, 0 audit, schema v7
restore: backups/daily/jarvis-2026-12-26.dump → jarvis
restore: app is ready
after: 250 users, 250 watches, 250 notifications, 1 audit, schema v7
{"ok":true,"db":"ok","migrations":"ok","leader":true,"version":"t11-local",…}
```

Rotation was checked with 19 dumps of different ages → 14 daily and 8 weekly
kept. Repeat a restore drill every few months: restore the newest dump into a
scratch database (`DB_NAME=jarvis_restore_check NO_APP=1 ./restore.sh --yes
FILE`, then `docker compose exec postgres psql -U jarvis -d
jarvis_restore_check -c 'select count(*) from users'`, then drop it).

## Rotate the bot token

When the token leaked (or as hygiene):

1. @BotFather → `/revoke` → pick the bot → copy the new token. The old one
   stops working immediately — the bot is down until step 3.
2. `nano /opt/jarvis/.env` → `TELEGRAM_BOT_TOKEN=<new>`.
3. `docker compose up -d jarvis` (recreates the container with the new env).
4. Check `/readyz`, send `/start`.

Side effects: Mini App `initData` and Login Widget signatures are keyed on the
token, so open Mini Apps must be reopened; web sessions (cookies) stay valid.
If the token was in the GitHub secrets or a home `.env`, update those too.

## A circuit breaker is open

The dashboard shows a red banner; `/readyz` stays OK. The scheduler stopped
polling that provider after 5 consecutive failures and retries by itself after
5 minutes (half-open), so short outages heal on their own.

1. Admin → **Poll runs → Top errors** (or `docker compose logs jarvis | grep
   poll`) shows the failure: HTTP 5xx/timeouts (their side), 429 (too fast),
   403 (blocked), decode errors (API changed).
2. 429 / 403: lower `gr.max_rps` and raise `gr.check_interval` in Admin →
   Settings (applies within 30 s). Check that the VPS IP isn't blocked:
   `docker compose exec jarvis wget -S -O- https://gr.com.ge/ 2>&1 | head`.
3. 5xx / timeouts for a long time: nothing to fix here; users get alerts again
   when it recovers. Optionally broadcast a notice (Admin → Broadcast).

## gr.com.ge changed its API

Symptoms: every poll fails with a decode/parse error, or polls succeed but no
trains are found ("train not found" warnings).

1. In a browser, open gr.com.ge, search the route, and in DevTools → Network
   find the ticket-search / schedules request; **Copy as cURL**.
2. Quick fix without a release: save it as `/opt/jarvis/data/request.curl`
   and set `API_CURL_FILE=/data/request.curl` in `.env`, then `docker compose
   up -d jarvis` (request overrides: `API_CURL_FILE` > `API_URL` /
   `API_METHOD` / `API_BODY` / `API_HEADERS_JSON`).
3. If the response format changed: save the new response as a fixture in
   `internal/providers/gr/testdata/`, update the parser and its tests, release.

## Disk, logs, database

- Logs: Docker rotates them (10 MB × 5 per container).
- Old rows: the daily retention job deletes poll runs (30 d), seat snapshots
  (180 d) and sent notifications (90 d) — `retention.*` in Admin → Settings.
- `df -h /` and `docker system df`; `docker image prune` after many deploys
  (the deploy job prunes dangling images).
- Database shell: `docker compose exec postgres psql -U jarvis`.

## Certificates

Caddy renews automatically; certificates live in the `caddy_data` volume —
don't delete it (Let's Encrypt rate-limits new certificates). If HTTPS breaks:
`docker compose logs caddy`, check DNS still points at the server and ports
80/443 are open.
