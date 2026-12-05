# Backup & Restore

Everything imap-sync needs to start again lives in **one** folder:

```
/mnt/user/appdata/imap-sync/
├── imapsync.db
├── secrets.key
├── accounts/
├── import/        (temporary)
├── export/        (temporary)
└── logs/          (not critical)
```

A backup of this folder contains the accounts, encrypted IMAP credentials, the
key, the metadata index and the mail files themselves.

## What happens if something is missing?

| File | Consequence |
|---|---|
| `accounts/` | Mail is gone (Maildir). Restore from an older backup. |
| `imapsync.db` | Index, accounts and sync state are gone. Mail remains on disk, but the UI no longer knows it. |
| `secrets.key` | Stored IMAP passwords can no longer be decrypted. Mail remains readable; accounts must be recreated. |
| `export/`, `import/` | Not critical, temporary. |

Storing `secrets.key` separately from the rest is dangerous: without the key
the credentials are lost. Back up the complete folder, including the key, to a
safe location.

## Recommended strategy (Unraid)

1. **Local:** the Unraid appdata backup plugin or a small script. For a
   consistent SQLite copy, stop the container briefly:
   ```bash
   docker stop imap-sync
   rsync -a /mnt/user/appdata/imap-sync/ /mnt/user/backup/imap-sync/
   docker start imap-sync
   ```
   Maildir files are append-only and safe to copy while running; only the
   database should not be copied mid-transaction.

2. **Offsite:** encrypted with restic or borg to another NAS or cloud target.
   Keep the restic/borg key **off** the Unraid server.
   ```bash
   restic -r sftp:backup-host:/imap-sync backup /mnt/user/appdata/imap-sync
   ```

3. **3-2-1:** three copies, two media, one offsite.

4. **Test restores:** restore a folder at least once a year and start the
   container from it.

## Restore

```bash
docker stop imap-sync
mv /mnt/user/appdata/imap-sync /mnt/user/appdata/imap-sync.old
rsync -a /mnt/user/backup/imap-sync/ /mnt/user/appdata/imap-sync/
chown -R 99:100 /mnt/user/appdata/imap-sync   # adjust PUID/PGID
docker start imap-sync
```

Sign in again in the browser. The admin account, 2FA settings and sessions come
from the database.

## No in-app backup command

imap-sync deliberately has no backup command. The Unraid appdata backup (or a
stopped-container copy) is the supported strategy, so there is no second backup
path with its own retention and encryption rules to maintain.
