# Security policy

## Supported versions

| Version | Supported |
|---|---|
| 0.1.x | Yes (pre-release) |

## Reporting a vulnerability

Please **do not open a public issue** for security problems.

Use GitHub's private vulnerability reporting:

<https://github.com/BenGhosti/imap-sync/security/advisories/new>

Include:

- affected version or commit,
- a description of the issue and its impact,
- steps to reproduce or a proof of concept,
- any suggested fix.

You will get an acknowledgement as soon as possible. Please allow time for a
fix before public disclosure.

## Scope

In scope:

- authentication, TOTP and recovery codes,
- session and CSRF handling,
- credential encryption and key handling,
- SQLite queries and template rendering,
- container entrypoint and privilege dropping,
- request handling and denial-of-service limits.

Out of scope for v0.1.0:

- IMAP account handling, message parsing, import/export and transfer (not yet
  implemented),
- vulnerabilities in the host, Docker, Unraid or the reverse proxy,
- attacks that require root on the host or full control of `appdata`.

## Deployment assumptions

imap-sync is designed for a trusted LAN or VPN. Do not expose it directly to
the public internet. Put a TLS reverse proxy in front and set
`TRUST_PROXY=1`, or use a VPN.

`appdata` contains the encryption key and the encrypted credentials. Protect
it and encrypt backups.

See [docs/SECURITY-AUDIT.md](docs/SECURITY-AUDIT.md) for the current review.
