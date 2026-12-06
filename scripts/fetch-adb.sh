#!/bin/sh
# Fetch one static AOSP-rebuilt adb for a pinned platform-tools version.
#
# Usage: fetch-adb.sh <version> <arch> <output-dir> [expected-sha256]
#   version:         exact platform-tools version, e.g. 37.0.0
#   arch:            aarch64 or x86_64
#   output-dir:      receives ./adb
#   expected-sha256: optional digest from the upstream release asset
#
# The binary is statically linked and built from AOSP sources by
# lzhiyong/android-sdk-tools. Its release tag equals the platform-tools
# version. Verification is archive self-description: `adb version` must report
# the pinned version. No device, serial, address, token or screenshot is read.
set -eu

version="${1:-}"
arch="${2:-}"
output_dir="${3:-}"
expected_sha256="${4:-}"

case "$version" in
  *[!0-9.]*|'') echo "invalid version: $version" >&2; exit 1 ;;
esac
case "$arch" in
  aarch64|x86_64) ;;
  *) echo "invalid arch: $arch" >&2; exit 1 ;;
esac
[ -n "$output_dir" ] || { echo "missing output dir" >&2; exit 1; }

asset="android-sdk-tools-static-${arch}.zip"
base="https://github.com/lzhiyong/android-sdk-tools/releases/download/$version"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

curl -fsSL --retry 3 "$base/$asset" -o "$tmp/$asset"

if [ -n "$expected_sha256" ]; then
  case "$expected_sha256" in
    *[!0-9a-f]*|'') echo "invalid expected sha256" >&2; exit 1 ;;
  esac
  if command -v sha256sum >/dev/null 2>&1; then
    printf '%s  %s\n' "$expected_sha256" "$tmp/$asset" > "$tmp/sums"
    (cd "$tmp" && sha256sum -c sums)
  else
    actual="$(shasum -a 256 "$tmp/$asset" | awk '{print $1}')"
    [ "$actual" = "$expected_sha256" ] || { echo "sha256 mismatch" >&2; exit 1; }
  fi
fi

unzip -q "$tmp/$asset" -d "$tmp/unpacked"
adb="$tmp/unpacked/platform-tools/adb"
[ -f "$adb" ] || { echo "archive missing platform-tools/adb" >&2; exit 1; }

if "$adb" version >/dev/null 2>&1; then
  reported="$("$adb" version | awk '/^Version /{print $2; exit}')"
  case "$reported" in
    "$version"-*|"$version") ;;
    *) echo "adb reports version $reported, expected $version" >&2; exit 1 ;;
  esac
else
  # Cross-platform fetch (e.g. macOS host fetching a Linux ELF): the binary
  # cannot run here, so verify the embedded version string instead. Native
  # Linux builds always take the executable path above.
  strings "$adb" | grep -Fxq "$version" || {
    echo "adb binary does not embed version $version" >&2; exit 1; }
fi

mkdir -p "$output_dir"
cp "$adb" "$output_dir/adb"
chmod 0755 "$output_dir/adb"
echo "adb $version ($arch, static AOSP rebuild) verified"
