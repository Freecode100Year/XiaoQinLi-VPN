#!/usr/bin/env bash
# Refreshes the routing-rule files the Android app bundles. Downloads the full
# geoip.dat / geosite.dat (Loyalsoldier/v2ray-rules-dat), keeps only the mainland-China and
# private categories, and writes the small results into android/app/src/main/assets/.
#
# Run from anywhere; needs Go and curl. Re-run when the rules feel stale.
set -euo pipefail
cd "$(dirname "$0")/.."

BASE=https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
ASSETS=android/app/src/main/assets
mkdir -p "$ASSETS"

echo "downloading full geoip.dat / geosite.dat ..."
curl -sSL -o "$TMP/geoip.dat" "$BASE/geoip.dat"
curl -sSL -o "$TMP/geosite.dat" "$BASE/geosite.dat"

echo "shrinking to CN + private ..."
go run -C core ./cmd/geoassets ip "$TMP/geoip.dat" "$PWD/$ASSETS/geoip.dat"
go run -C core ./cmd/geoassets site "$TMP/geosite.dat" "$PWD/$ASSETS/geosite.dat"

ls -l "$ASSETS"/geoip.dat "$ASSETS"/geosite.dat
echo "done. Rebuild the app so the new rules ship."
