#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
export APKGO_DESKTOP_DEMO=1
export APKGO_DESKTOP_DEMO_REPOSITORY="$(cd ../.. && pwd)"
node scripts/check-local.mjs
go run github.com/wailsapp/wails/v2/cmd/wails dev
