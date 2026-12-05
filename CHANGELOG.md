# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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
