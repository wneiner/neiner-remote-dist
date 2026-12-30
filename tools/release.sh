#!/bin/bash
# Builds the Windows and the Linux app from this folder, signs them and puts them where the PCs get them from.
# Runs on neiner's server as root, needs docker. Every PC then updates itself within about 15 minutes, once nobody is connected.
#   tools/release.sh build     only build, into $OUT
#   tools/release.sh publish   sign what was built and publish it. Test it on a real Windows PC first.
# The key lies in /etc/neiner-remote/update.pem. Without it no PC takes an update any more: it belongs in the backup.
set -euo pipefail
cd "$(dirname "$0")/.."; SRC=$PWD; KEY=${KEY:-/etc/neiner-remote/update.pem}; URL=${URL:-https://remote.neiner.cyou}
V=$(grep -oP '\bversion\s*=\s*"\K[0-9][0-9.]*' agent/main.go | head -1)
grep -qP "\bversion\s*=\s*\"$V\"" linux/main.go || { echo "agent and linux have different versions"; exit 1; }
OUT=${OUT:-/var/lib/neiner-remote-release/$V}
case "${1:-}" in
build)
  mkdir -p "$OUT/src"; tar c --exclude=.git --exclude=node_modules --exclude=live . | tar x -C "$OUT/src"
  docker build -q -t neiner-remote-build:1 - <<'D' # the same system the releases up to 0.6.1 were built on
FROM golang:1.24-bookworm AS go
FROM ubuntu:24.04
COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:/usr/bin:/bin GOFLAGS=-buildvcs=false
RUN apt-get update -q && apt-get install -yq --no-install-recommends ca-certificates git curl make build-essential file nasm gcc-mingw-w64-x86-64-win32 g++-mingw-w64-x86-64-win32 && git config --global --add safe.directory '*'
D
  docker run --rm -v "$OUT/src:/w" -w /w neiner-remote-build:1 bash -c '
    set -e; (cd agent && ./res.sh && GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc CXX=x86_64-w64-mingw32-g++ go build -trimpath -ldflags "-s -w -extldflags \"-static\"" -o ../neiner-remote.exe .)
    bash linux/build.sh /w/neiner-remote-linux-amd64; ./neiner-remote-linux-amd64 trial'
  mv "$OUT/src/neiner-remote.exe" "$OUT/src/neiner-remote-linux-amd64" "$OUT/"; rm -rf "$OUT/src"; ls -la "$OUT";;
publish)
  T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
  sign() { printf "%s" "$1" > "$T/m"; openssl pkeyutl -sign -rawin -inkey "$KEY" -in "$T/m" | base64 -w0; }
  one() { # place, file, version as signed, manifest that is signed already (only for win-old and linux-old)
    local sha man at size; size=$(stat -c %s "$2"); sha=$(sha256sum "$2" | cut -d' ' -f1); man=${4:-}
    [ -n "$man" ] || man="{\"version\":\"$3\",\"sha256\":\"$sha\",\"sig\":\"$(sign "$(printf 'neiner-remote-update\n%s\n%s' "$3" "$sha")")\"}"
    grep -q "$sha" <<< "$man" || { echo "$2 isn't the file in the manifest"; exit 1; }
    at=$(date +%s%3N)
    curl -sS -X POST "$URL/dl/publish?app=$1" -H "x-manifest: $man" -H "x-size: $size" -H "x-time: $at" -H "x-sig: $(sign "$(printf 'neiner-remote-publish\n%s\n%s\n%s\n%s' "$1" "$man" "$size" "$at")")" -H 'content-type: application/octet-stream' --data-binary "@$2" | tee "$T/r"; echo; grep -q '"ok":true' "$T/r"
  }
  one win "$OUT/neiner-remote.exe" "$V"; one linux "$OUT/neiner-remote-linux-amd64" "linux/$V"
  # Cloudflare may still have shown the second upload the list from before the first one: then the first one got lost. Once more, a minute later.
  grep -qF "\"win\":\"$V\"" "$T/r" || { echo "the Windows app got lost, once more in a minute"; sleep 70; one win "$OUT/neiner-remote.exe" "$V"; grep -qF "\"linux\":\"linux/$V\"" "$T/r"; }
  if [ "${2:-}" = old ]; then one win-old "$OUT/neiner-remote.exe" "$V" "$(tr -d '\n' < "$OUT/manifest.json")"; one linux-old "$OUT/neiner-remote-linux-amd64" "linux/$V" "$(tr -d '\n' < "$OUT/manifest-linux.json")"; fi;;
*) sed -n 2,7p "$0"; exit 1;;
esac
