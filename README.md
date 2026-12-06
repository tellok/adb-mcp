# adb-mcp

An MCP adapter around the **native `adb` executable**. It exposes every command and parameter that the installed `adb` supports, without an allowlist, denylist, command rewriting or argument filtering.

The adapter does not install, configure or replace an ADB connection. It simply runs the `adb` binary it is given, in the environment it is given.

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

## Running

Stdio is the default transport:

```sh
go build -o adb-mcp .
./adb-mcp                       # speaks newline-delimited JSON-RPC on stdin/stdout
./adb-mcp --version
```

The executable to run is selected by `ADB_MCP_BIN`; when unset, `adb` is resolved from `PATH`. No device address, serial or socket path is hardcoded.

For Streamable HTTP, use `./adb-mcp --http`. It serves `POST /mcp` and requires `ADB_MCP_HTTP_TOKEN` (at least 32 non-whitespace characters). `ADB_MCP_ALLOWED_ORIGIN` may pin one exact HTTP(S) origin, and `PORT` defaults to 8080. Only one tool call runs at a time; concurrent calls receive HTTP 429.

## Container image

Image: `ghcr.io/tellok/adb-mcp:<version>` (linux/amd64 and linux/arm64).

The image **does not bundle `adb`**. Mount a native adb executable into the container and point `ADB_MCP_BIN` at it, or run the stdio binary directly on a host that already has `adb`. This keeps the adapter version independent of platform-tools and avoids baking any device-specific material into an image layer.

Example with a bind mount:

```sh
docker run --rm -i \
  -v /path/to/native/adb:/usr/local/bin/adb:ro \
  -e ADB_MCP_BIN=/usr/local/bin/adb \
  ghcr.io/tellok/adb-mcp:latest
```

The same environment variables that the native adb needs (for example `ADB_SERVER_SOCKET` or `ANDROID_SERIAL`) are passed through to the child process. Do not put secret values into image labels, build arguments or release assets.

## Development

```sh
go test ./...
go vet ./...
go build -o /tmp/adb-mcp .
python3 scripts/smoke.py --binary /tmp/adb-mcp --version dev
```

The smoke test uses a synthetic `adb` stub: no real device, serial, address, credential or screenshot is involved.

Pinned versions: Go toolchain in `go.mod`, `golang:1.25-alpine` and `alpine:3.23` in the Dockerfile, and full commit SHAs for all GitHub Actions in the workflows.

## Publishing

Pushing a `vX.Y.Z` tag, or dispatching the workflow with a `version` input, runs the publish pipeline. It builds native amd64 and arm64 images, smoke-tests the packaged adapter binary on each native runner, pushes untagged images by digest, creates a multi-arch manifest tagged with the version and `latest`, and attaches `catalog/adb.yaml` to the GitHub Release.

Repository sources, image layers, CI logs and release attachments contain no token, device serial, real internal address or screenshot.

## License

MIT — see [LICENSE](LICENSE).
