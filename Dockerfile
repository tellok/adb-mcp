# syntax=docker/dockerfile:1
# The image bundles adb from Alpine's signed `android-tools-adb` package.
# apk validates the package signature against Alpine's official signing key.
# adb is dynamically linked, so the runtime is Alpine. Both linux/amd64 and
# linux/arm64 are published; the arm64 image runs natively on OpenWrt aarch64.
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

FROM alpine:edge
ARG ADB_VERSION=dev
RUN set -eu; \
    printf '%s' "$ADB_VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+_p[0-9]+-r[0-9]+$'; \
    printf 'https://dl-cdn.alpinelinux.org/alpine/edge/main\nhttps://dl-cdn.alpinelinux.org/alpine/edge/community\n' \
      > /etc/apk/repositories; \
    apk add --no-cache "android-tools-adb=$ADB_VERSION" ca-certificates \
    && addgroup -S -g 65532 adbmcp \
    && adduser -S -D -H -u 65532 -G adbmcp -h /data adbmcp \
    && mkdir -p /data && chown 65532:65532 /data
COPY scripts/fetch-adb.sh /fetch-adb.sh
RUN set -eu; \
    sh /fetch-adb.sh "$ADB_VERSION" "$(apk --print-arch)" /out; \
    rm -f /fetch-adb.sh
LABEL org.opencontainers.image.source="https://github.com/tellok/adb-mcp" \
      org.opencontainers.image.version="$ADB_VERSION" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.description="MCP adapter with Alpine-signed adb $ADB_VERSION; every native adb command and parameter is exposed without filtering"
COPY --from=adapter /out/adb-mcp /usr/local/bin/adb-mcp
COPY LICENSE /licenses/adapter-LICENSE
ENV HOME=/data \
    ADB_MCP_BIN=/usr/bin/adb
EXPOSE 8080
USER 65532:65532
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/adb-mcp"]
