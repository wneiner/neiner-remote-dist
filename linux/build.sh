#!/bin/bash
# Builds the Linux app into one file that needs nothing on the machine it runs on: bash build.sh [output]
set -euo pipefail; cd "$(dirname "$0")"; OUT=${1:-$PWD/neiner-remote}; ARCH=$(uname -m); [ "$ARCH" = aarch64 ] && A=arm64 || A=x86_64
TAG=v2.7.0 COMMIT=1bca62311e447fd9c39fc93de2c4b96cd5ce971c # Cisco's H.264 encoder (BSD)
if [ ! -f third_party/libopenh264.a ]; then
  D=$(mktemp -d); git init -q "$D"; git -C "$D" fetch -q --depth 1 https://github.com/cisco/openh264 "refs/tags/$TAG"
  GOT=$(git -C "$D" rev-parse FETCH_HEAD); [ "$GOT" = "$COMMIT" ] || { echo "openh264 $TAG is $GOT, not the one expected"; exit 1; }
  git -C "$D" checkout -q FETCH_HEAD; make -C "$D" -j"$(nproc)" ARCH=$A BUILDTYPE=Release libopenh264.a >/dev/null; cp "$D/libopenh264.a" third_party/
fi
CGO_ENABLED=1 go build -trimpath -tags netgo,osusergo -ldflags '-s -w -extldflags "-static"' -o "$OUT" .
file "$OUT" | grep -q "statically linked" || { echo "not static"; exit 1; }
