#!/usr/bin/env bash
# Build fully static dscan binaries for all common platforms.
set -euo pipefail
cd "$(dirname "$0")"

export CGO_ENABLED=0
mkdir -p dist

build() {
  local goos="$1" goarch="$2" out="$3"
  echo "building $goos/$goarch -> dist/$out"
  GOOS="$goos" GOARCH="$goarch" go build -trimpath -buildvcs=false \
    -ldflags="-s -w -buildid=" -o "dist/$out" .
}

build windows amd64 dscan_windows_amd64.exe
build windows arm64 dscan_windows_arm64.exe
build linux amd64 dscan_linux_amd64
build linux arm64 dscan_linux_arm64
build darwin amd64 dscan_darwin_amd64
build darwin arm64 dscan_darwin_arm64

echo
ls -lh dist
