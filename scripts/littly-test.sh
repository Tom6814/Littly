#!/usr/bin/env bash
# Isolated acceptance build: no compose, running services, or real social writes.
set -euo pipefail
cd "$(dirname "$0")/.."
artifacts=$(mktemp -d "${TMPDIR:-/tmp}/littly-test.XXXXXX")
export LITTLY_DATA_DIR="$artifacts/data"
export LITTLY_CONFIG="$artifacts/config.json"
unset LITTLY_LIVE
printf 'Acceptance artifacts: %s\n' "$artifacts"
python3 scripts/littly-build-test.py
bash -n scripts/littly-build.sh
revision=$(git rev-parse HEAD)
go build -trimpath -ldflags "-X github.com/felinics/memoh/internal/version.CommitHash=$revision" -o "$artifacts/server" ./cmd/agent
go build -trimpath -o "$artifacts/channel" ./cmd/channel
go build -trimpath -o "$artifacts/bridge" ./cmd/bridge
go test -timeout 300s ./internal/littly/...
go test -race -timeout 300s ./internal/littly/...
printf 'Offline acceptance passed. No services started.\n'
