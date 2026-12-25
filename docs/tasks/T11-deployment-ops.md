# T11 — Deployment (VPS + home), CI/CD, backups, ops hardening

## Goal
Run in production at `https://trains.yurchenko.dev`, primarily on a Hetzner
VPS, with a documented home-machine option. Repeatable deploys, backups,
health checks.

## Context
- `docker-compose.yml`, `Dockerfile`, `run.sh`, `internal/bot/tunnel.go`
  (quick-tunnel URL discovery) exist today. DNS for `yurchenko.dev` is at
  GoDaddy.

## Scope
1. **App ops**: `GET /healthz` (process up), `GET /readyz` (DB ping + migrations
   applied + leader state in the body); retention job using the
   `retention.*` settings; graceful shutdown; security headers (CSP allowing
   `telegram.org` scripts/frames for the Login Widget and the Mini App SDK,
   HSTS, `X-Content-Type-Options`, `Referrer-Policy`), with frame-ancestors
   allowing Telegram web clients.
2. **Image**: multi-stage (node → go → distroless or alpine), non-root user,
   multi-arch (`linux/amd64`, `linux/arm64`), version injected via ldflags and
   shown in `/readyz` + admin.
3. **CI/CD** `.github/workflows/release.yml`: on push to `master` (after CI
   passes) build + push `ghcr.io/<owner>/jarvis:<sha>` and `:latest`; a manual
   `deploy` job (environment `production`, needs approval) SSHes to the VPS and
   runs `docker compose pull && docker compose up -d`, then checks `/readyz`.
   Secrets: `VPS_HOST`, `VPS_USER`, `VPS_SSH_KEY`.
4. **`deploy/vps/`**: `compose.yml` (jarvis from GHCR, postgres with a volume,
   caddy with volumes for certs), `Caddyfile` (`trains.yurchenko.dev {
   reverse_proxy jarvis:8090; encode zstd gzip }`), `.env.example`,
   `backup.sh` (nightly `pg_dump -Fc` → rclone/restic to Hetzner Storage Box
   or Backblaze B2, keeps 14 daily + 8 weekly), systemd timer or cron, and a
   `restore.sh`.
5. **`deploy/home/`**: `compose.yml` (jarvis, postgres, cloudflared). Mode 1
   named tunnel (token in `.env`, `TUNNEL_TOKEN`), mode 2 quick tunnel
   (current behaviour via `WEBAPP_TUNNEL_METRICS`). Update `run.sh` to use
   this compose or the bare binary + local postgres.
6. **Docs**:
   - `docs/deploy-vps.md`, step by step for a beginner: create a Hetzner
     account → CX22 Ubuntu 24.04 with an SSH key → firewall (22, 80, 443) →
     `ufw`, unattended-upgrades, fail2ban, disable password SSH → install
     Docker → GoDaddy DNS: add an `A` record `trains` → VPS IPv4 (and `AAAA`
     for IPv6), TTL 600 → copy `deploy/vps` + `.env` → `docker compose up -d`
     → BotFather: `/setdomain` → `trains.yurchenko.dev` (Login Widget),
     `/setmenubutton` or `WEBAPP_URL=https://trains.yurchenko.dev` → verify.
     Migrating data from home: `pg_dump` / `pg_restore` commands. Cost table.
   - `docs/deploy-home.md`: requirements (Docker, always-on machine). Option
     1 (recommended): move `yurchenko.dev` nameservers from GoDaddy to
     Cloudflare (free plan; recreate existing DNS records first; registration
     stays at GoDaddy), create a named tunnel in Zero Trust → public hostname
     `trains.yurchenko.dev` → `http://jarvis:8090`, put the token in `.env`.
     Option 2: quick tunnel (random URL, Mini App only, no web login). Sleep
     and power settings, auto-start on boot.
   - `docs/runbook.md`: deploy, roll back to the previous image tag, restore a
     backup, rotate the bot token, what to do when a breaker is open or
     gr.com.ge changes its API, "only one instance per bot token" warning.
7. Uptime: document a free external monitor (e.g. UptimeRobot) on `/healthz`;
   the admin dashboard shows the app version and uptime.

## Acceptance criteria
- Fresh VPS following `docs/deploy-vps.md` word for word reaches a working
  `https://trains.yurchenko.dev` (Mini App + web login + alerts).
- Home deploy with a named tunnel works with the same `.env` (except
  tunnel vars); quick-tunnel fallback still works.
- Backup → restore into an empty DB → app starts with the data (tested and
  written down).
- `curl -I` shows the security headers; Telegram Login Widget and Mini App
  still load (CSP not too strict).
