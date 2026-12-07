# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.4.2] - 2026-12-07

Documentation and tooling only, no application code changes.

### Added

- `scripts/zoho-token.ps1`: Windows helper that exchanges a Self Client grant
  code for a Zoho refresh token, verifies it against the Mail API, writes the
  three values to a file readable only by the current user and copies the token
  to the clipboard. Secrets are masked on the console.
- The Zoho setup instructions in README and `docs/UNRAID.md` reference the
  script.

## [0.4.1] - 2026-12-07

Corrected the Zoho region endpoints.

### Fixed

- The region list now follows Zoho's documented data centre table: `eu`,
  `com`, `in`, `com.au`, `jp`, `ca`, `sa`, `ae`, `cn`.
- Canada uses `zohocloud.ca` (`accounts.zohocloud.ca` / `mail.zohocloud.ca`),
  the UAE region is `ae` (`zoho.ae`), and the undocumented `uk`/`sg` entries
  were removed. `eu` accounts are unaffected.

## [0.4.0] - 2026-12-07

Zoho Mail API source, so free-plan mailboxes without IMAP can be archived.

### Added

- `provider` on accounts: `imap` (default) or `zoho`.
- Zoho Mail REST API source using OAuth Self Client credentials: client id,
  client secret and refresh token, with automatic access-token renewal.
- Region selection for the ten Zoho data centres (`eu`, `com`, `in`, `com.au`,
  `jp`, `ca`, `sa`, `uae`, `uk`, `sg`).
- Folder discovery through the API with parent paths (`Archive/2024`), shown in
  the same folder picker as IMAP.
- Pull-only API sync: pages `/messages/view`, downloads `originalmessage`
  (raw RFC 822) and writes Maildir + SQLite exactly like the IMAP path.
- Deduplication by the Zoho message id (`messages.remote_id`), so repeat syncs
  only fetch new mail.
- Synthetic per-folder UIDs so export, transfer and the existing schema keep
  working unchanged.
- Request pacing (120 ms) plus retry with `Retry-After` on 429/5xx.
- Tolerant JSON parsing for Zoho fields that are sometimes strings, sometimes
  numbers.

### Changed

- Account form has a source-type switch and a dedicated Zoho credential block.
- Account list and detail page show the provider and data centre.
- Transfer refuses Zoho targets, because APPEND requires IMAP.

### Security

- Zoho client id, client secret and refresh token are sealed as one AES-GCM
  blob per account (`accounts.secret_enc`).
- The Zoho provider only issues GET requests; it never writes to the mailbox.

## [0.3.0] - 2026-12-06

Transfer and export release: move archived mail into another IMAP account or
take it out as MBOX/EML/ZIP.

### Added

- Transfer from the local archive to another configured IMAP account using
  IMAP APPEND.
- Dry-run preview with source/target labels, optional date range, target
  folder creation and Message-ID deduplication.
- Background transfer jobs with progress, counts (total/appended/skipped/
  failed), a result summary and a live job page.
- Folder export as mboxrd-style `.mbox`.
- Account export as ZIP with one `.mbox` per folder.
- Account export as ZIP with one `.eml` per message, grouped by folder.
- Export links on the account page and a dedicated export overview.
- Screenshots for the transfer job and the updated account page.

### Security

- Transfer only APPENDs to the chosen target; it never deletes from the source
  archive or the target mailbox.
- Message-IDs are collected from the target folder before appending, so repeat
  runs skip messages that already exist.
- Exports are authenticated downloads; MBOX body lines starting with `From `
  are escaped, and ZIP entry names use normalized folder slugs.
- `gosec`: 0 findings; `govulncheck`: no known vulnerabilities.

### Not included

- File import (EML/MBOX). Add the source as an IMAP account and sync instead.
- An online backup command. Use the Unraid appdata backup or stop the container
  for a consistent SQLite copy.
- Message list/viewer (deliberately out of scope).

## [0.2.0] - 2026-12-06

Core IMAP archiving release: accounts, folder selection, pull-only sync,
Maildir storage and scheduled runs.

### Added

- Account CRUD with encrypted IMAP credentials and a per-account sync interval.
- Connection test with folder discovery and folder checkboxes (INBOX
  preselected).
- Pull-only incremental sync engine using UIDVALIDITY/UID, read-only folder
  selection and `BODY.PEEK` fetches.
- Maildir writer with atomic delivery, Maildir flags and 0600/0700 permissions.
- Per-folder sync progress and a sync history with new/total counters.
- Manual first sync, background scheduler and bounded sync concurrency.
- Dashboard statistics, account status and a live account detail page with
  HTMX polling.
- End-to-end tests with an in-memory IMAP server: connection, folder listing,
  initial sync, incremental sync, new-message pickup and the full HTTP flow.
- Screenshots in the README.

### Security

- Sync never writes to the source mailbox; folders are selected read-only and
  bodies use `BODY.PEEK`.
- Account and folder slugs are normalized before filesystem use; message files
  are written atomically with owner-only permissions.
- Stuck IMAP connections are closed by a context watchdog; each sync has a
  2-hour limit and the process-wide sync concurrency is capped.
- `gosec`: 0 findings; `govulncheck`: no known vulnerabilities.

### Not yet

- Transfer archived mail to another IMAP account.
- EML/MBOX/ZIP import and export.
- A consistent online backup command.
- Message list/viewer (deliberately out of scope).

## [0.1.0] - 2026-12-05

Pre-release of the foundation and authentication milestone. Account management
and IMAP sync are the next milestones.

### Added

- Go HTTP server with an embedded, dependency-free web UI (Go templates + HTMX).
- First-run wizard: admin account, TOTP QR code, one-time recovery codes.
- Login with password and TOTP, recovery-code fallback, logout.
- Argon2id password hashing and AES-256-GCM helpers for future credential
  sealing.
- Server-side sessions with rotation after 2FA, CSRF tokens for unsafe
  requests, and security headers.
- SQLite schema and migrations for users, sessions, recovery codes, accounts,
  folders, messages, sync runs, jobs and settings.
- Password change and "sign out other sessions" in settings.
- Dockerfile with PUID/PGID/UMASK entrypoint, Compose file optimised for Unraid,
  healthcheck and `.env.example`.
- Backup/restore documentation, design notes and a security audit.
- Tests for crypto, the store and the complete setup/login/2FA/logout flow.

### Security

- Request body (2 MiB) and header (64 KiB) limits.
- Single-admin invariant enforced in SQL to prevent a first-run race.
- TOTP replay protection via a recorded time step.
- Per-account and per-IP login rate limiting with lockout.
- Origin validation in addition to CSRF tokens.
- Database file permissions tightened to `0600`.
- HSTS when served over TLS; `noindex` for the UI.
- `govulncheck`: no known vulnerabilities at release time.

### Not yet

- Account CRUD and IMAP connection tests.
- Incremental sync, Maildir writing and schedulers.
- Message metadata list (deliberately not planned) and dashboard statistics.
- Transfer, EML/MBOX import and export.
- A consistent online backup command.

### License

- Use-only license: use and unmodified redistribution are allowed; modification
  and distribution of modified versions are not permitted. Source-available,
  not OSI-approved open source.

[0.1.0]: https://github.com/BenGhosti/imap-sync/releases/tag/v0.1.0
