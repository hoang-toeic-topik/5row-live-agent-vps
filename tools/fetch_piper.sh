#!/usr/bin/env bash
# Downloads the inputs of the Piper bundle listed in tools/piper-lock.txt into
# PIPER_DIR (default ../piper-vi next to the repo), only from the URLs in that
# file, and checks size + sha256. Files that are already there and match are
# kept. Nothing is executed. Usage: PIPER_DIR=/path tools/fetch_piper.sh
set -euo pipefail
cd "$(dirname "$0")/.."
LOCK=tools/piper-lock.txt
PIPER_DIR=${PIPER_DIR:-$(pwd)/../piper-vi}
mkdir -p "$PIPER_DIR"
bad=0
while read -r sum size rel url; do
  case "$sum" in ''|'#'*) continue ;; esac
  case "$rel" in /*|*..*) echo "bad path in lock: $rel" >&2; exit 1 ;; esac
  dst="$PIPER_DIR/$rel"
  if [ -f "$dst" ] && [ "$(stat -L -c %s "$dst")" = "$size" ] && echo "$sum  $dst" | sha256sum -c --status; then
    echo "ok    $rel"; continue
  fi
  mkdir -p "$(dirname "$dst")"
  echo "fetch $rel"
  curl -sSfL --proto '=https' --tlsv1.2 -o "$dst.part" "$url"
  if [ "$(stat -c %s "$dst.part")" = "$size" ] && echo "$sum  $dst.part" | sha256sum -c --status; then
    mv "$dst.part" "$dst"
  else
    echo "MISMATCH $rel (removed)" >&2; rm -f "$dst.part"; bad=1
  fi
done < "$LOCK"
exit $bad
