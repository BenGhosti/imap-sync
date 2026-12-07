# v0.4.2 — Zoho setup helper

Documentation and tooling release. The application binary is identical to
v0.4.1 apart from the version string.

## Included

- **`scripts/zoho-token.ps1`** — Windows helper for the Zoho setup:
  - picks the newest `self_client*.json` from `Downloads` (or `-JsonPath`),
  - uses the grant code inside it when it is still valid, otherwise asks for one,
  - exchanges it for a refresh token and **verifies** it against
    `GET /api/accounts`,
  - writes data centre, client id, client secret and refresh token to
    `Downloads\zoho-access.txt` (ACL restricted to the current user),
  - copies the refresh token to the clipboard,
  - masks secrets on the console, so nothing leaks into terminals or logs.
- README and `docs/UNRAID.md` now point to the script.

## Upgrade

Nothing to rebuild if you are on v0.4.1. If you are setting up a Zoho account,
pull and use the script:

```bash
cd /mnt/user/appdata/imap-sync-src
git pull
```

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\zoho-token.ps1 -DataCentre eu
```

## Notes

- The script needs PowerShell 5.1+ and only touches Windows paths by default;
  on Linux the `curl` one-liner from the README does the same exchange.
- v0.4.0/v0.4.1 remain valid for the application itself.
