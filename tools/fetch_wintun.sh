#!/usr/bin/env bash
# Puts the official wintun.dll (amd64, 0.14.1) at core/cmd/xqlvpn-win/wintun.dll, checked
# against the published SHA-256. Wintun's Prebuilt Binaries License allows shipping it
# unmodified with our program.
set -euo pipefail
cd "$(dirname "$0")/.."
OUT=core/cmd/xqlvpn-win/wintun.dll
[[ -f $OUT ]] && exit 0
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
curl -fsSL -o "$T/w.zip" https://www.wintun.net/builds/wintun-0.14.1.zip
echo "07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51  $T/w.zip" | sha256sum -c --quiet
unzip -q -o "$T/w.zip" -d "$T"
cp "$T/wintun/bin/amd64/wintun.dll" "$OUT"
cp "$T/wintun/LICENSE.txt" core/cmd/xqlvpn-win/wintun-LICENSE.txt
