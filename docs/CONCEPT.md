# Konzept: imap-sync

**Ziel:** Ein Dienst (Docker Compose), der mehrere IMAP-Konten sicher
synchronisiert/archiviert, die Mails lokal im Unraid-`appdata` ablegt und
eine kleine, abgesicherte Web-UI für Konten, Sync, Suche sowie
Import/Export/Transfer bietet.

---

## 1. Entscheidungen (Stand jetzt)

| Thema | Entscheidung |
|---|---|
| Stack | **Go** + Go-Templates + **HTMX**, alles per `go:embed` im Binary |
| Container | **ein** Container, SQLite (pure Go), kein Node/npm im Build |
| Sync | **Pull-only** Archiv. Server wird beim Sync nie verändert |
| Mailablage | **Maildir** pro Konto/Ordner + SQLite-Index |
| UI-Sprache | **Englisch** |
| Login | Benutzername + Passwort + **TOTP (Authenticator-App)** |
| IMAP-Auth | **Benutzer + Passwort** (OAuth später möglich) |
| Mail-Viewer | **kein Viewer** – nur Verwaltung/Metadaten (kleinere Angriffsfläche) |
| Transfer | lokal → anderes IMAP-Konto (APPEND) + EML/MBOX-Export/Import |
| Netz | **HTTP im LAN**, kein TLS im Container (VPN/Reverse-Proxy später) |
| Maßstab | 5–10 Konten, 100k–500k Mails (FTS5, Pagination, Batch-Inserts) |
| Secrets | Key-Datei in `appdata` (Backup von appdata = alles drin). Optionales Master-Passwort **später** |

> **Wichtig LAN/HTTP:** Login-Passwort und Session laufen unverschlüsselt
> durchs LAN. Für Fernzugriff bitte VPN oder später TLS via Reverse Proxy.
> Die App erkennt `X-Forwarded-Proto`, damit `Secure`-Cookies künftig
> automatisch funktionieren.

---

## 2. Architektur

Ein statisches Go-Binary mit eingebetteter UI, SQLite und Maildir.

```
┌─────────────────────────────────────────────────────────────┐
│ Container (PUID/PGID, /data, Port 8080)                     │
│                                                             │
│  HTTP-Server ── Auth (Argon2id, TOTP, Sessions, CSRF)       │
│       │                                                     │
│       ├── Web-UI (HTMX, Go-Templates, embedded)             │
│       ├── Account-Verwaltung ── AES-256-GCM Credentials     │
│       ├── Sync-Engine (go-imap/v2, Pull-only)               │
│       ├── Scheduler (pro Konto Intervall)                   │
│       ├── Import/Export/Transfer (EML/MBOX/ZIP + APPEND)    │
│       └── SQLite (Metadaten, Index, Sync-Logs)              │
│                                                             │
│  /data = /mnt/user/appdata/imap-sync                        │
└─────────────────────────────────────────────────────────────┘
```

**Warum so:** Ein Container ist auf Unraid am pflegeleichtesten. Go liefert
ein statisches Binary mit wenig RAM. HTMX + Go-Templates brauchen keinen
Node-Build, die UI bleibt klein und lokal testbar. Maildir ist robust,
inkrementell sicherbar und notfalls mit anderen Tools lesbar.

---

## 3. Datenlayout im appdata

```
/mnt/user/appdata/imap-sync/
├── imapsync.db              # SQLite: User, Konten, Ordner, Mail-Index, Logs
├── secrets.key              # 32 Byte, 0600 -> verschlüsselt IMAP-Passwörter
├── sessions.key             # 32 Byte, 0600 -> signiert/verschlüsselt Cookies
├── accounts/
│   └── <account-slug>/
│       └── mail/
│           └── <folder-slug>/          # Maildir
│               ├── cur/
│               ├── new/
│               └── tmp/
├── import/                  # hochgeladene EML/MBOX (temporär)
├── export/                  # erzeugte Exporte (temporär, aufräumbar)
└── logs/
    └── imap-sync.log
```

- **Maildir**, weil: atomare Zustellung, keine Korruption bei Abbruch,
  ein File = eine Mail, einfache inkrementelle Sicherung.
- **SQLite-Index** für Dedupe und Auswahl: Betreff, Absender, Datum,
  Message-ID, Größe, Flags, UID/UIDVALIDITY, Pfad zur Maildatei. Die UI zeigt
  daraus nur Statistiken und Filter, keine Mail-Liste und keinen Inhalt.
- Kein Klartext-Passwort in DB oder Logs.
- Alles, was zum Wiederanlaufen nötig ist, liegt in `appdata`.

---

## 4. Sicherheit

### IMAP-Zugangsdaten
- AES-256-GCM; Key aus `secrets.key` (auto-generiert, `0600`, PUID/PGID).
- Key + DB liegen beide im appdata → ein appdata-Backup genügt.
- Passwörter werden nie an die UI zurückgegeben, nur „gesetzt/ersetzen“.
- Optionales Master-Passwort als zusätzliche Hülle: **später**.

### Web-UI
- Ersteinrichtung: Admin-Name, Passwort, TOTP-QR + Recovery-Codes.
- Login: Passwort → TOTP (Pflicht).
- Sessions: HttpOnly, `SameSite=Strict`, server-seitig, ID-Rotation
  beim Login; `Secure` automatisch hinter TLS (`X-Forwarded-Proto`).
- CSRF-Token für alle schreibenden Requests.
- Rate-Limit + Lockout nach Fehlversuchen.
- Security-Header inkl. strikter CSP (keine externen CDNs).
- **Kein Mail-Viewer** → kein HTML-Rendering fremder Mails im Browser.
- Nur LAN/VPN; TLS später über vorhandenen Reverse Proxy.

### Sync-Sicherheit
- **Pull-only.** Keine Löschungen, keine Flag-Änderungen am Server.
- Schreibende Aktionen nur explizit: Import, Export, **Transfer**
  (APPEND in Zielkonto) – jeweils mit Vorschau/Dry-Run und Log.
- Löscht eine Mail serverseitig, bleibt das lokale Archiv erhalten.

---

## 5. Funktionen

### Konten & Sync
- Mehrere IMAP-Konten (Host, Port, Implicit TLS / STARTTLS, Benutzer,
  Passwort).
- Verbindungstest lädt die Ordnerliste; Auswahl per Checkbox, INBOX ist
  vorausgewählt.
- Sync-Intervall pro Konto + global; der **erste Sync wird manuell** per
  Button gestartet.
- Inkrementell über UIDVALIDITY/UID; erkennt neue Mails.
- Sync-Log mit Fortschritt, Dauer, Fehlern, Anzahl neuer Mails.
- Parallele Syncs begrenzt (Default 2), pro Konto nie parallel.

### Auswahl ohne Mail-Liste
- Keine Mail-Liste und kein Viewer in der UI.
- Dashboard zeigt Anzahl, Speicher und letzten Sync.
- Transfer/Export wählt nach **Konto, Ordner und Zeitraum** aus.
- Der SQLite-Index dient Dedupe, Statistiken und der Auswahl, nicht der
  Anzeige von Inhalten.

### Import / Export / Transfer
- **Export:** Ordner/Konto als `.mbox`/`.zip`, einzelne `.eml`.
- **Import:** `.eml`/`.mbox` in lokales Konto/Ordner.
- **Transfer:** lokal archivierte Mails per IMAP APPEND in ein anderes
  Konto/einen Zielordner pushen, mit:
  - Dedupe über `Message-ID` (+ SHA-256-Fallback),
  - Dry-Run/Vorschau, Auswahl nach Konto/Ordner/Zeitraum,
  - Fortschrittsanzeige und Ergebnisprotokoll.

---

## 6. Unraid-Spezifikationen

- Pfad: `/mnt/user/appdata/imap-sync` → Container `/data`
- Env: `PUID`, `PGID`, `UMASK`, `TZ`, `PORT`, `DATA_DIR`
- Port: `8080`
- `restart: unless-stopped`
- Healthcheck `/healthz`
- Entrypoint setzt Rechte auf PUID/PGID (App läuft nicht als Root)
- Compose mit Unraid-Pfaden; Image wird lokal per `docker compose build`
  gebaut (kein GHCR-Paket nötig)
- `.env.example`

---

## 7. Meilensteine

1. ~~**Fundament:** Go-Projekt, Config, DB-Migrationen, Dockerfile,
   Compose, `.env.example`, Healthcheck.~~ ✅
2. ~~**Auth:** Setup-Wizard, Login, TOTP, Recovery-Codes, Sessions, CSRF,
   Rate-Limit.~~ ✅
3. **Konten:** CRUD, Credential-Verschlüsselung, Verbindungstest mit
   Ordner-Checkboxen. ← als Nächstes
4. **Sync:** Engine, Scheduler, Fortschritt/Logs, Maildir-Ablage,
   SQLite-Index.
5. **Statistiken & Auswahl:** Dashboard-Zahlen, Transfer/Export nach
   Konto/Ordner/Zeitraum.
6. **Import/Export/Transfer:** EML/MBOX/ZIP + IMAP-APPEND mit Dedupe.
7. **Härtung:** Compose/Unraid, Doku, Tests, Backup-Hinweise.

Backup-Hinweise: [`BACKUP.md`](BACKUP.md).

---

## 8. UI-Seiten (Entwurf)

- `/setup` – Ersteinrichtung inkl. QR-Code + Recovery-Codes
- `/login`, `/login/2fa`
- `/` – Dashboard: Konten-Karten, letzter Sync, „Sync now“
- `/accounts` – Liste + „Add account“
- `/accounts/:id` – Einstellungen, Ordnerauswahl, Test, Sync-Log
- `/transfer` – Quelle/Ziel wählen, Dry-Run, Start
- `/tools` – Import/Export
- `/settings` – Passwort ändern, 2FA neu einrichten, Sessions, Logs

Design: dunkles, ruhiges Dashboard, Sidebar, Karten, klare Tabellen,
HTMX für Teil-Updates ohne Full-Page-Reload.
