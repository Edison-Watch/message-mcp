#!/usr/bin/env bash
# Build one release binary and package it.
#   scripts/build.sh <goos> <goarch> <version> [outdir]
# Needs a C compiler for the target (cgo: SQLite). On macOS, amd64 is built
# on arm64 runners with CC="clang -arch x86_64".
set -euo pipefail
goos=$1 goarch=$2 version=$3 out=${4:-dist}
mkdir -p "$out"
name=message-mcp
ext=""
[ "$goos" = windows ] && ext=.exe
stage=$(mktemp -d)
CGO_ENABLED=1 GOOS=$goos GOARCH=$goarch go build -tags goolm -trimpath \
  -ldflags "-s -w -X main.version=$version" -o "$stage/$name$ext" ./cmd/message-mcp
cp LICENSE README.md "$stage/" 2>/dev/null || true
archive="$name-$goos-$goarch"
if [ "$goos" = windows ]; then
  (cd "$stage" && 7z a -tzip -bso0 "$OLDPWD/$out/$archive.zip" . >/dev/null 2>&1 || zip -qr "$OLDPWD/$out/$archive.zip" .)
else
  tar -C "$stage" -czf "$out/$archive.tar.gz" .
fi
echo "built $out/$archive"
