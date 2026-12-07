#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
node scripts/check-local.mjs
go run github.com/wailsapp/wails/v2/cmd/wails build "$@"
