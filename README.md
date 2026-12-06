# adb-mcp

An MCP adapter that bundles a static `adb` rebuilt from AOSP sources and exposes every command and parameter that `adb` supports, without an allowlist, denylist, command rewriting or argument filtering.

The adapter does not configure or replace an ADB connection. It runs the bundled `adb` in the environment it is given. `ADB_MCP_BIN` can override the executable if needed.

## Tools

| Tool | Purpose |
| --- | --- |
| `adb` | Raw argv passthrough. `args` is passed to `adb` verbatim. This is authoritative for every command, flag, syntax and undocumented command. |
| `adb_<command>` | One tool per command discovered from the installed `adb help` output (for example `adb_shell`, `adb_install`, `adb_forward`, `adb_global_options`). Each includes the native usage text, parsed flag descriptions, a typed `flags` object, and the same verbatim `args` escape hatch. |
| `adb_help` / `adb_version` / `adb_devices` | Convenience wrappers for `adb help`, `adb version` and `adb devices -l`. |

Every tool accepts:

- `args`: array of strings, passed verbatim after the command;
- `flags`: optional object of native flags (unknown keys are still passed through);
- `input`: optional UTF-8 stdin;
- `timeout_ms`: optional timeout, 1–600000 ms, default 45000.

Results contain `exit_code`, `stdout`, `stdout_encoding` (`utf-8` or `base64`), `stderr`, `truncated` and an optional `error`. Output is capped, and values of known secret environment variables are replaced with `[REDACTED]`.

The generated command tools are discoverability shortcuts derived from `adb help` at runtime. They never narrow what `adb` can do: any command, flag or parameter can always be sent through the `adb` tool, including commands absent from `adb help`.

## Versioning

The release version is the **platform-tools version of the bundled adb**. A release named `v37.0.0` bundles adb 37.0.0; `adb --version` and `adb-mcp --version` report the same number.

The binary comes from [lzhiyong/android-sdk-tools](https://github.com/lzhiyong/android-sdk-tools), which rebuilds AOSP platform-tools as statically linked Linux binaries for both `aarch64` and `x86_64`. Its release tag equals the platform-tools version. Google itself publishes only an x86-64 Linux adb, so this source is what makes a native `linux/arm64` image (for OpenWrt aarch64) possible.

`scripts/fetch-adb.sh <version> <arch> <output-dir> [sha256]` downloads one release asset, optionally verifies the GitHub digest, and checks that the binary's `adb version` output reports the pinned version. No device, serial, address, token or screenshot is involved.

## Running

Stdio is the default transport:

```sh
./adb-mcp                       # newline-delimited JSON-RPC on stdin/stdout
./adb-mcp --version             # prints the bundled adb version
```

No device address, serial or socket path is hardcoded. `ADB_MCP_BIN` selects an alternative executable; when unset, the bundled `/usr/local/bin/adb` is used in the image.

For Streamable HTTP, use `./adb-mcp --http`. It serves `POST /mcp` and requires `ADB_MCP_HTTP_TOKEN` (at least 32 non-whitespace characters). `ADB_MCP_ALLOWED_ORIGIN` may pin one exact HTTP(S) origin, and `PORT` defaults to 8080. Only one tool call runs at a time; concurrent calls receive HTTP 429.

## Container image

Image: `ghcr.io/tellok/adb-mcp:<version>` (linux/amd64 and linux/arm64). The `linux/arm64` image runs natively on OpenWrt aarch64.

The image bundles the static adb; no runtime mount or sidecar is required. Environment variables that adb understands (for example `ADB_SERVER_SOCKET` or `ANDROID_SERIAL`) are passed through to the child process. Do not put secret values into image labels, build arguments or release assets.

```sh
docker run --rm -i ghcr.io/tellok/adb-mcp:latest
```

## Publishing

- **Daily schedule** checks the latest [android-sdk-tools](https://github.com/lzhiyong/android-sdk-tools) release. If its version has not been published here, the pipeline builds and releases it automatically.
- **Manual dispatch** can set `version` to build a specific older platform-tools version, and `rebuild: true` to replace an existing release. An unknown upstream version fails fast.

Each release builds native amd64 and arm64 images, verifies the bundled adb reports the target version, runs a stdio smoke test on each native runner, pushes untagged images by digest, creates a multi-arch manifest tagged with the version and `latest`, and attaches `catalog/adb.yaml`. Repository sources, image layers, CI logs and release attachments contain no token, device serial, real internal address or screenshot.

## Development

```sh
go test ./...
go vet ./...
go build -o /tmp/adb-mcp .
python3 scripts/smoke.py --binary /tmp/adb-mcp --version dev
sh scripts/fetch-adb.sh 37.0.0 aarch64 /tmp/adb-dist <sha256>
```

The smoke test uses a synthetic `adb` stub: no real device, serial, address, credential or screenshot is involved.

Pinned versions: Go toolchain in `go.mod`, `golang:1.25-alpine` / `alpine:3.23` in the Dockerfile, and full commit SHAs for all GitHub Actions in the workflows.

## License

MIT — see [LICENSE](LICENSE). The bundled adb is built from AOSP sources; see the upstream project for its licenses.
