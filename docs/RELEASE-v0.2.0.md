# v0.2.0 — Core IMAP sync

This release turns imap-sync from an authentication shell into a working
pull-only IMAP archiver.

<p align="center">
  <img src="https://raw.githubusercontent.com/BenGhosti/imap-sync/v0.2.0/docs/screenshots/dashboard.jpg" alt="Dashboard" width="48%">
  <img src="https://raw.githubusercontent.com/BenGhosti/imap-sync/v0.2.0/docs/screenshots/account-sync.jpg" alt="Account sync" width="48%">
</p>

Screenshots are from the end-to-end in-memory IMAP simulation.

## Included

- Account CRUD with encrypted IMAP credentials and a per-account sync interval.
- Connection test with folder discovery and folder checkboxes (INBOX
  preselected).
- Pull-only incremental sync by UIDVALIDITY/UID, read-only folder selection and
  `BODY.PEEK` fetches.
- Atomic Maildir writes with Maildir flags and owner-only permissions.
- Per-folder progress, sync history and new/total counters.
- Manual first sync, background scheduler and bounded sync concurrency.
- Dashboard statistics, account status and a live account detail page.
- End-to-end tests with an in-memory IMAP server, including the full HTTP
  account-create/test/sync flow.
- Screenshots in the README.

## Security

- Syncs never modify the source mailbox: `EXAMINE` + `BODY.PEEK`, no
  `STORE`/`COPY`/`MOVE`/`EXPUNGE`.
- Account and folder slugs are normalized before filesystem use; messages are
  written atomically with `0600`, directories with `0700`.
- Sync work is capped (`SYNC_CONCURRENCY`), each account runs at most once at a
  time, each run has a 2-hour limit and a watchdog closes stalled connections.
- `govulncheck`: no known vulnerabilities.
- `gosec`: 0 findings after fixes; remaining annotations are documented.

## Quick start

```bash
git clone https://github.com/BenGhosti/imap-sync.git
cd imap-sync
cp .env.example .env
# edit APPDATA_DIR, APP_PORT, PUID/PGID and TZ
docker compose up -d --build
```

Open `http://<host>:8080` (or the configured `APP_PORT`), complete the setup
wizard, then add an account and start the first sync manually.

Detailed Unraid guide:
[docs/UNRAID.md](https://github.com/BenGhosti/imap-sync/blob/v0.2.0/docs/UNRAID.md).

## Not yet

- Transfer to another IMAP account (APPEND with dedupe).
- EML/MBOX/ZIP import and export.
- A consistent online backup command.
- Message list/viewer (deliberately out of scope).

## Verification

```bash
gofmt -l .          # empty
go vet ./...
go test ./...
govulncheck ./...
gosec ./...
docker compose build
```

See [SECURITY-AUDIT.md](https://github.com/BenGhosti/imap-sync/blob/v0.2.0/docs/SECURITY-AUDIT.md)
and [BACKUP.md](https://github.com/BenGhosti/imap-sync/blob/v0.2.0/docs/BACKUP.md).

## License

Use-only: use, run and redistribute unmodified copies; modification and
distribution of modified versions are not permitted. Source-available, not
OSI-approved open source. See
[LICENSE](https://github.com/BenGhosti/imap-sync/blob/v0.2.0/LICENSE).
