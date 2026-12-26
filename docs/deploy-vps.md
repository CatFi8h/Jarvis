# Deploy on a VPS (Hetzner) — step by step

This puts the bot, its database and HTTPS on one small server, reachable at
`https://trains.yurchenko.dev`. No prior server experience needed; follow the
steps in order. Commands in `code blocks` are typed on your computer (`you$`)
or on the server (`root#` / `deploy$`).

What you end up with:

```
Internet ──443──► Caddy (HTTPS, Let's Encrypt) ──► jarvis :8090 ──► Postgres
                                                     │
                                                     └──► Telegram Bot API, gr.com.ge
```

Everything runs in Docker from `/opt/jarvis` (files from `deploy/vps/`). New
versions are built by GitHub Actions and deployed with one approval click.

## Costs

| Item | Price (approx., check the provider's site) |
|---|---|
| Hetzner Cloud CX22 (2 vCPU, 4 GB RAM, 40 GB disk) + IPv4 | ≈ €4.5 / month |
| Off-site backups: Hetzner Storage Box BX11 (1 TB) **or** Backblaze B2 | ≈ €3.8 / month, or B2 ≈ $0 for the first 10 GB (dumps are a few MB) |
| Domain `yurchenko.dev` | already owned (GoDaddy) |
| Certificates (Let's Encrypt), GitHub Actions, GHCR | free |

If Hetzner renamed the plan, pick the smallest **shared x86** (or Arm, the
image is multi-arch) server with ≥ 2 GB RAM.

## 1. Hetzner account and server

1. Sign up at <https://accounts.hetzner.com/signUp> and verify your identity
   (they may ask for an ID or a small prepayment).
2. On your computer, make an SSH key if you don't have one:
   ```sh
   you$ ls ~/.ssh/id_ed25519.pub || ssh-keygen -t ed25519 -C "jarvis-vps"
   you$ cat ~/.ssh/id_ed25519.pub        # copy this line
   ```
3. Cloud Console → **New project** "jarvis" → **Add server**:
   - Location: Falkenstein / Nuremberg / Helsinki (any; closest to Georgia is fine).
   - Image: **Ubuntu 24.04**.
   - Type: **Shared vCPU → x86 → CX22**.
   - Networking: IPv4 + IPv6 on.
   - SSH keys: **Add SSH key** → paste the line from step 2.
   - Name: `jarvis`. **Create & buy now**.
4. Note the server's **IPv4** (e.g. `203.0.113.10`) and **IPv6** (e.g.
   `2a01:4f8:…::1`).
5. **Firewalls → Create firewall** "jarvis": inbound rules TCP 22, TCP 80,
   TCP 443, UDP 443 (HTTP/3), from any IPv4/IPv6. Apply it to the server.

## 2. Secure the server

```sh
you$ ssh root@203.0.113.10
root# apt update && apt -y full-upgrade
root# apt -y install ufw fail2ban unattended-upgrades
root# dpkg-reconfigure -plow unattended-upgrades      # answer "Yes"

# A normal user for logins and deploys (has your key, can sudo and use docker)
root# adduser --disabled-password --gecos "" deploy
root# usermod -aG sudo deploy
root# install -d -m 700 -o deploy -g deploy /home/deploy/.ssh
root# cp ~/.ssh/authorized_keys /home/deploy/.ssh/ && chown deploy:deploy /home/deploy/.ssh/authorized_keys
root# echo 'deploy ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/deploy && chmod 440 /etc/sudoers.d/deploy

# Host firewall (in addition to Hetzner's)
root# ufw allow OpenSSH && ufw allow 80/tcp && ufw allow 443/tcp && ufw allow 443/udp
root# ufw --force enable

# Keys only: no password logins, no root login
root# sed -i -E 's/^#?PasswordAuthentication .*/PasswordAuthentication no/; s/^#?PermitRootLogin .*/PermitRootLogin no/' /etc/ssh/sshd_config
root# systemctl restart ssh
root# systemctl enable --now fail2ban
```

Open a **second** terminal and check `ssh deploy@203.0.113.10` works before
closing the root session.

## 3. Install Docker

```sh
deploy$ curl -fsSL https://get.docker.com | sudo sh
deploy$ sudo usermod -aG docker deploy && exit      # log in again for the group
you$    ssh deploy@203.0.113.10
deploy$ docker run --rm hello-world
```

Docker publishes ports past `ufw` — that's fine here: only Caddy publishes
ports (80/443), Postgres and the app are internal.

## 4. DNS at GoDaddy

GoDaddy → **My Products → yurchenko.dev → DNS → Manage DNS → Add new record**:

| Type | Name | Value | TTL |
|---|---|---|---|
| A | `trains` | your IPv4, e.g. `203.0.113.10` | 600 seconds |
| AAAA | `trains` | your IPv6, e.g. `2a01:4f8:…::1` | 600 seconds |

Check from your computer (may take a few minutes):

```sh
you$ dig +short trains.yurchenko.dev A
you$ dig +short trains.yurchenko.dev AAAA
```

Both must show the server's addresses **before** step 6, or Caddy can't get a
certificate (it retries, but Let's Encrypt rate-limits repeated failures).

## 5. Files and configuration

```sh
deploy$ sudo install -d -o deploy -g deploy /opt/jarvis /var/backups/jarvis
deploy$ cd /opt/jarvis
deploy$ for f in compose.yml Caddyfile .env.example backup.sh restore.sh \
          systemd/jarvis-backup.service systemd/jarvis-backup.timer; do
          curl -fsSLO --create-dirs --output-dir "$(dirname "$f")" \
            "https://raw.githubusercontent.com/CatFi8h/Jarvis/master/deploy/vps/$f"; done
deploy$ chmod +x backup.sh restore.sh
deploy$ cp .env.example .env && chmod 600 .env
deploy$ nano .env
```

(Or copy the folder from a checkout: `you$ scp -r deploy/vps/. deploy@203.0.113.10:/opt/jarvis/`.)

In `.env` set at least:

- `TELEGRAM_BOT_TOKEN` — from @BotFather.
- `ADMIN_TELEGRAM_IDS` — your Telegram user id (ask @userinfobot).
- `POSTGRES_PASSWORD` — run `openssl rand -hex 24` and paste the output.
- `DOMAIN=trains.yurchenko.dev`.

**Only one copy of the bot may run per token.** Stop the home/laptop bot
(`./run.sh stop` or `./run.sh docker down`) before step 6, or Telegram
answers 409 Conflict and one of them gets no messages.

### The image

GitHub Actions pushes `ghcr.io/catfi8h/jarvis` on every merge to `master`
(see `.github/workflows/release.yml`). A new GHCR package is **private**:
either make it public (GitHub → your profile → **Packages → jarvis → Package
settings → Change visibility → Public**; the image holds no secrets), or log
the server in with a token that has `read:packages`:

```sh
deploy$ echo <TOKEN> | docker login ghcr.io -u <github-user> --password-stdin
```

## 6. Start

```sh
deploy$ cd /opt/jarvis
deploy$ docker compose pull
deploy$ docker compose up -d
deploy$ docker compose ps                    # all "Up", jarvis "(healthy)"
deploy$ docker compose logs -f caddy jarvis  # Ctrl-C to stop following
```

Check from your computer:

```sh
you$ curl -s https://trains.yurchenko.dev/readyz
{"ok":true,"db":"ok","migrations":"ok","leader":true,"version":"…",…}
you$ curl -sI https://trains.yurchenko.dev/ | grep -iE 'strict-transport|content-security'
```

## 7. BotFather

In Telegram, @BotFather:

1. `/setdomain` → pick the bot → `trains.yurchenko.dev`. (The web Login
   Widget only works on this domain.)
2. The menu button is set by the bot itself from `WEBAPP_URL`
   (`https://$DOMAIN`), so `/setmenubutton` isn't needed. To set it by hand
   anyway: `/setmenubutton` → the bot → `https://trains.yurchenko.dev` → "Open".

## 8. Verify

- Telegram: send `/start` to the bot → "Open app" opens the Mini App; search a
  date, **Watch** a train.
- Browser: <https://trains.yurchenko.dev/login> → **Log in with Telegram** →
  you land on Search; the **Admin** tab is there for your id.
- Alerts: Admin → Settings shows `gr.check_interval`; when seats appear you get
  a message (or use Watches → **Check now**).
- Admin → Dashboard shows the version and uptime at the bottom.

## 9. Backups

Nightly `pg_dump` at 03:30 Tbilisi time, 14 daily + 8 weekly kept in
`/var/backups/jarvis`, optionally mirrored off-site:

```sh
deploy$ cd /opt/jarvis && sudo ./backup.sh        # try once by hand
deploy$ sudo cp systemd/jarvis-backup.* /etc/systemd/system/
deploy$ sudo systemctl daemon-reload && sudo systemctl enable --now jarvis-backup.timer
deploy$ systemctl list-timers jarvis-backup.timer
```

Off-site copy (recommended): configure an rclone remote once, then set
`RCLONE_REMOTE` in `.env`:

```sh
deploy$ sudo docker run --rm -it -v /root/.config/rclone:/config/rclone rclone/rclone:1 config
#   Hetzner Storage Box: type "sftp", host uXXXXX.your-storagebox.de, port 23, user uXXXXX
#   Backblaze B2: type "b2", account + application key
deploy$ echo 'RCLONE_REMOTE=storagebox:jarvis' >> .env    # or b2:my-bucket/jarvis
deploy$ sudo ./backup.sh
```

Restore: see [runbook.md](runbook.md#restore-a-backup).

## 10. Automatic deploys (GitHub Actions)

1. On the server, a key just for deploys:
   ```sh
   deploy$ ssh-keygen -t ed25519 -N "" -f ~/.ssh/gh_deploy -C github-deploy
   deploy$ cat ~/.ssh/gh_deploy.pub >> ~/.ssh/authorized_keys
   deploy$ cat ~/.ssh/gh_deploy           # private key → GitHub secret below
   deploy$ ssh-keyscan localhost | sed "s/^localhost/203.0.113.10/"   # → VPS_KNOWN_HOSTS
   ```
2. GitHub → repo → **Settings → Environments → New environment** `production`
   → **Required reviewers**: yourself.
3. **Settings → Secrets and variables → Actions**:
   - Secrets: `VPS_HOST` = `203.0.113.10`, `VPS_USER` = `deploy`,
     `VPS_SSH_KEY` = the private key, `VPS_KNOWN_HOSTS` = the keyscan line.
   - Variable (optional): `PUBLIC_URL` = `https://trains.yurchenko.dev`.

From now on: merge to `master` → CI → **Release** builds the image → the
deploy job waits for your approval → it pins the new tag in `.env`, pulls,
restarts and waits for `/readyz` to report that version. Roll back: Actions →
Release → **Run workflow** with an older sha (see the runbook).

## 11. Uptime monitoring (free)

<https://uptimerobot.com> → **New monitor** → HTTP(s) →
`https://trains.yurchenko.dev/healthz`, every 5 minutes, alert by e-mail or
Telegram. Add a second keyword monitor on `/readyz` with keyword `"ok":true`
to catch database problems.

## Moving data from the home machine

On the home machine (Postgres from `make db-up` / `deploy/home`):

```sh
home$ docker compose exec -T postgres pg_dump -U jarvis -d jarvis -Fc --no-owner > jarvis-home.dump
home$ ./run.sh stop   # or ./run.sh docker down — one bot per token
home$ scp jarvis-home.dump deploy@203.0.113.10:/opt/jarvis/
```

On the VPS (replaces the VPS database):

```sh
deploy$ cd /opt/jarvis && ./restore.sh jarvis-home.dump
```

`restore.sh` stops the app, recreates the database, restores, starts the app
and waits for `/readyz`. The schema is migrated forward automatically if the
home copy was older.
