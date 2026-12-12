# syntax=docker/dockerfile:1

# ---- build -----------------------------------------------------------------
FROM golang:1.27-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=
RUN VERSION="${VERSION:-$(cat VERSION)}" && \
    CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/imap-sync ./cmd/imap-sync

# ---- runtime ---------------------------------------------------------------
FROM alpine:3.25

RUN apk add --no-cache ca-certificates tzdata su-exec

COPY --from=build /out/imap-sync /usr/local/bin/imap-sync
COPY docker/entrypoint.sh /entrypoint.sh
RUN chmod 0755 /entrypoint.sh

ENV DATA_DIR=/data \
    PORT=8080 \
    PUID=99 \
    PGID=100 \
    UMASK=002 \
    TZ=Europe/Berlin

VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${PORT}/healthz" >/dev/null || exit 1

ENTRYPOINT ["/entrypoint.sh"]
