#!/usr/bin/env bash
# Reproducible release build of the 5Row TikTok LIVE agent (run on Linux).
#
#   ./build.sh            vet + test + Windows exe + Linux binary + release zip
#   ./build.sh --no-test  skip go vet / go test (CI runs them as a separate step)
#
# Output (dist/ is git-ignored):
#   dist/5row-live-agent.exe                          Windows amd64 binary
#   dist/5row-live-agent-linux-amd64                  Linux binary (dev / smoke test only)
#   dist/5row-live-agent-<version>-windows-amd64.zip  release package
#   dist/checksums.sha256                             SHA-256 of the zip and the exe
#
# The same commit + the same Go version give byte-identical binaries and zip:
# -trimpath, no VCS stamping, an empty build id, and every file in the zip
# gets the commit time (SOURCE_DATE_EPOCH) and a fixed order.
set -euo pipefail

cd "$(dirname "$0")"
ROOT=$(pwd)
DIST="$ROOT/dist"
RUN_TESTS=1
for arg in "$@"; do
  case "$arg" in
    --no-test) RUN_TESTS=0 ;;
    -h|--help) sed -n '2,16p' "$0"; exit 0 ;;
    *) echo "unknown argument: $arg" >&2; exit 2 ;;
  esac
done

for tool in go zip sha256sum git; do
  command -v "$tool" >/dev/null || { echo "missing tool: $tool" >&2; exit 1; }
done

VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || echo 315532800)}
export SOURCE_DATE_EPOCH
LDFLAGS="-s -w -buildid= -X main.version=$VERSION"
GOFLAGS_BUILD=(-trimpath -buildvcs=false -ldflags "$LDFLAGS")

echo "5row-live-agent $VERSION ($(go version | awk '{print $3}'))"

if [ "$RUN_TESTS" = 1 ]; then
  echo "== go vet / go test"
  go vet ./...
  go test ./...
fi

rm -rf "$DIST"
mkdir -p "$DIST"

echo "== build windows/amd64"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build "${GOFLAGS_BUILD[@]}" -o "$DIST/5row-live-agent.exe" .
echo "== build linux/amd64 (dev / smoke test)"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build "${GOFLAGS_BUILD[@]}" -o "$DIST/5row-live-agent-linux-amd64" .

echo "== package"
PKG_NAME="5row-live-agent-$VERSION-windows-amd64"
PKG="$DIST/$PKG_NAME"
mkdir -p "$PKG"
cp "$DIST/5row-live-agent.exe" "$PKG/"
cp scripts/install.ps1 scripts/uninstall.ps1 config.example.json README.md SECURITY.md "$PKG/"
cp web/assets/Three-LICENSE.txt "$PKG/THIRD-PARTY-three.js-LICENSE.txt"
# Windows-friendly line endings for the scripts and text files in the zip.
for f in install.ps1 uninstall.ps1 config.example.json README.md SECURITY.md THIRD-PARTY-three.js-LICENSE.txt; do
  sed -i 's/\r$//; s/$/\r/' "$PKG/$f"
done
(
  cd "$PKG"
  LC_ALL=C ls -1 | grep -v '^checksums.sha256$' | LC_ALL=C sort | xargs sha256sum > checksums.sha256
)
find "$PKG" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
(
  cd "$DIST"
  LC_ALL=C find "$PKG_NAME" | LC_ALL=C sort | TZ=UTC zip -X -D -q -9 "$PKG_NAME.zip" -@
)
rm -rf "$PKG"

(
  cd "$DIST"
  sha256sum "$PKG_NAME.zip" 5row-live-agent.exe > checksums.sha256
)

echo "== done"
ls -l "$DIST"
cat "$DIST/checksums.sha256"
