# Design

**Goal:** one Docker service that archives multiple IMAP accounts into local
Maildir storage, keeps a searchable metadata index and exposes a small,
securely authenticated web UI for accounts, sync control and transfer/export.

> **Implementation status (v0.3.0):** foundation, authentication, account CRUD,
> folder selection, pull-only sync, the scheduler, Maildir storage, dashboard
> statistics, transfer to another IMAP account and MBOX/EML/ZIP export are
> implemented. File import and an in-app backup command are intentionally not
> part of the app.

## Decisions

| Topic | Decision |
|---|---|
| Stack | Go + Go templates + HTMX, embedded with `go:embed` |
| Deployment | single container, SQLite (pure Go), no Node/npm at build time |
| Sync | pull-only archive; a sync never modifies the source mailbox |
| Storage | Maildir per account/folder + SQLite metadata index |
| UI language | English |
| Login | username + password + TOTP authenticator app |
| IMAP auth | username + password (OAuth can be added later) |
| Zoho | Mail API source for Free accounts without IMAP (OAuth Self Client) |
| Mail viewer | none — administration and metadata only |
| Transfer | local archive → another IMAP account (APPEND) + EML/MBOX/ZIP |
| Network | plain HTTP in the LAN; TLS via an optional reverse proxy |
| Scale target | 5–10 accounts, 100k–500k messages |
| Secrets | key file in `appdata`; appdata backup = complete backup |

## Architecture

```
┌─────────────────────────────────────────────────────────────┐
│ Container (PUID/PGID, /data, port 8080)                     │
│                                                             │
│  HTTP server ── auth (Argon2id, TOTP, sessions, CSRF)       │
│       │                                                     │
│       ├── web UI (HTMX, Go templates, embedded)             │
│       ├── account management ── AES-256-GCM credentials     │
│       ├── sync engine (go-imap/v2, pull-only)               │
│       ├── zoho source (Mail REST API, pull-only)            │
│       ├── scheduler (per-account interval)                  │
│       ├── import/export/transfer (EML/MBOX/ZIP + APPEND)    │
│       └── SQLite (metadata, index, sync logs)               │
│                                                             │
│  /data = /mnt/user/appdata/imap-sync                        │
└─────────────────────────────────────────────────────────────┘
```

One container is the least annoying option on Unraid. Go produces a static
binary with a small memory footprint. HTMX and server-rendered templates avoid
a Node build step, so the UI stays small and testable with plain Go. Maildir is
robust, append-only and can be read by other tools; SQLite keeps queries and
deduplication cheap.

## Data layout

```
/mnt/user/appdata/imap-sync/
├── imapsync.db              SQLite: users, accounts, folders, index, logs
├── secrets.key              32 bytes, 0600, AES key for IMAP credentials
├── accounts/
│   └── <id>-<slug>/
│       └── mail/
│           └── <folder-slug>/          # Maildir
│               ├── cur/
│               ├── new/
│               └── tmp/
├── import/                  temporary uploads
├── export/                  temporary exports
└── logs/imap-sync.log
```

- The database stores metadata only: subject, sender, recipients, date,
  Message-ID, size, flags, UID/UIDVALIDITY and the file path.
- The UI exposes statistics and filters, not a message list or mail bodies.
- No plaintext credentials in the database or logs.
- Everything needed to restart lives in `appdata`.

## Security model

### IMAP credentials
- AES-256-GCM with a 32-byte key from `secrets.key` (0600, owned by PUID/PGID).
- The key and database share `appdata`; this is a deliberate backup trade-off.
- Passwords are never returned to the browser, only replaced.

### Zoho credentials
- Client id, client secret and refresh token are sealed together as one
  AES-256-GCM blob per account (`accounts.secret_enc`).
- The access token lives in memory only; it is refreshed from the stored
  refresh token and never written to disk.
- The provider issues GET requests only.

### Web UI
- First-run setup creates one admin, a TOTP secret and ten recovery codes.
- Login requires the password and a TOTP code (or a one-time recovery code).
- Server-side sessions, HttpOnly, `SameSite=Strict`, rotated after 2FA.
- CSRF tokens on every unsafe request plus an Origin check.
- Per-account and per-IP login rate limiting with lockout.
- Strict CSP, no external scripts or styles; no mail HTML rendering.
- TOTP time steps are recorded so a code cannot be replayed.

### Sync
- Pull-only: no deletes, moves or flag changes on the server.
- Writing actions (import, export, transfer) are explicit and logged.
- A message deleted on the server remains in the local archive.

### Accepted risks
- Plain HTTP in the LAN; use VPN or a TLS reverse proxy for remote access.
- The encryption key sits next to the database in `appdata`; protect backups.
- `secrets.key` loss makes stored IMAP passwords unrecoverable (mail files stay
  readable).

See [SECURITY-AUDIT.md](SECURITY-AUDIT.md) for the detailed review.

## Features

### Accounts and sync
- Multiple accounts, each either IMAP (host, port, implicit TLS / STARTTLS,
  user, password) or the Zoho Mail API (data centre, client id, secret,
  refresh token).
- Connection test loads the folder list; folders are selected with checkboxes,
  INBOX preselected. Zoho folders are shown with their parent path.
- Sync interval per account and globally; the first sync is started manually.
- IMAP: incremental by UIDVALIDITY/UID, new messages are detected without a
  full re-download.
- Zoho: folder listing is paged and messages are deduplicated by the Zoho
  message id (`messages.remote_id`); only unseen ids are downloaded. A local,
  monotonic UID is assigned per folder so the rest of the app is unchanged.
- Sync log with progress, duration, errors and new message count.
- Parallel syncs are bounded (default 2); one account never syncs twice at once.

### Selection without a mail list
- No message list and no viewer in the UI.
- Dashboard shows account count, message count, storage and last sync.
- Transfer/export selects by account, folder and date range.
- The SQLite index powers dedupe, statistics and selection—not content display.

### Import / export / transfer

- **Export (implemented):** folder as mboxrd `.mbox`, account as ZIP with one
  `.mbox` per folder, or account as ZIP with one `.eml` per message.
- **Transfer (implemented):** archived mail via IMAP APPEND into another
  configured account/folder with:
  - dedupe by `Message-ID` against the target folder,
  - dry-run/preview and optional date range,
  - target folder creation and a background job with progress/result.
- **Import:** not implemented by design; add the source mailbox as an IMAP
  account and sync it.
- **Online backup:** not implemented by design; use the Unraid appdata backup
  or a stopped-container copy.

## Unraid specifics

- Path: `/mnt/user/appdata/imap-sync` → `/data`.
- Environment: `PUID`, `PGID`, `UMASK`, `TZ`, `PORT`, `DATA_DIR`,
  `TRUST_PROXY`, `SYNC_CONCURRENCY`.
- Port `8080`, `restart: unless-stopped`, healthcheck `/healthz`.
- Entrypoint applies PUID/PGID (one-time recursive chown, tracked by
  `/data/.owner`) and runs the app as the unprivileged user.
- The image is built locally with `docker compose build`; no registry required.

## UI pages

- `/setup` — first-run wizard with QR code and recovery codes
- `/login`, `/login/2fa`
- `/` — dashboard: account cards, last sync, sync now
- `/accounts` — list and add account
- `/accounts/:id` — settings, folder selection, test, sync log
- `/transfer` — source/target, dry run, start
- `/tools` — import/export
- `/settings` — password change, 2FA, sessions, logs

Design: calm dark dashboard, sidebar, cards, clear tables; HTMX for partial
updates without full page reloads.

## Milestones

1. ~~Foundation: Go project, config, migrations, Dockerfile, Compose,
   healthcheck.~~
2. ~~Auth: setup wizard, login, TOTP, recovery codes, sessions, CSRF,
   rate limiting.~~
3. ~~Account CRUD, credential encryption, connection test with folder
   checkboxes.~~
4. ~~Sync engine, scheduler, progress/logs, Maildir, SQLite index.~~
5. ~~Dashboard statistics, account status and folder metadata.~~
6. ~~Transfer to another IMAP account and MBOX/EML/ZIP export.~~
7. Hardening, tests, Compose/Unraid docs, backup guidance *(ongoing)*.

## Non-goals

- Serving as a general mail server (SMTP, IMAP server for clients).
- Rendering mail HTML or attachments in the browser.
- Sending mail.
- Two-way sync or server-side deletion.
- File import (use IMAP accounts) and an in-app backup command (use appdata
  backup).
