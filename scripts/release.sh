#!/usr/bin/env bash
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 <version>" >&2
  exit 1
fi

VERSION="$1"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIST="$ROOT/dist"

if [ -n "${GRADLE_BIN:-}" ]; then
  GRADLE="$GRADLE_BIN"
elif [ -x "$ROOT/template-app/gradlew" ]; then
  GRADLE="./gradlew"
elif command -v gradle >/dev/null 2>&1; then
  GRADLE="$(command -v gradle)"
else
  echo "error: neither gradlew nor gradle found" >&2
  exit 1
fi

rm -rf "$DIST"
mkdir -p "$DIST"

echo "building template APK with $GRADLE..."
(
  cd "$ROOT/template-app"
  "$GRADLE" assembleRelease --no-daemon
)
cp "$ROOT/template-app/app/build/outputs/apk/release/app-release-unsigned.apk" "$DIST/packmux-template.apk"

TARGETS=(
  "linux/amd64"
  "linux/arm64"
  "darwin/arm64"
  "windows/amd64"
)

for target in "${TARGETS[@]}"; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  OUT="$DIST/packmux-${GOOS}-${GOARCH}"
  if [ "$GOOS" = "windows" ]; then
    OUT="${OUT}.exe"
  fi
  echo "building $(basename "$OUT")..."
  (
    cd "$ROOT/cli"
    GOOS="$GOOS" GOARCH="$GOARCH" CGO_ENABLED=0 \
      go build -ldflags="-s -w -X main.version=${VERSION}" -o "$OUT" ./cmd/packmux
  )
done

echo "fetching proot runtime..."
PROOT_TMP="$(mktemp -d)"
trap 'rm -rf "$PROOT_TMP"' EXIT
"$ROOT/scripts/fetch-proot.sh" "$PROOT_TMP"
tar -C "$PROOT_TMP" -czf "$DIST/packmux-proot-arm64-v8a.tar.gz" \
  libproot.so libproot_loader.so libtalloc.so libandroid-shmem.so

echo "generating SHA256SUMS.txt..."
(
  cd "$DIST"
  sha256sum packmux-* > SHA256SUMS.txt
)

echo "release artifacts written to $DIST"
