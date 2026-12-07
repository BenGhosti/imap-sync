# imap-sync

[![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00ADD8.svg)](https://go.dev)
[![License: Use-only](https://img.shields.io/badge/license-use--only%20(no%20derivatives)-lightgrey.svg)](LICENSE)

**Pull-only mail archive for Unraid and Docker.** IMAP mailboxes and Zoho Mail
accounts (including the Free plan, which has no IMAP), local Maildir storage,
encrypted credentials, and a small self-hosted web UI protected by a password
and an authenticator app.

> **Status: v0.4.0 — archiving works for IMAP and the Zoho Mail API.** Accounts,
> connection tests, folder selection, manual and scheduled pull-only sync,
> Maildir storage, transfer to another IMAP account and MBOX/EML/ZIP export are
> implemented. Zoho Free has no IMAP; the built-in Zoho Mail API provider
> archives those mailboxes read-only. File import is intentionally not part of
> the app: add the source as an account and sync it instead.

## Screenshots

Screenshots from the end-to-end in-memory IMAP simulation (demo account, no
real mail), plus a real Zoho Free mailbox for the API source:

<p align="center">
  <img src="docs/screenshots/dashboard.jpg" alt="Dashboard with account statistics" width="48%">
  <img src="docs/screenshots/account-sync.jpg" alt="Account detail with sync status, folders and export buttons" width="48%">
</p>

<p align="center">
  <img src="docs/screenshots/transfer.jpg" alt="Transfer job with deduplication result" width="60%">
</p>

Zoho Mail API source (real mailbox, EU data centre):

<p align="center">
  <img src="docs/screenshots/zoho-form.jpg" alt="Add account with the Zoho Mail API source" width="48%">
  <img src="docs/screenshots/zoho-account.jpg" alt="Zoho account after a sync with 231 archived messages" width="48%">
</p>

<p align="center">
  <img src="docs/screenshots/zoho-accounts.jpg" alt="Account list showing the Zoho API provider" width="60%">
</p>

<p align="center">
  <img src="docs/screenshots/login.jpg" alt="Password and TOTP sign-in" width="60%">
</p>

## Why

Most IMAP backup tools are either a one-shot script or a full mail server.
imap-sync is a single container that keeps a quiet, local archive:

- **Pull-only.** A sync never deletes, moves or flags anything on the server.
- **Local ownership.** Mail is stored as Maildir in `appdata`; one file per
  message, easy to copy, easy to restore.
- **Small surface.** No mail viewer, no HTML rendering, no external CDNs.
- **Home-server friendly.** Runs as PUID/PGID on Unraid, one SQLite database,
  one static Go binary, no sidecars.

## Features

Working in v0.4.0:

- First-run wizard: admin account, TOTP QR code, one-time recovery codes.
- Login with password + TOTP, server-side sessions, rotation after 2FA.
- Account CRUD with a connection test and folder checkboxes (INBOX
  preselected).
- **Two source types:** IMAP (any provider) and the **Zoho Mail API** for
  accounts without IMAP, such as the Zoho Free plan.
- Pull-only incremental sync by UID, read-only folder selection and
  `BODY.PEEK` fetches.
- Maildir storage plus a SQLite metadata index, per-folder UID progress and
  sync history.
- Manual first sync and a per-account interval for scheduled runs.
- Dashboard statistics, account/server status and recent sync runs.
- **Transfer** the local archive to another configured IMAP account via
  APPEND, with dry run, date range, target folder creation and Message-ID
  dedupe.
- **Export** a folder as MBOX, an account as ZIP with MBOX per folder, or an
  account as ZIP with EML per message.
- Argon2id password hashing, AES-256-GCM credential sealing, CSRF protection,
  login rate limiting, strict security headers.
- Responsive, dependency-free web UI (Go templates + HTMX).
- Docker image and Compose file tuned for Unraid (`PUID`/`PGID`, `UMASK`,
  `/mnt/user/appdata/imap-sync`).
- Backup and restore documentation.

Not included by design:

- File import (EML/MBOX). Add the source mailbox as an account (IMAP or Zoho
  Mail API) and sync it.
- An online backup command. Use the Unraid appdata backup or stop the
  container for a consistent SQLite copy.
- A message list or mail viewer.

## Zoho Mail (Free plan)

Zoho no longer offers IMAP/POP on new Free accounts. imap-sync reads those
mailboxes through the Zoho Mail REST API instead; the archive looks the same
(Maildir + SQLite), and export and transfer keep working.

1. Open `api-console.zoho.<dc>` for your region (`eu`, `com`, `in`, …) and add
   a **Self Client**.
2. Copy the **Client ID** and **Client Secret**.
3. **Generate Code** with the scope
   `ZohoMail.accounts.READ,ZohoMail.folders.READ,ZohoMail.messages.READ` and a
   10 minute duration.
4. Exchange the code for a refresh token, immediately:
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

On Windows, `scripts/zoho-token.ps1` does steps 3–4 for you: it takes the
newest `self_client*.json` from `Downloads`, exchanges the code, verifies the
token against the API and writes the three values to
`Downloads\zoho-access.txt` (secrets are masked on the console):

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\zoho-token.ps1 -DataCentre eu
```

Notes:

- The grant code expires after 3–10 minutes and is single use. The refresh
  token stays valid until you revoke it.
- One refresh token per mailbox. Zoho has no domain-wide delegation, and
  mailbox delegation is not exposed through OAuth, so each mailbox needs its
  own token — same Self Client, generate a code while signed in as that user.
- The provider only sends GET requests. It never moves, deletes or flags mail.
- Transfers need an IMAP target, because they use APPEND.

## Quick start

Requirements: Docker with the Compose plugin.

```bash
git clone https://github.com/BenGhosti/imap-sync.git
cd imap-sync
cp .env.example .env
# edit APPDATA_DIR, TZ, PUID/PGID if needed
docker compose up -d --build
```

Open `http://<host>:8080` and complete the first-run wizard:

1. create the admin account,
2. scan the TOTP QR code with an authenticator app,
3. save the recovery codes.

Then open **Accounts → Add account**, enter the IMAP credentials, use
**Test connection** to load the folder list, pick folders and save. The first
sync is started manually with **Sync now**; later runs follow the interval.

Detailed Unraid steps, port conflicts, reverse proxy and troubleshooting:
[docs/UNRAID.md](docs/UNRAID.md).

The image is built locally (`imap-sync:local`); no container registry is
required.

### Compose without `.env`

```yaml
services:
  imap-sync:
    build: .
    image: imap-sync:local
    container_name: imap-sync
    restart: unless-stopped
    ports:
      - "8080:8080"
    environment:
      PUID: 99
      PGID: 100
      UMASK: "002"
      TZ: Europe/Berlin
    volumes:
      - /mnt/user/appdata/imap-sync:/data
```

## Configuration

| Variable | Default | Description |
|---|---|---|
| `DATA_DIR` | `/data` | Container path for the archive, database and keys. |
| `PORT` | `8080` | HTTP port inside the container. |
| `PUID` | `99` | Owner user id for files in `appdata` (Unraid: `99` = `nobody`). |
| `PGID` | `100` | Owner group id (Unraid: `100` = `users`). |
| `UMASK` | `002` | File creation mask. |
| `TZ` | `Europe/Berlin` | Container time zone. |
| `TRUST_PROXY` | `0` | Set to `1` only behind a TLS reverse proxy. |
| `SYNC_CONCURRENCY` | `2` | Accounts that may sync at the same time (1–8). |

See [`.env.example`](.env.example) for the Compose variables.

## Data layout

```
/mnt/user/appdata/imap-sync/
├── imapsync.db          SQLite: users, accounts, folders, message index, logs
├── secrets.key          AES-256 key for IMAP credentials (0600)
├── accounts/<id>-<slug>/mail/<folder>/   Maildir (cur/new/tmp)
├── import/              temporary uploads
├── export/              temporary exports
└── logs/imap-sync.log
```

Back up the entire `appdata/imap-sync` folder. The key lives there on purpose:
a normal appdata backup is a complete backup. See
[docs/BACKUP.md](docs/BACKUP.md).

## Security

- **HTTP is LAN-only.** The container does not terminate TLS. Use a VPN for
  remote access, or put a TLS reverse proxy in front and set `TRUST_PROXY=1`.
- IMAP passwords are sealed with AES-256-GCM and never returned to the browser.
- Admin login requires a password **and** TOTP. Recovery codes are shown once
  and stored as keyed hashes.
- No mail bodies or attachments are rendered in the browser; remote content is
  never loaded.
- Syncs select folders read-only and fetch bodies with `BODY.PEEK`, so they do
  not change flags or content on the source server.
- Sessions are server-side, HttpOnly, `SameSite=Strict`, rotated after 2FA.
- Request bodies, headers and login attempts are bounded; sync concurrency is
  capped and each connection has a watchdog.

The full review, including accepted risks, is in
[docs/SECURITY-AUDIT.md](docs/SECURITY-AUDIT.md). Please report vulnerabilities
privately as described in [SECURITY.md](SECURITY.md).

## Backup

Use the Unraid appdata backup plugin, `rsync`, or restic/borg. For a consistent
SQLite copy, stop the container first. Details and restore steps:
[docs/BACKUP.md](docs/BACKUP.md).

## Development

Requirements: Go 1.27+.

```bash
# Linux/macOS
DATA_DIR=$PWD/.dev-data PORT=8080 go run ./cmd/imap-sync

# Windows PowerShell
$env:DATA_DIR="$PWD\.dev-data"; $env:PORT="8080"; go run ./cmd/imap-sync
```

Open <http://localhost:8080>. The first visit redirects to `/setup`.

```bash
gofmt -w cmd internal
go build ./...
go vet ./...
go test ./...
```

Build the container image locally:

```bash
docker build -t imap-sync:local .
```

## Roadmap

- [x] Foundation: config, SQLite migrations, Docker/Compose, healthcheck.
- [x] Setup wizard, login, TOTP, recovery codes, sessions, CSRF.
- [x] Security hardening and audit.
- [x] Account CRUD, encrypted credentials, connection test, folder checkboxes.
- [x] Incremental sync engine, scheduler, progress and logs.
- [x] Dashboard statistics, account status and folder metadata.
- [x] Transfer to another IMAP account with dedupe and dry run.
- [x] Folder MBOX and account ZIP (MBOX/EML) export.
- [ ] Optional hardening and maintenance as the project evolves.

## Documentation

- [Design notes](docs/DESIGN.md)
- [Unraid deployment](docs/UNRAID.md)
- [Security audit](docs/SECURITY-AUDIT.md)
- [Backup & restore](docs/BACKUP.md)
- [Changelog](CHANGELOG.md)

## License

**Use-only license.** You may use, run and redistribute unmodified copies.
You may not modify the software or distribute modified versions. See
[LICENSE](LICENSE).

This is a source-available license, not an OSI-approved open-source license.
