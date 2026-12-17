#!/usr/bin/env bash
# Builds the stable Linux desktop artifacts required by release-contract §8
# from the binary produced by `wails3 build`: the AppImage and the binary
# tarball.
#
# Usage: scripts/package-linux.sh <version> <target> [output-dir]
# target: linux-x86_64 or linux-arm64; it must match the host architecture.
set -euo pipefail

VERSION="${1:?version}"
TARGET="${2:?target}"
OUT_DIR="${3:-dist}"

case "$TARGET" in
    linux-x86_64)
        expected_arch="x86_64"
        appimage_arch="x86_64"
        ;;
    linux-arm64)
        expected_arch="aarch64"
        appimage_arch="aarch64"
        ;;
    *)
        echo "error: unknown Linux target $TARGET" >&2
        exit 1
        ;;
esac

host_arch="$(uname -m)"
if [ "$host_arch" != "$expected_arch" ] && ! { [ "$host_arch" = "arm64" ] && [ "$expected_arch" = "aarch64" ]; }; then
    echo "error: target $TARGET requires a $expected_arch host (got $host_arch)" >&2
    exit 1
fi

if [ ! -x bin/wisp ]; then
    echo "error: bin/wisp not found; run wails3 build first" >&2
    exit 1
fi

version="${VERSION#v}"
mkdir -p "$OUT_DIR"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Binary tarball: one runnable top-level program, so the Wails updater can
# extract and swap it into place.
tar -czf "$OUT_DIR/wisp-${version}-${TARGET}.tar.gz" -C bin wisp

# AppImage: wails3 generate appimage expects the icon basename to match the
# desktop entry's Icon= value (wisp) and picks the target arch from the host.
cp build/appicon.png "$work/wisp.png"
wails3 generate appimage \
    -binary "$PWD/bin/wisp" \
    -icon "$work/wisp.png" \
    -desktopfile "$PWD/build/linux/wisp.desktop" \
    -outputdir "$work" \
    -builddir "$work/appimage"
generated="$work/wisp-${appimage_arch}.AppImage"
if [ ! -f "$generated" ]; then
    echo "error: expected AppImage $generated was not produced" >&2
    ls -la "$work" >&2
    exit 1
fi
mv "$generated" "$OUT_DIR/wisp-${version}-${TARGET}.AppImage"
ls -lh "$OUT_DIR/wisp-${version}-${TARGET}.AppImage" "$OUT_DIR/wisp-${version}-${TARGET}.tar.gz"
