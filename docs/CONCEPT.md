# Konzept: imap-sync

**Ziel:** Ein Dienst (Docker Compose), der mehrere IMAP-Konten sicher
synchronisiert/archiviert, die Mails lokal im Unraid-`appdata` ablegt und
eine kleine, abgesicherte Web-UI für Konten, Sync, Suche sowie
Import/Export/Transfer bietet.

---

## 1. Architektur (Vorschlag)

**Ein Container, ein statisches Go-Binary, eingebettete UI.**

| Baustein | Entscheidung (Vorschlag) | Warum |
|---|---|---|
| Sprache | Go | statisches Binary, wenig RAM, `cgo-frei` möglich, ideal für Unraid |
| DB | SQLite (`modernc.org/sqlite`, pure Go) | kein extra Container, eine Datei im appdata |
| Web-UI | Go-Templates + HTMX + eigenes CSS, per `go:embed` eingebettet | kein Node/npm im Build nötig, lokal mit Go testbar, kleine Oberfläche |
| IMAP | `go-imap` (v2) | TLS, UID-basiert, gut wartbar |
| Mailablage | **Maildir** pro Konto/Ordner + SQLite-Index | eine Datei pro Mail, inkrementell, robust, andere Tools können mitlesen |
| Scheduler | Go-Ticker + DB-Zeitstempel | kein Cron im Container nötig |
| Auth | Argon2id + TOTP (RFC 6238) + Sessions | Passwort + 2FA wie gefordert |

Ein **Single-Container**-Setup ist für Unraid am angenehmsten: ein Image,
ein appdata-Ordner, keine externen Abhängigkeiten.

---

## 2. Datenlayout im appdata

```
/mnt/user/appdata/imap-sync/
├── imapsync.db              # SQLite: Konten, Ordner, Mail-Index, Settings
├── secrets.key              # 32 Byte, 0600 -> verschlüsselt IMAP-Passwörter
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
- **SQLite-Index** für UI: Betreff, Absender, Datum, Message-ID,
  Größe, Flags, UID/UIDVALIDITY, Pfad zur Maildatei.
- Kein Klartext-Passwort in DB oder Logs.

---

## 3. Sicherheit

### IMAP-Zugangsdaten
- AES-256-GCM; Key aus `secrets.key` (auto-generiert, `0600`, PUID/PGID).
- Optional zusätzlich mit **Master-Passwort** (Argon2id) umhüllt
  (dann muss beim Start entsperrt werden – schlecht für Unattended).
- Passwörter werden nie an die UI zurückgegeben, nur „gesetzt/ersetzen“.

### Web-UI
- Ersteinrichtung: Admin-Name, Passwort, TOTP-QR + Recovery-Codes.
- Login: Passwort → TOTP (Pflicht, wenn eingerichtet).
- Sessions: HttpOnly, `SameSite=Strict`, nur `Secure` hinter TLS,
  feste kurze Lebensdauer + „Logout überall“.
- CSRF-Token für alle schreibenden Requests.
- Rate-Limit + Lockout nach Fehlversuchen.
- Security-Header inkl. strikter CSP (keine externen CDNs).
- UI gedacht für LAN/VPN; TLS über vorhandenen Reverse Proxy
  (z. B. SWAG/NPM/Traefik) – Beispiel-Labels werden mitgeliefert.

### Sync-Sicherheit
- **Default: Pull-only.** Der Server wird beim reinen Sync nie verändert
  (keine Löschungen, keine Flag-Änderungen).
- Schreibende Aktionen nur explizit: Import, Export, **Transfer**
  (APPEND in Zielkonto) – jeweils mit Vorschau/Dry-Run und Log.

---

## 4. Funktionen

### Konten & Sync
- Mehrere IMAP-Konten (Host, Port, TLS, Benutzer, Passwort, optional
  OAuth später).
- Verbindungstest vor dem Speichern.
- Ordnerauswahl (alle / nur INBOX / Include-/Exclude-Liste).
- Sync-Intervall pro Konto + global, manueller „Jetzt syncen“-Button.
- Inkrementell über UIDVALIDITY/UID; erkennt neue Mails, verschiebt/
  löscht lokal nichts automatisch.
- Sync-Log mit Fortschritt, Dauer, Fehlern, Anzahl neuer Mails.

### Mail-UI
- Konten-/Ordnerbaum, Liste mit Suche/Filter (Absender, Betreff, Datum).
- Mail-Viewer (HTML in Sandbox, Remote-Inhalte standardmäßig blockiert),
  Anhänge herunterladen.
- Speicher-/Statistik-Anzeige pro Konto.

### Import / Export / Transfer
- **Export:** einzelne Mail (.eml), Ordner als `.mbox`/`.zip`,
  ganzes Konto als `.zip`.
- **Import:** `.eml`/`.mbox` in lokales Konto/Ordner.
- **Transfer:** lokal archivierte Mails in ein anderes IMAP-Konto
  bzw. einen Zielordner pushen (IMAP APPEND), mit:
  - Dedupe über `Message-ID` (+ Hash-Fallback),
  - Dry-Run/Vorschau, Auswahl nach Konto/Ordner/Zeitraum,
  - Fortschrittsanzeige und Ergebnisprotokoll.

---

## 5. Unraid-Spezifikationen

- Pfad: `/mnt/user/appdata/imap-sync` → Container `/data`
- Env: `PUID`, `PGID`, `UMASK`, `TZ`, `PORT`
- Port: `8080`
- `restart: unless-stopped`
- Healthcheck `/healthz`
- Entrypoint dropped Rechte auf PUID/PGID (kein Root im App-Prozess)
- Optional: `unraid/imap-sync.xml` Template für den Docker-Tab
- Compose-Beispiel + `.env.example`

---

## 6. Meilensteine

1. **Fundament:** Repo, Go-Projekt, Config, DB-Migrationen, Dockerfile,
   Compose, `.env.example`.
2. **Auth:** Setup-Wizard, Login, TOTP, Recovery-Codes, Sessions, CSRF,
   Rate-Limit.
3. **Konten:** CRUD, Credential-Verschlüsselung, Verbindungstest,
   Ordnerliste.
4. **Sync:** Engine, Scheduler, Fortschritt/Logs, Maildir-Ablage,
   SQLite-Index, UI.
5. **Mail-UI:** Liste, Suche, Viewer, Anhänge.
6. **Import/Export/Transfer:** EML/MBOX/ZIP + IMAP-APPEND mit Dedupe.
7. **Härtung:** Unraid-Template, Doku, Tests, Backup-Hinweise.

---

## 7. Offene Entscheidungen

Siehe die Fragen im Chat – u. a. Sync-Richtung, Verschlüsselungsmodell,
UI-Stack und Sprache.
