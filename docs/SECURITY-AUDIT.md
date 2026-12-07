# Security audit

**Current version:** v0.3.0 (2026-12-06)  
**Original review:** v0.1.0 (2026-12-05)  
**Scope:** foundation, authentication, IMAP account management, pull-only sync,
Maildir storage, scheduler, transfer, export, container configuration and
documentation.  
**Auditor:** internal review during development.  
**Status:** no open critical or high findings.

## Executive summary

The v0.1.0 review covered the foundation and authentication layer. The v0.2.0
addendum covers account management, the IMAP sync engine, Maildir writes and the
scheduler. The review found no critical or high-severity issues. Several
medium/low issues were fixed before the release:

- request body and header size limits,
- a first-run race that could create more than one admin,
- TOTP code replay within the validity window,
- unbounded password input,
- per-IP rate limiting in addition to per-account limiting,
- an Origin check on unsafe requests,
- database file permissions,
- path traversal review around generated archive paths,
- bounded sync concurrency and a connection watchdog.

The remaining items are accepted risks tied to the deployment model (LAN HTTP,
key stored next to the database, single admin). They are documented below and in
the README.

## v0.2.0 addendum — IMAP sync and Maildir

The sync engine only reads from the source mailbox: folders are opened with
`EXAMINE` (`ReadOnly: true`), message bodies are fetched with `BODY.PEEK`, and
the code contains no `STORE`, `COPY`, `MOVE` or `EXPUNGE` calls. IMAP responses
and envelope fields are untrusted input; they are parsed by go-imap and rendered
through Go's contextual auto-escaping. There is still no mail viewer.

| ID | Severity | Status | Finding and resolution |
|---|---|---|---|
| AUD-23 | Info | Accepted | A sync is pull-only: read-only folder selection, `BODY.PEEK` fetches and no server-side writes. This is a deliberate product constraint and the main risk reduction for the source mailbox. |
| AUD-24 | Low | Fixed | Archive paths are built from account/folder slugs. `naming.Slugify` strips separators and non-ASCII characters, and `mailstore.AccountDir`/`FolderDir` normalize the slug again before joining. Maildir files are written atomically with `0600` and directories with `0700`. |
| AUD-25 | Info | Accepted | An authenticated admin can make the server connect to an arbitrary IMAP host (the connection test and account form). This is a deliberate SSRF surface of an admin-only LAN tool; the UI is not exposed to untrusted users. |
| AUD-26 | Info | Accepted | There is no per-message size cap. A malicious or broken server could send a very large message and fill the disk. This is acceptable for trusted mail providers; a configurable limit is a future hardening item. |
| AUD-27 | Low | Accepted | If a server changes UIDVALIDITY, the folder index is reset and re-fetched. Old Maildir files remain on disk, so a rare duplicate file is possible, but no mail is lost. |
| AUD-28 | Low | Fixed | Sync work is capped by `SYNC_CONCURRENCY`, each account can run only once, each sync has a 2-hour context, and a watchdog closes the client when the context is cancelled. |
| AUD-29 | Info | Reviewed | The in-memory IMAP integration tests cover connection, folder listing, initial sync, incremental sync, new-message pickup and the full HTTP account/sync flow. |
| AUD-30 | Info | Accepted | Windows test builds use `!2,` instead of `:2,` in Maildir file names because Windows rejects `:`. Production containers run Linux and use standard Maildir suffixes. |
| AUD-31 | Info | Superseded | Transfer and export were implemented in v0.3.0; see AUD-32 to AUD-36. |

## v0.3.0 addendum — transfer and export

| ID | Severity | Status | Finding and resolution |
|---|---|---|---|
| AUD-32 | Info | Reviewed | Transfer only APPENDs to the explicitly chosen target folder. It never deletes from the source archive or the target mailbox, and source/target being the same folder is rejected. |
| AUD-33 | Low | Fixed | Target dedupe collects Message-IDs from the target folder before appending. Messages without a Message-ID cannot be deduplicated this way and are appended; this is documented. |
| AUD-34 | Info | Accepted | Export downloads are authenticated with the admin session. MBOX output escapes body lines beginning with `From `, and ZIP entry names are derived from normalized folder slugs. Missing archive files are skipped rather than failing the whole export. |
| AUD-35 | Info | Reviewed | Transfer jobs are limited to one at a time by a process-wide semaphore, run with a 2-hour timeout, and are marked `error`/interrupted on restart. |
| AUD-36 | Info | Accepted | There is deliberately no file import (no upload/MIME parsing surface) and no in-app backup command (appdata backup is the supported strategy). The target host is admin-controlled, same as the account connection test. |

## v0.4.0 addendum — Zoho Mail API source

| ID | Severity | Status | Finding and resolution |
|---|---|---|---|
| AUD-37 | Info | Reviewed | The Zoho provider is read-only: only `GET` requests are issued (`/accounts`, `/folders`, `/messages/view`, `originalmessage`). There is no send, move, delete or flag endpoint in the client. |
| AUD-38 | Info | Reviewed | Client id, client secret and refresh token are sealed as one AES-GCM blob per account. The access token is cached in memory only and renewed from the refresh token. |
| AUD-39 | Low | Fixed | Zoho responses are decoded into a fixed set of fields, and numbers/strings are accepted interchangeably (`jsonInt`/`jsonString`). A malformed or unexpected field therefore cannot abort a full sync. Response bodies are capped at 64 MiB. |
| AUD-40 | Low | Accepted | One refresh token grants access to exactly one mailbox. Zoho has no domain-wide delegation; the operator mints one token per mailbox in the same Self Client. Documented in README and UNRAID.md. |
| AUD-41 | Info | Reviewed | Requests are paced (120 ms) and 401/429/5xx are retried with `Retry-After` support, bounded to 5 attempts, with a 2-hour per-sync timeout. |
| AUD-42 | Info | Accepted | Transfers reject Zoho targets because APPEND requires IMAP. Export works on the local archive, so it is unaffected. |
| AUD-43 | Info | Reviewed | The API account id and folder ids are stored as plain identifiers; they are not secrets and cannot be used without the sealed credentials. |

## Method

- Manual review of every Go file, SQL migration, template and shell script.
- `go vet ./...`
- `go test ./...` — includes crypto, store, Maildir, the in-memory IMAP
  simulation and the complete setup/login/2FA/logout/CSRF HTTP flow.
- `govulncheck ./...`
- `gosec ./...`
- Dependency review (`go.mod`, `go.sum`).

## Threat model

| Asset | Threat |
|---|---|
| IMAP credentials | Database or appdata theft, log leakage, browser exfiltration |
| Mail archive | Ransomware, accidental deletion, unauthorized local access |
| Admin session | XSS, CSRF, session theft, brute force, phishing of TOTP |
| Host | Container escape, privilege escalation, resource exhaustion |
| Supply chain | Vulnerable Go modules, malicious dependency update |

Assumed deployment: a trusted LAN or VPN, a single administrator, Unraid with
`appdata` not exposed over SMB. The app is not designed to be exposed directly
to the public internet.

## Findings

| ID | Severity | Status | Finding and resolution |
|---|---|---|---|
| AUD-01 | Medium | Fixed | No request body limit allowed memory/CPU exhaustion. Added `http.MaxBytesReader` (2 MiB) and `MaxHeaderBytes` (64 KiB). File uploads will get a separate, larger limit in the import milestone. |
| AUD-02 | Medium | Fixed | Two concurrent first-run requests could create two admin rows. `CreateUser` now uses `INSERT ... WHERE NOT EXISTS (SELECT 1 FROM users)` and returns `ErrAlreadySetup`; the setup handler redirects to `/login`. Covered by a test. |
| AUD-03 | Low | Fixed | A TOTP code could be replayed during its 30-second window. The app now records `totp_last_step` and accepts a step only if it is newer (atomic `UPDATE ... WHERE totp_last_step < ?`). Covered by a test. |
| AUD-04 | Low | Fixed | Password input was unbounded. Argon2 now rejects inputs over 1024 bytes; verification returns `false` early. |
| AUD-05 | Low | Fixed | Login limiting was bound to IP + username, allowing username spraying. Added a per-IP bucket (20 attempts / 15 min) next to the per-account bucket (5 / 15 min). |
| AUD-06 | Low | Fixed | CSRF protection relied on tokens only. Unsafe requests now also reject a present `Origin` header that does not match the request host (or trusted `X-Forwarded-Host`). |
| AUD-07 | Low | Fixed | The SQLite database inherited the container umask and could be group-readable. It is now chmod `0600` after opening; `secrets.key` was already `0600`. |
| AUD-08 | Low | Fixed | HSTS was not sent behind TLS. Added `Strict-Transport-Security` when the request is HTTPS (direct or trusted proxy). |
| AUD-09 | Info | Fixed | An unused `otpURL` helper was removed. |
| AUD-10 | Info | Reviewed | The TOTP QR code is a `data:` URI and must bypass `html/template` URL filtering. It is generated server-side from the OTP key and never user-controlled; the template uses a narrowly scoped `safeURL` helper. |
| AUD-11 | Low | Accepted | `style-src 'unsafe-inline'` is required for a few inline style attributes. No user-controlled values are written into styles; templates escape data. Moving to classes is a future cleanup. |
| AUD-12 | Low | Accepted | Sessions have a fixed 12-hour lifetime and no idle timeout. Suitable for a single-admin LAN tool; a shorter TTL can be configured in code if needed. |
| AUD-13 | Low | Accepted | Rate-limit counters are in memory and reset on restart. A restart is an operator action; persistence is not required for the threat model. |
| AUD-14 | Info | Accepted | The app is single-admin with no roles. Multi-user support is out of scope. |
| AUD-15 | Info | Accepted | IMAP credentials are encrypted with a key stored in the same `appdata` folder. This enables unattended restarts and complete appdata backups, but an attacker with the whole folder has both key and ciphertext. Protect the folder and backups. |
| AUD-16 | Info | Accepted | The UI speaks plain HTTP. It is intended for LAN/VPN use; TLS belongs to a reverse proxy. The README and settings page warn about this. |
| AUD-17 | Info | Accepted | The entrypoint starts as root to apply PUID/PGID and perform a one-time recursive `chown` of `appdata`, then drops privileges with `su-exec`. The path is trusted and comes from the container configuration. |
| AUD-18 | Info | Accepted | Recovery codes are shown once and held in an encrypted, HttpOnly cookie for up to 10 minutes on the setup-complete page. They cannot be read by scripts. |
| AUD-19 | Info | Accepted | No WebAuthn/hardware key; TOTP is phishable. Recovery codes mitigate lockout. WebAuthn is a possible future addition. |
| AUD-20 | Info | Accepted | There is no persistent authentication audit log yet. Request logs include method, path, status and IP. |
| AUD-21 | Low | Fixed | Argon2 hashing could be parallelised without bound, allowing a burst of login attempts to exhaust memory. Hashing now passes through a 4-slot semaphore (≈256 MiB worst case). |
| AUD-22 | Info | Reviewed | `gosec` reported integer-conversion warnings for lengths already checked against `math.MaxUint32`; annotated with a justification instead of changing the proven-safe conversion. |

## Positive controls

- Argon2id (64 MiB, 3 iterations, 2 lanes) for password hashes, with at most
  four concurrent hashes to bound memory use.
- AES-256-GCM with random nonces and a version byte as AAD for credentials.
- Session tokens are 32 random bytes; only SHA-256 hashes are stored.
- Session ID rotation after the second factor.
- Recovery codes use keyed HMAC-SHA256 and are consumed atomically.
- CSRF tokens are per-session (or double-submit cookies for the login flow).
- Strict CSP, `frame-ancestors 'none'`, `nosniff`, `no-referrer`,
  `Permissions-Policy`, `Cross-Origin-Resource-Policy`, `noindex`.
- No external scripts, fonts, images or CDNs; HTMX is vendored.
- No mail bodies are rendered, so malicious HTML mail cannot execute in the UI.
- Syncs are read-only (`EXAMINE`) and use `BODY.PEEK`; no server-side writes.
- Archive paths are normalized and written atomically with owner-only
  permissions; sync concurrency and run time are bounded.
- All SQL uses placeholders.
- HTML templates use contextual auto-escaping.
- The container runs the app as an unprivileged PUID/PGID.
- Health endpoint does not leak configuration.

## Dependency scan

`govulncheck ./...` at v0.3.0: **no vulnerabilities found**. Dependencies are
`modernc.org/sqlite`, `pquerna/otp`, `golang.org/x/crypto` and
`emersion/go-imap/v2` (with `go-sasl`/`go-message`).

`gosec ./...` at v0.3.0: **0 findings** after the fixes above. The remaining
`#nosec` annotations are narrowly scoped and carry a reason in the code:

- `G124` on cookies: `Secure` is derived from TLS or a trusted proxy at runtime,
  which the scanner cannot evaluate statically.
- `G203` on `safeURL`: only the server-generated TOTP QR data URI uses it.
- `G304`/`G703` on file paths: paths are under `DATA_DIR`, use generated names
  or normalized slugs, and are never taken from user input.
- `G710` on redirects: only local, server-constructed dashboard routes.
- `G118` on the transfer goroutine: the background job must outlive the HTTP
  request; it has its own 2-hour timeout.
- `G117` on the pending-setup JSON: it is AES-GCM sealed before it is stored.
- `G115` on two integer conversions: the lengths are checked against
  `math.MaxUint32` immediately before the conversion.

## Accepted risks and deployment requirements

1. **Do not expose the UI directly to the internet.** Use a VPN, or a TLS
   reverse proxy with `TRUST_PROXY=1`.
2. **Protect `appdata`.** It contains the key and the encrypted credentials.
   Do not share it over SMB; keep backups encrypted.
3. **Use a strong, unique admin password** and store recovery codes offline.
4. **Keep the host and image updated.** Dependabot is configured for Go
   modules and Docker base images.
5. **Test restores.** A backup is only useful if it restores.

## Limitations

- v0.3.0 implements account management, pull-only sync, transfer and export.
  File import (EML/MBOX) and an in-app backup command are intentionally not
  implemented; use IMAP accounts for import and appdata backup for backups.
- The in-memory IMAP tests exercise the protocol path, including APPEND and
  dedupe, but a real provider (TLS, STARTTLS, unusual folder names) should be
  tested during deployment.
- The Docker image was not built on the audit workstation (Docker was
  unavailable); verify it with `docker compose build`.
- This is an internal review, not an external penetration test.

## Verification checklist

```bash
gofmt -l .          # must be empty
go vet ./...
go test ./...
govulncheck ./...
gosec ./...
docker compose build
```

Manual and automated checks performed:

- first-run wizard and QR code,
- login without 2FA code (rejected),
- TOTP login and recovery-code login,
- logout and session invalidation,
- CSRF rejection,
- foreign-Origin rejection,
- second admin creation rejected,
- in-memory IMAP connection test and folder listing,
- initial sync, incremental second sync and new-message pickup,
- account creation, folder selection and manual sync through the HTTP UI,
- transfer dry run, real APPEND and dedupe against the target folder,
- MBOX `From ` escaping, account ZIP entries and authenticated export
  downloads,
- transfer job page and status polling fragment,
- Zoho Mail API source against a live mailbox: account creation through the
  web form, folder discovery, 231-message first sync, idempotent second sync
  (0 new) and MBOX/ZIP/EML export of the API-archived messages.
