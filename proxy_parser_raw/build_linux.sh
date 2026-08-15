#!/usr/bin/env bash
# Сборка proxy_parser_raw под Linux (параллельно с Android в ../pack.sh).
# По умолчанию: linux/amd64 → ../releases/proxy_parser_raw-linux-amd64
# Примеры:
#   ./build_linux.sh
#   GOARCH=arm64 ./build_linux.sh
set -euo pipefail
ROOT=$(cd "$(dirname "$0")" && pwd)
REL="$ROOT/../releases"
mkdir -p "$REL"
ARCH=${GOARCH:-amd64}
OUT="$REL/proxy_parser_raw-linux-${ARCH}"
export CGO_ENABLED=0
export GOOS=linux
export GOARCH="$ARCH"
(
  cd "$ROOT"
  go build -trimpath -ldflags="-s -w" -o "$OUT" .
)
echo "OK: $OUT ($(file -b "$OUT" 2>/dev/null || echo built))"
