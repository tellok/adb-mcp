#!/bin/sh
# Verify the Alpine-signed adb installed in the Alpine build stage.
#
# Usage: fetch-adb.sh <version> <arch> <output-dir>
#   version:    Alpine pkgver, e.g. 37.0.0_p1-r0
#   arch:       aarch64 or x86_64
#   output-dir: receives ./adb
#
# Signature verification is delegated to `apk add` in the Dockerfile: apk
# validates the package against Alpine's official signing key before install.
# This script checks the installed binary reports the version derived from the
# pinned pkgver. No device, serial, address, token or screenshot is read.
set -eu

version="${1:-}"
arch="${2:-}"
output_dir="${3:-}"

printf '%s' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(_p[0-9]+)?-r[0-9]+$' || {
  echo "invalid version: $version" >&2
  exit 1
}
case "$arch" in
  aarch64|x86_64) ;;
  *) echo "invalid arch: $arch" >&2; exit 1 ;;
esac
[ -n "$output_dir" ] || { echo "missing output dir" >&2; exit 1; }

adb_bin="${ADB_INSTALLED_BIN:-/usr/bin/adb}"
[ -x "$adb_bin" ] || { echo "adb not found at $adb_bin" >&2; exit 1; }

# Drop the APK revision and match the optional upstream patch suffix.
adb_version=$(printf '%s' "${version%-r*}" | sed 's/_p/p/')
reported="$("$adb_bin" version | awk '/^Version /{print $2; exit}')"
case "$reported" in
  "$adb_version"-*|"$adb_version") ;;
  *) echo "adb reports $reported, expected $adb_version (from $version)" >&2; exit 1 ;;
esac

mkdir -p "$output_dir"
cp "$adb_bin" "$output_dir/adb"
chmod 0755 "$output_dir/adb"
echo "adb $version ($arch, Alpine-signed) verified"
