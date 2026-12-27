#!/usr/bin/env bash
# Reproducible release build of the 5Row TikTok LIVE agent (run on Linux).
#
#   ./build.sh            vet + test + Windows exe + Linux binary + release zip
#   ./build.sh --no-test  skip go vet / go test (CI runs them as a separate step)
#   ./build.sh --with-piper  also build the Piper zip (offline Vietnamese TTS for
#                         viewer names). Needs python3 and the files of
#                         tools/piper-lock.txt in PIPER_DIR (default ../piper-vi;
#                         tools/fetch_piper.sh downloads them, sha256-checked).
#
# Output (dist/ is git-ignored):
#   dist/5row-live-agent.exe                          Windows amd64 binary
#   dist/5row-live-agent-linux-amd64                  Linux binary (dev / smoke test only)
#   dist/5row-live-agent-<version>-windows-amd64.zip  release package
#   dist/5row-live-agent-<version>-windows-amd64-piper.zip  (--with-piper) the same
#                                                     + piper/ (Python embeddable, piper-tts,
#                                                     onnxruntime, vi_VN-vais1000-medium voice)
#   dist/checksums.sha256                             SHA-256 of the zip(s) and the exe
#
# The same commit + the same Go version give byte-identical binaries and zip:
# -trimpath, no VCS stamping, an empty build id, and every file in the zip
# gets the commit time (SOURCE_DATE_EPOCH) and a fixed order.
set -euo pipefail

cd "$(dirname "$0")"
ROOT=$(pwd)
DIST="$ROOT/dist"
RUN_TESTS=1
WITH_PIPER=0
for arg in "$@"; do
  case "$arg" in
    --no-test) RUN_TESTS=0 ;;
    --with-piper) WITH_PIPER=1 ;;
    -h|--help) sed -n '2,23p' "$0"; exit 0 ;;
    *) echo "unknown argument: $arg" >&2; exit 2 ;;
  esac
done

for tool in go zip sha256sum git; do
  command -v "$tool" >/dev/null || { echo "missing tool: $tool" >&2; exit 1; }
done
PIPER_DIR=${PIPER_DIR:-$ROOT/../piper-vi}
if [ "$WITH_PIPER" = 1 ]; then
  command -v python3 >/dev/null || { echo "missing tool: python3 (for --with-piper)" >&2; exit 1; }
  [ -d "$PIPER_DIR" ] || { echo "PIPER_DIR $PIPER_DIR not found (run tools/fetch_piper.sh)" >&2; exit 1; }
fi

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

# zip_pkg <dir name in $DIST>: top-level checksums.sha256 (regular files only,
# plus piper/files.sha256 when present), fixed mtimes, sorted entries.
zip_pkg() {
  local name=$1 dir="$DIST/$1"
  (
    cd "$dir"
    {
      LC_ALL=C find . -maxdepth 1 -type f ! -name checksums.sha256 -printf '%f\n'
      if [ -f piper/files.sha256 ]; then echo piper/files.sha256; fi
    } | LC_ALL=C sort | xargs sha256sum > checksums.sha256
  )
  find "$dir" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
  (
    cd "$DIST"
    LC_ALL=C find "$name" | LC_ALL=C sort | TZ=UTC zip -X -D -q -9 "$name.zip" -@
  )
}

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
ZIPS=("$PKG_NAME.zip")
if [ "$WITH_PIPER" = 1 ]; then
  echo "== package with Piper ($PIPER_DIR)"
  PPKG_NAME="$PKG_NAME-piper"
  PPKG="$DIST/$PPKG_NAME"
  cp -a "$PKG" "$PPKG"
  nice -n 10 python3 -I tools/piper_bundle.py --piper-dir "$PIPER_DIR" --out "$PPKG/piper"
  cp "$PPKG/piper/NOTICE.txt" "$PPKG/THIRD-PARTY-piper-NOTICE.txt"
  zip_pkg "$PPKG_NAME"
  rm -rf "$PPKG"
  ZIPS+=("$PPKG_NAME.zip")
fi
zip_pkg "$PKG_NAME"
rm -rf "$PKG"

(
  cd "$DIST"
  sha256sum "${ZIPS[@]}" 5row-live-agent.exe > checksums.sha256
)

echo "== done"
ls -l "$DIST"
cat "$DIST/checksums.sha256"
