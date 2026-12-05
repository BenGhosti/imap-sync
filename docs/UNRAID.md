# Unraid deployment

> **v0.1.0 is a pre-release.** It contains first-run setup, login, TOTP, sessions
> and the UI shell. IMAP account management and the sync engine are **not
> implemented yet**. Deploy it to test authentication and the container, not as
> a working mail archive.

## Requirements

- Unraid 6.12 or newer with Docker enabled.
- Docker Compose v2. Unraid does not ship it by default; install the
  **Compose Manager** plugin or run it from an SSH shell.
- SSH access is recommended.
- A free host port. Unraid often uses `8080` already; `8090` is a safe example.
- `appdata` should live on the cache pool (the normal Unraid appdata location).

## Keep source and data separate

Use two directories:

| Purpose | Example |
|---|---|
| Source checkout | `/mnt/user/appdata/imap-sync-src` |
| Persistent data | `/mnt/user/appdata/imap-sync` |

Do not place the source checkout inside the data directory. `docker compose`
sends the source directory as the build context; keeping `imapsync.db`,
`secrets.key` and the Maildir out of it avoids a large and unnecessary context.

## Install

```bash
mkdir -p /mnt/user/appdata/imap-sync-src
cd /mnt/user/appdata/imap-sync-src
git clone https://github.com/BenGhosti/imap-sync.git .
cp .env.example .env
nano .env
```

Adjust `.env`:

```dotenv
APPDATA_DIR=/mnt/user/appdata/imap-sync
APP_PORT=8090
PUID=99
PGID=100
UMASK=002
TZ=Europe/Berlin
TRUST_PROXY=0
SYNC_CONCURRENCY=2
```

Build and start:

```bash
docker compose up -d --build
docker compose ps
docker compose logs -f imap-sync
```

Open:

```
http://<unraid-ip>:8090
```

On the first visit the app redirects to `/setup`:

1. create the admin account,
2. scan the TOTP QR code with an authenticator app,
3. store the recovery codes offline.

## Port conflicts

If `8090` is also taken, pick another free port and change `APP_PORT` in
`.env`. Only the host port changes; the container always listens on `8080`.

```bash
netstat -tulpn | grep -E ':(8080|8090)'
```

## Reverse proxy and TLS

The container speaks plain HTTP and is intended for the LAN or a VPN.

If you put a TLS reverse proxy (SWAG, Nginx Proxy Manager, Traefik) in front:

- proxy to `http://<unraid-ip>:8090`,
- set `TRUST_PROXY=1` in `.env`,
- restart: `docker compose up -d`,
- no WebSocket support is required.

With `TRUST_PROXY=1`, session cookies are marked `Secure` when the proxy sends
`X-Forwarded-Proto: https`.

Do not expose the container directly to the internet.

## Update

```bash
cd /mnt/user/appdata/imap-sync-src
git pull
docker compose up -d --build
```

The database is migrated automatically on start. Back up `appdata` before
major updates.

## Logs and health

```bash
docker compose logs -f imap-sync
curl -s http://127.0.0.1:8090/healthz
docker inspect --format '{{.State.Health.Status}}' imap-sync
```

The healthcheck calls `/healthz`, which verifies the database connection.

## Backup

Everything needed to restore lives in `APPDATA_DIR`:

- `imapsync.db` (SQLite metadata and user accounts),
- `secrets.key` (AES key for IMAP credentials),
- `accounts/` (Maildir),
- `logs/`.

For a consistent SQLite copy, stop the container first:

```bash
docker compose stop
rsync -a /mnt/user/appdata/imap-sync/ /mnt/user/backup/imap-sync/
docker compose start
```

See [BACKUP.md](BACKUP.md) for restore steps and a 3-2-1 strategy.

## Troubleshooting

| Symptom | Check |
|---|---|
| `permission denied` on `/data` | `ls -ln /mnt/user/appdata/imap-sync`; ensure `PUID=99`, `PGID=100`, then `docker compose down && docker compose up -d`. |
| `port is already allocated` | Change `APP_PORT` in `.env`. |
| container is `unhealthy` | `docker compose logs imap-sync`; check `/data` permissions and free space. |
| `docker compose: command not found` | Install the Compose Manager plugin or the Docker Compose CLI plugin. |
| image build fails on an old Unraid | Update Docker/Unraid; the image is built for `linux/amd64`. |
| login works but no mail | Expected in v0.1.0: account management and sync are not implemented yet. |

## Current limitations

- No IMAP accounts, folder selection or sync yet.
- No Unraid Docker XML template; deployment is Compose-only.
- No online backup command; stop the container for a consistent database copy.
- HTTP is LAN-only by design.

See the main [README](../README.md), [design notes](DESIGN.md) and
[security audit](SECURITY-AUDIT.md).
