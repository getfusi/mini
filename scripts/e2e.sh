#!/usr/bin/env bash
# Usage: scripts/e2e.sh [playwright test args...]
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ ! -x web/node_modules/.bin/playwright ]]; then
  echo "e2e: Playwright isn't installed; run npm ci --prefix web" >&2
  exit 2
fi
if [[ -z "${CI:-}" ]]; then
  (cd web && npx playwright install --only-shell chromium)
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go build -o "$work/mini" ./cmd/mini
go build -tags integration -o "$work/fakemcp" ./test/fakemcp
MINI_BIN="$work/mini" FAKEMCP_BIN="$work/fakemcp" npm run --silent --prefix web e2e -- "$@"
