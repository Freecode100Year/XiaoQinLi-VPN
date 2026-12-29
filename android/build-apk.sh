#!/usr/bin/env bash
# Builds the Android app: the Go engine (core/) for each ABI with the NDK, then the APKs.
#   ANDROID_HOME=/opt/android-sdk GRADLE=/path/to/gradle android/build-apk.sh [debug|release]
# Needs Go, JDK 17+, the Android SDK with an NDK, and Gradle 9.
# Release signing uses android/keystore.properties; without it the APKs are unsigned.
set -euo pipefail
cd "$(dirname "$0")"
TYPE=${1:-release}
LIBS=app/src/main/jniLibs
NDK=${ANDROID_NDK_HOME:-$(ls -d "$ANDROID_HOME"/ndk/* | sort -V | tail -1)}
T="$NDK/toolchains/llvm/prebuilt/linux-x86_64/bin"
rm -rf "$LIBS"
# The real servers come from core/vpn/servers_real.go (tools/gen_servers.py, not in git);
# without it the app is built with placeholder servers that nothing answers.
TAGS=""
if [[ -f ../core/vpn/servers_real.go ]]; then TAGS="-tags=xqlservers"; else echo "note: placeholder servers (no core/vpn/servers_real.go)" >&2; fi
build() { # abi goarch clang-target [goarm]
    mkdir -p "$LIBS/$1"
    # GOOS=android: Xray's TUN then takes the VpnService descriptor as it is (its Linux code
    # would ask netlink about the interface, which apps are not allowed to do).
    # -checklinkname=0: a dependency (wlynxg/anet) reaches into the net package.
    CGO_ENABLED=1 GOOS=android GOARCH=$2 GOARM=${4:-} CC="$T/$3-clang" \
        go build -C ../core $TAGS -trimpath -ldflags "-s -w -buildid= -checklinkname=0" \
        -o "$PWD/$LIBS/$1/libxqlvpn.so" ./cmd/xqlvpn-core
}
build arm64-v8a arm64 aarch64-linux-android26
build armeabi-v7a arm armv7a-linux-androideabi26 7
build x86_64 amd64 x86_64-linux-android26
"${GRADLE:-gradle}" --no-daemon -q "assemble${TYPE^}"
ls -l app/build/outputs/apk/"$TYPE"/*.apk
