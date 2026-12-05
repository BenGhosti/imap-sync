# imap-sync

[![CI](https://github.com/BenGhosti/imap-sync/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/BenGhosti/imap-sync/actions/workflows/ci.yml)
[![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00ADD8.svg)](https://go.dev)
[![License: Use-only](https://img.shields.io/badge/license-use--only%20(no%20derivatives)-lightgrey.svg)](LICENSE)

**Pull-only IMAP archive for Unraid and Docker.** Multiple mailboxes, local
Maildir storage, encrypted credentials, and a small self-hosted web UI
protected by a password and an authenticator app.

> **Status: v0.1.0 pre-release.** The foundation, first-run setup, login and
> TOTP are working. Account management, the sync engine and import/export are
> the next milestones. See [Roadmap](#roadmap).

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

Working in v0.1.0:

- First-run wizard: admin account, TOTP QR code, one-time recovery codes.
- Login with password + TOTP, server-side sessions, rotation after 2FA.
- Argon2id password hashing, AES-256-GCM credential sealing, CSRF protection,
  login rate limiting, strict security headers.
- Responsive, dependency-free web UI (Go templates + HTMX).
- SQLite schema for accounts, folders, messages, sync runs and jobs.
- Docker image and Compose file tuned for Unraid (`PUID`/`PGID`, `UMASK`,
  `/mnt/user/appdata/imap-sync`).
- Backup and restore documentation.

Planned:

- Account CRUD with connection test and folder checkboxes.
- Incremental IMAP sync into Maildir with progress and logs.
- Dashboard statistics and metadata index.
- Transfer to another IMAP account, EML/MBOX/ZIP import and export.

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
- Sessions are server-side, HttpOnly, `SameSite=Strict`, rotated after 2FA.
- Request bodies, headers and login attempts are bounded.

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
- [ ] Account CRUD, encrypted credentials, connection test, folder checkboxes.
- [ ] Incremental sync engine, scheduler, progress and logs.
- [ ] Dashboard statistics; transfer/export selection by account, folder, date.
- [ ] EML/MBOX/ZIP import and export with dedupe.
- [ ] Hardening, tests, backup docs.

## Documentation

- [Design notes](docs/DESIGN.md)
- [Security audit](docs/SECURITY-AUDIT.md)
- [Backup & restore](docs/BACKUP.md)
- [Changelog](CHANGELOG.md)

## License

**Use-only license.** You may use, run and redistribute unmodified copies.
You may not modify the software or distribute modified versions. See
[LICENSE](LICENSE).

This is a source-available license, not an OSI-approved open-source license.
