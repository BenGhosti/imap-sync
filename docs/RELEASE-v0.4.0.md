# v0.4.0 — Zoho Mail API source

This release adds a second source type. Zoho no longer offers IMAP/POP on new
Free accounts; imap-sync now archives those mailboxes through the Zoho Mail
REST API instead, with the same Maildir + SQLite result.

<p align="center">
  <img src="https://raw.githubusercontent.com/BenGhosti/imap-sync/v0.4.0/docs/screenshots/zoho-account.jpg" alt="Zoho account after a sync" width="48%">
  <img src="https://raw.githubusercontent.com/BenGhosti/imap-sync/v0.4.0/docs/screenshots/zoho-form.jpg" alt="Zoho Mail API account form" width="48%">
</p>

Screenshots are from a real Zoho Free mailbox (EU data centre).

## Included

- **Provider switch per account**: `IMAP` or `Zoho Mail API`.
- **Zoho Mail API source**
  - OAuth Self Client: client id, client secret and refresh token, sealed with
    AES-256-GCM in `appdata`.
  - Automatic access-token renewal; the access token stays in memory.
  - Ten data centres (`eu`, `com`, `in`, `com.au`, `jp`, `ca`, `sa`, `uae`,
    `uk`, `sg`).
  - Folder discovery with parent paths (`Archive/2024`) in the existing folder
    picker.
  - Pull-only sync: paged `/messages/view`, raw `.eml` via `originalmessage`,
    dedupe by Zoho message id, synthetic local UIDs per folder.
  - Request pacing plus `Retry-After` handling for 429/5xx.
- **Unchanged workflows** — export (MBOX/ZIP/EML), transfer, dashboard, sync
  logs and scheduling work on the local archive, so they work for API accounts
  without changes.
- **Transfer guard** — Zoho accounts cannot be a transfer target, because
  APPEND needs IMAP.

## Upgrade

```bash
cd /mnt/user/appdata/imap-sync-src
git pull
docker compose up -d --build
```

The database migrates automatically (`0004_provider.sql`): new columns
`provider`, `secret_enc`, `zoho_dc`, `zoho_account_id` on accounts,
`remote_id` on folders and messages. Existing IMAP accounts keep `provider =
'imap'` and are untouched.

## Verified

- Unit and integration tests, including a fake Zoho API: folder paths,
  pagination, raw-message download, header fallback, dedupe on the second run.
- Live run against a real Zoho Free mailbox (EU data centre):
  - account created through the web form, folder list loaded from the API,
  - first sync: 231 messages, 21.5 MB in Maildir,
  - second sync: 0 new messages in 1 second, 231 files unchanged,
  - MBOX export: 231 messages, account ZIP with 11 folders and EML ZIP with
    231 files.
- `go vet`, `go test ./...`, `gosec`, `govulncheck`.

## Known limits

- One refresh token per mailbox. Zoho has no domain-wide delegation, and
  mailbox delegation is not exposed through OAuth.
- Zoho Free API access is not a documented guarantee. Zoho tolerates it today;
  a paid plan with IMAP remains the officially supported path.
- Still no container-runtime test on the development machine, no file import
  and no in-app backup.
