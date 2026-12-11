#!/usr/bin/env bash
# Build one release binary and package it.
#   scripts/build.sh <goos> <goarch> <version> [outdir] [full|lite]
# "lite" leaves out Telegram and LINE (-tags "notelegram noline"), ~55 MB instead of ~106 MB.
# Needs a C compiler for the target (cgo: SQLite). On macOS, amd64 is built
# on arm64 runners with CC="clang -arch x86_64".
set -euo pipefail
goos=$1 goarch=$2 version=$3 out=${4:-dist} variant=${5:-full}
tags="goolm"
prefix="message-mcp"
case "$variant" in
  full) ;;
  lite) tags="goolm notelegram noline"; prefix="message-mcp-lite" ;;
  *) echo "variant must be full or lite" >&2; exit 2 ;;
esac
mkdir -p "$out"
exe=message-mcp
[ "$goos" = windows ] && exe=message-mcp.exe
stage=$(mktemp -d)
CGO_ENABLED=1 GOOS=$goos GOARCH=$goarch go build -tags "$tags" -trimpath \
  -ldflags "-s -w -X main.version=$version" -o "$stage/$exe" ./cmd/message-mcp
cp LICENSE README.md "$stage/" 2>/dev/null || true
archive="$prefix-$goos-$goarch"
if [ "$goos" = windows ]; then
  (cd "$stage" && 7z a -tzip -bso0 "$OLDPWD/$out/$archive.zip" . >/dev/null 2>&1 || zip -qr "$OLDPWD/$out/$archive.zip" .)
else
  tar -C "$stage" -czf "$out/$archive.tar.gz" .
fi
echo "built $out/$archive"
