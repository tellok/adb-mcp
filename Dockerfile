# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS adapter
ARG TARGETOS
ARG TARGETARCH
ARG ADB_MCP_VERSION=dev
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN set -eu; \
    CGO_ENABLED=0 go test ./...; \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X main.version=$ADB_MCP_VERSION" -o /out/adb-mcp .

FROM alpine:3.23
RUN apk add --no-cache ca-certificates \
    && addgroup -S -g 65532 adbmcp \
    && adduser -S -D -H -u 65532 -G adbmcp -h /data adbmcp \
    && mkdir -p /data && chown 65532:65532 /data
ARG ADB_MCP_VERSION=dev
LABEL org.opencontainers.image.source="https://github.com/tellok/adb-mcp" \
      org.opencontainers.image.version="$ADB_MCP_VERSION" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.description="MCP adapter that exposes every native adb command and parameter without filtering"
COPY --from=adapter /out/adb-mcp /usr/local/bin/adb-mcp
COPY LICENSE /licenses/adapter-LICENSE
ENV HOME=/data
EXPOSE 8080
USER 65532:65532
WORKDIR /data
ENTRYPOINT ["/usr/local/bin/adb-mcp"]
