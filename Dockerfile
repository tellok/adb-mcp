# syntax=docker/dockerfile:1
# Each image bundles a static AOSP-rebuilt adb built from the same platform-tools
# version used as the release version. Both linux/amd64 and linux/arm64 are
# published, so the image runs natively on OpenWrt aarch64.
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS adapter
ARG TARGETOS
ARG TARGETARCH
ARG ADB_VERSION=dev
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN set -eu; \
    CGO_ENABLED=0 go test ./...; \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X main.version=$ADB_VERSION" -o /out/adb-mcp .

FROM --platform=$BUILDPLATFORM alpine:3.23 AS upstream
ARG TARGETARCH
ARG ADB_VERSION
ARG ADB_SHA256
RUN apk add --no-cache ca-certificates curl unzip
COPY scripts/fetch-adb.sh /fetch-adb.sh
RUN set -eu; \
    case "$TARGETARCH" in amd64) arch=x86_64 ;; arm64) arch=aarch64 ;; \
      *) echo "unsupported arch: $TARGETARCH" >&2; exit 1 ;; esac; \
    printf '%s' "$ADB_VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; \
    sh /fetch-adb.sh "$ADB_VERSION" "$arch" /out "$ADB_SHA256"

FROM scratch
ARG ADB_VERSION=dev
LABEL org.opencontainers.image.source="https://github.com/tellok/adb-mcp" \
      org.opencontainers.image.version="$ADB_VERSION" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.description="MCP adapter with static adb $ADB_VERSION from AOSP sources; every native adb command and parameter is exposed without filtering"
COPY --from=adapter /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=adapter /out/adb-mcp /usr/local/bin/adb-mcp
COPY --from=upstream /out/adb /usr/local/bin/adb
COPY LICENSE /licenses/adapter-LICENSE
ENV HOME=/data \
    ADB_MCP_BIN=/usr/local/bin/adb
EXPOSE 8080
USER 65532:65532
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/adb-mcp"]
