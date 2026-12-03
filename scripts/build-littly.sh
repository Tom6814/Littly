#!/usr/bin/env bash
# Build the product entry with recorded provenance.
#
#   scripts/build-littly.sh            -> bin/littly
#   GOOS=linux GOARCH=amd64 scripts/build-littly.sh
#
# The stamp is embedded in the binary and exposed by GET /littly/api/ready, and
# the same stamp is written into the data directory on first start.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
export PATH="${HOME}/.local/bin:${PATH}"
GOTOOLCHAIN="${GOTOOLCHAIN:-local}" GOPROXY="${GOPROXY:-off}" GOSUMDB="${GOSUMDB:-off}"

PKG="github.com/felinics/memoh/internal/littly/app"
VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
COMMIT="$(git rev-parse HEAD 2>/dev/null || echo '')"
OUT="${OUT:-bin/littly}"

mkdir -p "$(dirname "$OUT")"
GOTOOLCHAIN="$GOTOOLCHAIN" GOPROXY="$GOPROXY" GOSUMDB="$GOSUMDB" \
  go build -trimpath \
  -ldflags "-s -w -X ${PKG}.BuildVersion=${VERSION} -X ${PKG}.BuildCommit=${COMMIT}" \
  -o "$OUT" ./cmd/littly
echo "built $OUT  version=${VERSION} commit=${COMMIT:0:8}"
