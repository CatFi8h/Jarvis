# Run at home (Docker + Cloudflare Tunnel)

An always-on machine at home (mini PC, old laptop, NAS with Docker, Raspberry
Pi 4/5 — the image is multi-arch) runs the bot, Postgres and a Cloudflare
tunnel. No ports are opened on your router and you don't need a static IP:
cloudflared connects out to Cloudflare, which serves HTTPS for you.

```
Telegram / browser ──HTTPS──► Cloudflare ◄──outbound tunnel── cloudflared ──► jarvis :8090 ──► Postgres
```

Files: `deploy/home/compose.yml`, started with `./run.sh docker …` from a
checkout of this repo (it uses the repo's `.env`).

## Requirements

- Docker (Docker Desktop, Rancher Desktop, OrbStack, or Docker Engine on Linux).
- The machine stays on and awake (see [Sleep and power](#sleep-and-power)).
- A clone of the repo with `.env` filled in (`cp .env.example .env`): at least
  `TELEGRAM_BOT_TOKEN`, `POSTGRES_PASSWORD`, `ADMIN_TELEGRAM_IDS`.

**One copy of the bot per token**: don't run the VPS and the home stack (or
`./run.sh` and `./run.sh docker`) at the same time.

## Option 1 (recommended): named tunnel on your own domain

You get the stable `https://trains.yurchenko.dev`, so the Mini App **and** the
web login (Telegram Login Widget) work.

### 1. Move DNS for yurchenko.dev to Cloudflare (free)

The domain stays registered at GoDaddy; only its nameservers change.

1. <https://dash.cloudflare.com> → sign up → **Add a domain** → `yurchenko.dev`
   → **Free** plan.
2. Cloudflare scans the existing records. **Compare with GoDaddy's DNS page and
   add anything missing** (e-mail MX/TXT records, other subdomains) *before*
   switching — otherwise those stop working.
3. Cloudflare shows two nameservers (e.g. `ada.ns.cloudflare.com`,
   `bob.ns.cloudflare.com`). GoDaddy → **yurchenko.dev → DNS → Nameservers →
   Change → "I'll use my own nameservers"** → enter both → Save.
4. Wait until Cloudflare says the domain is **Active** (minutes to a few hours).

### 2. Create the tunnel

1. Cloudflare dashboard → **Zero Trust** (pick the free plan if asked) →
   **Networks → Tunnels → Create a tunnel** → **Cloudflared** → name `jarvis`.
2. On the "install connector" page, copy the **token** (the long string after
   `--token` in the shown command). Don't run that command — compose runs
   cloudflared for you.
3. **Public hostname**: subdomain `trains`, domain `yurchenko.dev`,
   service **HTTP** → URL `jarvis:8090`. Save.

### 3. Configure and start

In the repo's `.env` add:

```sh
DOMAIN=trains.yurchenko.dev
COMPOSE_PROFILES=named
TUNNEL_TOKEN=<token from step 2>
```

```sh
./run.sh docker pull          # image from GHCR (or: ./run.sh docker build)
./run.sh docker up -d
./run.sh docker ps
curl -s https://trains.yurchenko.dev/readyz
```

Then BotFather `/setdomain` → `trains.yurchenko.dev` (Login Widget). The bot
sets its menu button to `https://trains.yurchenko.dev` itself.

The rest of `.env` is the same as on the VPS — moving between home and VPS
only changes the tunnel lines (`COMPOSE_PROFILES`, `TUNNEL_TOKEN`) and DNS
(Cloudflare tunnel vs. A/AAAA records — with Cloudflare DNS, point `trains`
at the VPS with an A record, proxy off, instead of the tunnel hostname).

## Option 2: quick tunnel (no domain, no account)

A random `https://<words>.trycloudflare.com` URL that the bot discovers by
itself. The **Mini App works**; the **web login doesn't** (BotFather
`/setdomain` needs a fixed domain, and the URL changes on every tunnel
restart — the bot re-points the menu button automatically).

```sh
# .env
DOMAIN=
COMPOSE_PROFILES=quick
```

```sh
./run.sh docker up -d
./run.sh docker logs -f jarvis   # "tunnel: Mini App URL changed" with the URL, within ~30 s
```

Without Docker for the bot: `./run.sh` (bare binary + Postgres from
`make db-up` + a local `cloudflared` binary) does the same quick-tunnel setup.

## Everyday commands

```sh
./run.sh docker ps                     # status
./run.sh docker logs -f jarvis         # logs
./run.sh docker pull && ./run.sh docker up -d   # update to the latest image
./run.sh docker up -d --build          # build from this checkout instead
./run.sh docker down                   # stop (data stays in the pgdata volume)
```

Backups at home: `deploy/vps/backup.sh` works here too —
`COMPOSE_FILE=$PWD/deploy/home/compose.yml BACKUP_DIR=$HOME/jarvis-backups deploy/vps/backup.sh`
(add it to cron / launchd if you want it nightly).

## Sleep and power

The bot only polls while the machine is awake.

- **macOS**: System Settings → Energy (or Battery → Options): **Prevent
  automatic sleeping when the display is off**; "Start up automatically after a
  power failure". For laptops, keep it on power with the lid open, or run
  `caffeinate -s` in a terminal.
- **Windows**: Settings → System → Power → Sleep: **Never** (when plugged in).
- **Linux**: `sudo systemctl mask sleep.target suspend.target hibernate.target hybrid-sleep.target`.

## Auto-start on boot

The containers have `restart: unless-stopped`, so they come back whenever
Docker starts:

- Docker Desktop / Rancher Desktop / OrbStack: enable **Start at login** in
  their settings (and log in automatically, or use a Linux machine).
- Linux Docker Engine: `sudo systemctl enable docker` (already the default).

`./run.sh` (bare binary) doesn't start on boot by itself; the Docker stack is
the way to get that.
