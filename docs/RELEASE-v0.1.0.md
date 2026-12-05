# v0.1.0 — Foundation & Auth (pre-release)

This is the first public pre-release of imap-sync. It contains the foundation
and the complete authentication layer. IMAP account management and the sync
engine are the next milestone.

## Included

- Single static Go binary with an embedded web UI (Go templates + HTMX).
- First-run wizard: admin account, TOTP QR code, one-time recovery codes.
- Login with password + TOTP, recovery-code fallback, logout.
- Argon2id password hashing and AES-256-GCM helpers for credentials.
- Server-side sessions with rotation after 2FA.
- CSRF tokens and Origin validation for unsafe requests.
- Per-account and per-IP login rate limiting with lockout.
- Strict security headers, no external scripts or styles.
- SQLite schema and migrations for users, sessions, recovery codes, accounts,
  folders, messages, sync runs, jobs and settings.
- Password change and "sign out other sessions" in settings.
- Dockerfile with PUID/PGID/UMASK entrypoint, Compose file optimised for
  Unraid, healthcheck and `.env.example`.
- English documentation, backup/restore guide and a security audit.
- Tests for crypto, the store and the complete setup/login/2FA/logout flow.

## Security

- Request body (2 MiB) and header (64 KiB) limits.
- Single-admin invariant enforced in SQL (no first-run race).
- TOTP replay protection using a recorded time step.
- Bounded Argon2 concurrency to prevent memory exhaustion.
- Database file permissions tightened to `0600`.
- HSTS when served over TLS; `noindex` for the UI.
- `govulncheck`: no known vulnerabilities.
- `gosec`: 0 findings after fixes (narrowly scoped annotations are documented).

## Quick start

```bash
git clone https://github.com/BenGhosti/imap-sync.git
cd imap-sync
cp .env.example .env
docker compose up -d --build
```

Open `http://<host>:8080` and complete the first-run wizard.

## Not included yet

- IMAP account CRUD and connection tests.
- Incremental sync, Maildir writing and schedulers.
- Message metadata list (deliberately not planned) and dashboard statistics.
- Transfer, EML/MBOX import and export.
- A consistent online backup command.

## License

Use-only: use, run and redistribute unmodified copies; modification and
distribution of modified versions are not permitted. This is a source-available
license, not an OSI-approved open-source license. See
[LICENSE](https://github.com/BenGhosti/imap-sync/blob/v0.1.0/LICENSE).

## Verification

```bash
gofmt -l .          # empty
go vet ./...
go test ./...
govulncheck ./...
gosec ./...
docker compose build
```

See [SECURITY-AUDIT.md](https://github.com/BenGhosti/imap-sync/blob/v0.1.0/docs/SECURITY-AUDIT.md)
and [BACKUP.md](https://github.com/BenGhosti/imap-sync/blob/v0.1.0/docs/BACKUP.md).
