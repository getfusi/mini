#!/usr/bin/env bash
# Runs the official MCP conformance suite against mini in a throwaway HOME, so it never touches a real ~/.mini.
# Usage: scripts/conformance.sh [SET...]   (sets: agent, cli, legacy, auth; default all)
# Fails if any scenario fails, or if anything is listening on mini's login callback port before or after the run:
# a leftover login there makes every later auth scenario fail.
set -euo pipefail
cd "$(dirname "$0")/.."

callback_port=$(sed -n 's/^const LoopbackCallbackPort = \([0-9]*\)$/\1/p' internal/auth/register.go)
if [[ -z "$callback_port" ]]; then
  echo "conformance: can't find LoopbackCallbackPort in internal/auth/register.go" >&2
  exit 2
fi

port_busy() { (exec 3<>"/dev/tcp/127.0.0.1/$callback_port") 2>/dev/null; }

if [[ ! -x test/conformance/node_modules/.bin/conformance ]]; then
  echo "conformance: the suite isn't installed; run npm ci --prefix test/conformance" >&2
  exit 2
fi
if port_busy; then
  echo "conformance: something is already listening on 127.0.0.1:$callback_port; stop it first" >&2
  exit 2
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin" "$work/home"
scripts/test-bins.sh "$work/bin" > "$work/env"
while IFS= read -r line; do export "$line"; done < "$work/env"
# Built before HOME changes, so the build uses the normal Go cache.
go build -o "$work/bin/runner" ./test/conformance/runner

status=0
HOME="$work/home" "$work/bin/runner" "$@" || status=$?
if port_busy; then
  echo "conformance: the run left something listening on 127.0.0.1:$callback_port" >&2
  [[ $status -ne 0 ]] || status=1
fi
exit "$status"
