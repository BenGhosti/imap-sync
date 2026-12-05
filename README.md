# imap-sync

Self-hosted, pull-only IMAP archive for **Unraid**: multiple mailboxes, a
small and quiet web UI, encrypted credentials, local Maildir storage and
transfer/export tools.

```
┌──────────────────────────────────────────────────────────────┐
│  one container · Go + HTMX + SQLite + Maildir · port 8080    │
│  /mnt/user/appdata/imap-sync  →  /data                       │
└──────────────────────────────────────────────────────────────┘
```

> **Status:** foundation + authentication are working (setup wizard, login,
> TOTP, recovery codes, sessions, CSRF, Docker/Unraid scaffolding). Account
> management, the sync engine and import/export are the next milestones.
> Decisions and architecture: [`docs/CONCEPT.md`](docs/CONCEPT.md).

## What it will do

- Archive **several IMAP accounts** (password auth) into local Maildir.
- **Pull-only**: a sync never deletes, moves or flags anything on the server.
- Encrypt IMAP usernames/passwords with **AES-256-GCM**; the key lives in
  `appdata`, so an appdata backup is a complete backup.
- Web UI protected by **admin password + TOTP** (authenticator app),
  server-side sessions, CSRF tokens, rate limiting and strict headers.
- Browse message **metadata** (no HTML mail rendering), search with FTS5.
- **Transfer** archived mail into another IMAP account, plus **EML/MBOX/ZIP**
  import and export. Selection is by account, folder and date range — no mail
  content is rendered in the browser.
- Small, dependency-free UI; no external CDNs, no tracking.

## Quick start (Unraid / Docker Compose)

```bash
cp .env.example .env
# edit APPDATA_DIR, TZ, PUID/PGID if needed
docker compose up -d --build
```

Then open `http://<unraid-ip>:8080` and complete the first-run wizard:

1. create the admin account,
2. scan the TOTP QR code,
3. save the recovery codes.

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

## Data layout

```
/mnt/user/appdata/imap-sync/
├── imapsync.db          SQLite: users, accounts, folders, message index, logs
├── secrets.key          AES-256 key for IMAP credentials (0600)
├── accounts/<slug>/mail/<folder>/   Maildir (cur/new/tmp)
├── import/              temporary uploads
├── export/              temporary exports
└── logs/imap-sync.log
```

Back up the whole `appdata/imap-sync` folder. For a consistent SQLite copy,
stop the container first (or snapshot the filesystem). Maildir files are
append-only and safe to copy, but the database uses WAL.
See [`docs/BACKUP.md`](docs/BACKUP.md) for restore steps and a 3-2-1 strategy.

## Security model

- **HTTP is LAN-only.** The container does not terminate TLS. Use a VPN for
  remote access, or put a TLS reverse proxy in front and set `TRUST_PROXY=1`.
- IMAP passwords are sealed at rest and never returned to the browser.
- Admin login requires password **and** TOTP. Recovery codes are shown once.
- No mail bodies are rendered in the browser; no remote content is loaded.
- Sessions are server-side, rotated after 2FA, and expire after 12 hours.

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
```

## Roadmap

1. ~~Foundation, config, DB, Docker/Unraid scaffolding~~
2. ~~Setup wizard, login, TOTP, recovery codes, sessions, CSRF~~
3. Account CRUD, encrypted credentials, connection test + folder checkboxes
4. Sync engine, scheduler, progress/logs, Maildir + SQLite index
5. Dashboard stats; transfer/export selection by account, folder and date
6. Import / export / transfer with dedupe
7. Hardening, tests, backup docs
