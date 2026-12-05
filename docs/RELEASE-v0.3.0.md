# v0.3.0 — Transfer & Export

This release adds the two remaining workflows: moving archived mail into
another IMAP account and taking it out as MBOX/EML/ZIP files.

<p align="center">
  <img src="https://raw.githubusercontent.com/BenGhosti/imap-sync/v0.3.0/docs/screenshots/account-sync.jpg" alt="Account sync and export" width="48%">
  <img src="https://raw.githubusercontent.com/BenGhosti/imap-sync/v0.3.0/docs/screenshots/transfer.jpg" alt="Transfer job" width="48%">
</p>

Screenshots are from the end-to-end in-memory IMAP simulation.

## Included

- **Transfer** from the local archive into another configured IMAP account
  using APPEND.
  - Source folder + optional date range, target account + folder.
  - Dry-run preview first.
  - Target folder creation when needed.
  - Dedupe by `Message-ID` against the target folder.
  - Flags and internal date are preserved (except `\Deleted`/`\Recent`).
  - Background job with progress, appended/skipped/failed counts and a result
    page.
- **Export**
  - Folder as mboxrd `.mbox`.
  - Account as ZIP with one `.mbox` per folder.
  - Account as ZIP with one `.eml` per message, grouped by folder.
  - Authenticated, streamed downloads with protected filenames.
- Screenshots for the transfer job and the updated account page.

## Security

- Transfer only APPENDs to the chosen target; it never deletes from the source
  archive or the target mailbox. Source and target being the same folder is
  rejected.
- Export escapes MBOX `From ` lines and uses normalized folder slugs for ZIP
  entries.
- One transfer at a time, 2-hour timeout, interrupted jobs are marked on
  restart.
- `gosec`: 0 findings; `govulncheck`: no known vulnerabilities.

## Intentionally not included

- **File import (EML/MBOX).** Add the source mailbox as an IMAP account and
  sync it instead.
- **In-app backup command.** Use the Unraid appdata backup or stop the
  container for a consistent SQLite copy.
- Message list/viewer (out of scope).

## Upgrade

```bash
cd /mnt/user/appdata/imap-sync-src
git pull
docker compose up -d --build
```

No database migration is required beyond the existing automatic schema
migrations. Back up `appdata` first.

## Verification

```bash
gofmt -l .          # empty
go vet ./...
go test ./...
govulncheck ./...
gosec ./...
docker compose build
```

See [SECURITY-AUDIT.md](https://github.com/BenGhosti/imap-sync/blob/v0.3.0/docs/SECURITY-AUDIT.md)
and [UNRAID.md](https://github.com/BenGhosti/imap-sync/blob/v0.3.0/docs/UNRAID.md).

## License

Use-only: use, run and redistribute unmodified copies; modification and
distribution of modified versions are not permitted. Source-available, not
OSI-approved open source. See
[LICENSE](https://github.com/BenGhosti/imap-sync/blob/v0.3.0/LICENSE).
