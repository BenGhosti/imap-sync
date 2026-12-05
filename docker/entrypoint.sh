#!/bin/sh
set -eu

PUID="${PUID:-99}"
PGID="${PGID:-100}"
UMASK="${UMASK:-002}"
DATA_DIR="${DATA_DIR:-/data}"
export DATA_DIR

umask "$UMASK"

if [ "$(id -u)" = "0" ]; then
    mkdir -p "$DATA_DIR"
    # Keep the root directory writable for the app user even when the marker
    # already matches (e.g. after restoring an appdata backup).
    chown "$PUID:$PGID" "$DATA_DIR" 2>/dev/null || true

    # Recursive chown on a large Maildir is expensive, so only do it when the
    # configured owner actually changes. The marker lives in appdata.
    marker="$DATA_DIR/.owner"
    current=""
    if [ -f "$marker" ]; then
        current="$(cat "$marker" 2>/dev/null || true)"
    fi
    if [ "$current" != "$PUID:$PGID" ]; then
        echo "imap-sync: setting ownership of $DATA_DIR to $PUID:$PGID (one-time)"
        chown -R "$PUID:$PGID" "$DATA_DIR"
        printf '%s' "$PUID:$PGID" >"$marker"
        chown "$PUID:$PGID" "$marker"
    fi

    exec su-exec "$PUID:$PGID" /usr/local/bin/imap-sync "$@"
fi

exec /usr/local/bin/imap-sync "$@"
