# Backup & Restore

Alles, was imap-sync zum Wiederanlaufen braucht, liegt in **einem** Ordner:

```
/mnt/user/appdata/imap-sync/
├── imapsync.db
├── secrets.key
├── accounts/
├── import/        (temporär)
├── export/        (temporär)
└── logs/          (nicht kritisch)
```

Ein Backup dieses Ordners enthält also Konten, verschlüsselte IMAP-Zugänge,
den Schlüssel, den Mail-Index und die Mails selbst.

## Was passiert, wenn etwas fehlt?

| Datei | Verlust bedeutet |
|---|---|
| `accounts/` | Mails sind weg (Maildir). Aus einem älteren Backup wiederherstellbar. |
| `imapsync.db` | Index, Konten, Sync-Stände weg. Mails liegen weiterhin als Maildir vor, die UI kennt sie aber nicht mehr. |
| `secrets.key` | IMAP-Passwörter in der DB sind nicht mehr entschlüsselbar. Mails bleiben lesbar, Konten müssen neu angelegt werden. |
| `export/`, `import/` | unkritisch, temporär |

`secrets.key` **getrennt** vom Rest zu sichern ist gefährlich: ohne Key sind
die Zugangsdaten verloren. Am einfachsten sichert man den kompletten Ordner
inklusive Key an einen sicheren Ort.

## Empfohlene Strategie (Unraid)

1. **Lokal:** Unraid-„Appdata Backup“-Plugin oder ein eigenes Skript.
   Für eine konsistente SQLite-Kopie den Container kurz stoppen:
   ```bash
   docker stop imap-sync
   rsync -a /mnt/user/appdata/imap-sync/ /mnt/user/backup/imap-sync/
   docker start imap-sync
   ```
   Die Maildir-Dateien sind append-only und auch im laufenden Betrieb
   kopierbar; nur die DB sollte nicht mitten in einer Transaktion kopiert
   werden.

2. **Offsite:** verschlüsselt mit restic/borg auf ein NAS oder in die Cloud.
   Den restic-/borg-Key **nicht** auf demselben Unraid-Server aufbewahren.
   ```bash
   restic -r sftp:backup-host:/imap-sync backup /mnt/user/appdata/imap-sync
   ```

3. **3-2-1:** drei Kopien, zwei Medien, eine außer Haus.

4. **Restore testen:** mindestens einmal im Jahr einen Ordner
   wiederherstellen und den Container damit starten.

## Restore

```bash
docker stop imap-sync
mv /mnt/user/appdata/imap-sync /mnt/user/appdata/imap-sync.old
rsync -a /mnt/user/backup/imap-sync/ /mnt/user/appdata/imap-sync/
chown -R 99:100 /mnt/user/appdata/imap-sync   # PUID/PGID anpassen
docker start imap-sync
```

Danach im Browser anmelden. Der Admin-Account, die 2FA-Einstellungen und die
Sessions kommen aus der DB mit.

## Geplante Ergänzung

Ein `imap-sync backup`-Kommando (SQLite `VACUUM INTO` + optional ZIP der
Maildirs) ist für einen späteren Meilenstein vorgesehen, damit man die DB
auch im laufenden Betrieb konsistent sichern kann.
