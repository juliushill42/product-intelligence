#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")/.."
if [[ "${RACE_ENABLED:-0}" == "1" ]]; then
  go test -race ./...
else
  echo "race detector unavailable (no cgo or C compiler); running plain tests"
  go test ./...
fi
go vet ./...
