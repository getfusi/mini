#!/usr/bin/env bash
set -euo pipefail
dist="$(git rev-parse --show-toplevel)/internal/configui/dist"
untracked=$(git ls-files --others --exclude-standard -- "$dist")
if ! git diff --quiet -- "$dist" || [[ -n "$untracked" ]]; then # staged counts as committed, so this passes pre-commit
  echo "internal/configui/dist is out of date; commit what npm run build wrote:" >&2
  git status --short -- "$dist" >&2
  exit 1
fi
