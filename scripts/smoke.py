#!/usr/bin/env python3
"""Stdio smoke test for adb-mcp using a synthetic native adb stub.

No real device, serial, address, credential or screenshot is involved.
"""

import argparse
import json
import os
import stat
import subprocess
import sys
import tempfile

HELP_TEXT = """Android Debug Bridge version SMOKE

global options:
 -s SERIAL                use device with given serial
 -P PORT                  port of adb server

general commands:
 devices [-l]             list connected devices
 help                     show this help message
 version                  show version num

networking:
 connect HOST[:PORT]      connect to a device via TCP/IP
 forward --list           list all forward socket connections

shell:
 shell [-e ESCAPE] [-n] [-Tt] [-x] [COMMAND...]
     run remote shell command
     -n: don't read from stdin

app installation:
 install [-lrtsdg] PACKAGE
     push a single package and install it

scripting:
 get-state                print offline or device
 reboot [bootloader]      reboot the device

debugging:
 logcat                   show device log
"""

STUB = r"""#!/bin/sh
if [ "$1" = "help" ]; then
  cat "$ADB_MCP_TEST_HELP"
  exit 0
fi
if [ "$1" = "version" ]; then
  printf 'Android Debug Bridge version SMOKE\n'
  exit 0
fi
printf 'ARGV'
for a in "$@"; do printf ' <%s>' "$a"; done
printf '\n'
"""


def rpc(proc, ident, method, params):
    message = {
        "jsonrpc": "2.0",
        "id": ident,
        "method": method,
        "params": params,
    }
    proc.stdin.write(json.dumps(message) + "\n")
    proc.stdin.flush()
    line = proc.stdout.readline()
    if not line:
        raise RuntimeError("adapter closed stdout before responding")
    response = json.loads(line)
    if response.get("id") != ident:
        raise RuntimeError("mismatched JSON-RPC id")
    if "error" in response:
        raise RuntimeError("JSON-RPC error: %r" % (response["error"],))
    return response["result"]


def check(condition, message):
    if not condition:
        raise RuntimeError(message)


def stdout_of(result):
    return json.loads(result["content"][0]["text"])["stdout"]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", default="./adb-mcp")
    parser.add_argument("--version", default="dev")
    parser.add_argument("--bundled-adb", default="")
    args = parser.parse_args()

    if args.bundled_adb:
        # Drop the APK revision and match the optional upstream patch suffix.
        import re
        match = re.fullmatch(r"(\d+\.\d+\.\d+(?:_p\d+)?)-r\d+", args.version)
        check(match is not None, "invalid Alpine adb package version: %s" % args.version)
        adb_version = match.group(1).replace("_p", "p")
        reported = subprocess.run(
            [args.bundled_adb, "version"], check=True, capture_output=True, text=True,
        ).stdout
        reported_version = re.search(r"^Version (\S+)", reported, re.MULTILINE)
        check(reported_version is not None and (
                  reported_version.group(1) == adb_version
                  or reported_version.group(1).startswith(adb_version + "-")),
              "bundled adb version mismatch: %s (expected %s from %s)" % (
                  reported.strip(), adb_version, args.version))

    with tempfile.TemporaryDirectory(prefix="adb-mcp-smoke-") as directory:
        help_path = os.path.join(directory, "help.txt")
        stub_path = os.path.join(directory, "adb")
        with open(help_path, "w", encoding="utf-8") as handle:
            handle.write(HELP_TEXT)
        with open(stub_path, "w", encoding="utf-8") as handle:
            handle.write(STUB)
        os.chmod(stub_path, os.stat(stub_path).st_mode | stat.S_IXUSR)

        env = os.environ.copy()
        env["ADB_MCP_BIN"] = stub_path
        env["ADB_MCP_TEST_HELP"] = help_path
        proc = subprocess.Popen(
            [args.binary],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=env,
            text=True,
        )
        try:
            init = rpc(proc, 1, "initialize", {"protocolVersion": "2025-06-18"})
            check(init["serverInfo"]["name"] == "adb-mcp", "wrong server name")
            check(init["serverInfo"]["version"] == args.version, "wrong server version")
            check(init["protocolVersion"] == "2025-06-18", "protocol negotiation failed")

            tools = rpc(proc, 2, "tools/list", {})["tools"]
            names = {tool["name"] for tool in tools}
            for expected in ("adb", "adb_help", "adb_version", "adb_devices", "adb_shell", "adb_global_options"):
                check(expected in names, "missing tool %s" % expected)
            check(len(tools) >= 10, "generated catalog is too small")

            raw = rpc(proc, 3, "tools/call", {
                "name": "adb",
                "arguments": {"args": ["-s", "SERIAL_PLACEHOLDER", "shell", "echo", "a b", "&&", "|"]},
            })
            text = stdout_of(raw)
            check("<-s> <SERIAL_PLACEHOLDER> <shell> <echo> <a b> <&&> <|>" in text,
                  "raw argv was filtered or rewritten: %s" % text)

            typed = rpc(proc, 4, "tools/call", {
                "name": "adb_shell",
                "arguments": {"flags": {"n": True}, "args": ["echo", "smoke"]},
            })
            text = stdout_of(typed)
            check("<shell> <-n> <echo> <smoke>" in text,
                  "typed tool altered argv: %s" % text)

            hidden = rpc(proc, 5, "tools/call", {
                "name": "adb",
                "arguments": {"args": ["exec-out", "SERIAL_PLACEHOLDER", "cmd", "package", "list"]},
            })
            text = stdout_of(hidden)
            check("<exec-out>" in text, "undocumented command was filtered: %s" % text)
        finally:
            proc.stdin.close()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=5)
            stderr = proc.stderr.read()
            if stderr.strip():
                sys.stderr.write(stderr)
    print("adb-mcp smoke ok")


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:  # noqa: BLE001 - smoke test reports any failure
        print("adb-mcp smoke failed: %s" % exc, file=sys.stderr)
        sys.exit(1)
