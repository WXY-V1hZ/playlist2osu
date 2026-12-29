#!/bin/sh
set -eu
export CGO_ENABLED=0
for target in linux/amd64 windows/amd64 darwin/arm64 linux/arm64 windows/arm64 darwin/amd64; do
  os=${target%/*}
  arch=${target#*/}
  out="dist/$os-$arch/playlist2osu"
  if [ "$os" = windows ]; then out="$out.exe"; fi
  GOOS="$os" GOARCH="$arch" go build -buildvcs=false -trimpath -ldflags="-s -w" -o "$out" .
  echo "$out"
done
