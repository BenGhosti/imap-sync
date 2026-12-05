# imap-sync

Self-hosted IMAP-Archiv, Sync und Import/Export für **Unraid**.

Ein Container, eine kleine Web-UI, mehrere IMAP-Konten, sichere
Zugangsdaten, lokal gespeicherte Mails und Transfer zwischen Postfächern.

> Status: Konzept / in Arbeit. Die Architektur und die offenen
> Entscheidungen stehen in [`docs/CONCEPT.md`](docs/CONCEPT.md).

## Schnellstart (geplant)

```yaml
services:
  imap-sync:
    image: ghcr.io/OWNER/imap-sync:latest
    container_name: imap-sync
    restart: unless-stopped
    ports:
      - "8080:8080"
    environment:
      PUID: 99
      PGID: 100
      UMASK: "002"
      TZ: Europe/Berlin
    volumes:
      - /mnt/user/appdata/imap-sync:/data
```

Beim ersten Start öffnet man `http://<unraid-ip>:8080`, legt den
Admin-Account an und richtet die 2FA ein.
