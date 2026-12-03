#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../web"
stamp=node_modules/.installed-package-lock.json
if ! cmp -s package-lock.json "$stamp"; then # npm ci takes a while, so only after the lockfile changes
  npm ci
  cp package-lock.json "$stamp"
fi
npm run check
