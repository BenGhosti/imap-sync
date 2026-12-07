# Unraid deployment

> **v0.3.0 — archiving, transfer and export work.** Accounts, folder
> selection, manual/scheduled pull-only sync, transfer to another IMAP account
> and MBOX/EML/ZIP export are implemented. File import and an in-app backup
> command are intentionally not included.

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

## Add your first mailbox

1. Open **Accounts → Add account**.
2. Enter the email address, IMAP host and port. Use implicit TLS on 993 or
   STARTTLS on 143; only use “no TLS” for a local test server.
3. Enter the IMAP username and password.
4. Click **Test connection**. The folder list appears; INBOX is preselected.
   Select every folder you want to archive and save.
5. Click **Sync now** on the account page. The first sync is always manual.
6. Later syncs run automatically when the per-account interval has elapsed.

The account detail page polls the sync status and shows new/total messages,
UIDVALIDITY, the last UID and recent runs.

## Zoho Mail without IMAP (Free plan)

New Zoho Free accounts have no IMAP or POP. Use the built-in Zoho Mail API
source instead of an IMAP login:

1. Open `api-console.zoho.<dc>` for your region (`eu`, `com`, `in`, …) and
   create a **Self Client**.
2. Copy the Client ID and Client Secret.
3. **Generate Code** for
   `ZohoMail.accounts.READ,ZohoMail.folders.READ,ZohoMail.messages.READ` with a
   10 minute duration.
4. Exchange it immediately:
   ```bash
   curl -X POST "https://accounts.zoho.eu/oauth/v2/token" \
     -d "grant_type=authorization_code" \
     -d "client_id=YOUR_CLIENT_ID" \
     -d "client_secret=YOUR_CLIENT_SECRET" \
     -d "code=YOUR_GRANT_CODE"
   ```
5. In imap-sync: **Add account** → source type **Zoho Mail API** → data
   centre, client id, client secret, refresh token → **Test connection** →
   select folders → save → **Sync now**.

If you prepare the token on a Windows PC, `scripts/zoho-token.ps1` does the
exchange and verifies it:

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\zoho-token.ps1 -DataCentre eu
```

The refresh token is stored encrypted per account. One token covers exactly one
mailbox; repeat the code exchange while signed in as each user. The provider
only issues read requests, so the source mailbox is never modified. Transfers
still need an IMAP target.

## Transfer and export

**Transfer** copies messages from the local archive into another configured
IMAP account:

1. Open **Transfer**.
2. Choose the local source folder, target account and target folder.
3. Optionally set a date range. Keep **Preview only** checked for a dry run.
4. Start; the job page shows progress and how many messages were appended,
   skipped (already present by Message-ID) or failed.
5. Uncheck the preview and start again to append for real. Create-folder is
   enabled by default.

**Export** is available on the account page:

- **ZIP (MBOX)** — one `.mbox` per folder.
- **ZIP (EML)** — one `.eml` per message, grouped by folder.
- **MBOX** in each folder row — just that folder.

There is no file import. Add the source mailbox as an account (IMAP or Zoho
Mail API) and sync it instead. There is also no in-app backup command; use the
Unraid appdata backup.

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
| login works but no mail | Open the account: check that folders are selected, the last run is `ok`, the host/port/TLS mode are correct and `docker compose logs imap-sync` shows the sync. |
| sync reports `UIDVALIDITY changed` | The folder was re-indexed; old files stay on disk and may be duplicated. This is rare and does not affect the source mailbox. |

## Current limitations

- File import (EML/MBOX) is intentionally not implemented; add the source as
  an IMAP account instead.
- No in-app backup command; the Unraid appdata backup or a stopped-container
  copy is the supported strategy.
- No Unraid Docker XML template; deployment is Compose-only.
- HTTP is LAN-only by design.

See the main [README](../README.md), [design notes](DESIGN.md) and
[security audit](SECURITY-AUDIT.md).
