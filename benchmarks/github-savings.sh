#!/usr/bin/env bash
# Measures how much smaller common GitHub MCP results are through mini than straight from GitHub.
#
#   GITHUB_TOKEN=... benchmarks/github-savings.sh [MINI_BINARY]
#
# Each call goes to api.githubcopilot.com/mcp twice, under MCP 2026-07-28, the version mini negotiates with it:
#   raw   the text content GitHub returns to a client that connects directly;
#   mini  the text content `mini connect` returns for the same call, with the bundled GitHub defaults.
# Tokens are approximated as characters / 4. Results change as the repositories change, so the output
# records the date and each call's arguments. See benchmarks/README.md for the method.
set -euo pipefail

mini=${1:-mini}
url=https://api.githubcopilot.com/mcp
: "${GITHUB_TOKEN:?set GITHUB_TOKEN to a token that can read public repositories}"
command -v jq >/dev/null || { echo "needs jq" >&2; exit 1; }

repos=(golang/go kubernetes/kubernetes microsoft/vscode)
declare -A code_query=([golang/go]=ReadBuildInfo [kubernetes/kubernetes]=NewSharedInformerFactory [microsoft/vscode]=registerCommand)

config=$(mktemp -d)
trap 'rm -rf "$config"; [[ -n ${MINI_PID:-} ]] && kill "$MINI_PID" 2>/dev/null || true' EXIT
# The server file holds ${GITHUB_TOKEN}, not the token.
# shellcheck disable=SC2016 # the literal ${GITHUB_TOKEN} is what mini stores and expands
"$mini" --config "$config" add github --url "$url" --header 'Authorization=Bearer ${GITHUB_TOKEN}' >/dev/null

coproc MINI { "$mini" --config "$config" connect --standalone 2>/dev/null; }
next_id=0

# Coprocess pipes don't reach subshells, so replies come back through this variable rather than stdout.
reply=""
mini_rpc() {
	next_id=$((next_id + 1))
	jq -cn --argjson id "$next_id" --arg method "$1" --argjson params "$2" \
		'{jsonrpc: "2.0", id: $id, method: $method, params: $params}' >&"${MINI[1]}"
	local line
	while read -r -t 120 line <&"${MINI[0]}"; do
		if [[ $(jq -r '.id // empty' <<<"$line") == "$next_id" ]]; then
			reply=$line
			return
		fi
	done
	echo "mini didn't answer $1" >&2
	exit 1
}

mini_rpc initialize '{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"github-savings","version":"1"}}'
echo '{"jsonrpc":"2.0","method":"notifications/initialized"}' >&"${MINI[1]}"
# mini answers initialize before its upstreams connect; GitHub's tools appear as github__<tool> once it has.
for _ in $(seq 60); do
	mini_rpc tools/list '{}'
	jq -e '.result.tools | any(.name == "github__list_issues")' <<<"$reply" >/dev/null && break
	sleep 1
done

# The 2026-07-28 transport wants each string argument repeated in an Mcp-Param header.
github_text() {
	local tool=$1 args=$2 headers=() key value
	while IFS=$'\t' read -r key value; do
		headers+=(-H "Mcp-Param-$key: $value")
	done < <(jq -r 'to_entries[] | select(.value | type == "string") | [.key, .value] | @tsv' <<<"$args")
	# The token goes in on stdin (-H @-), since other local users can read every process's arguments.
	printf 'Authorization: Bearer %s\n' "$GITHUB_TOKEN" | curl -fsS "$url" -H @- -H "Content-Type: application/json" \
		-H "Accept: application/json, text/event-stream" -H "MCP-Protocol-Version: 2026-07-28" \
		-H "Mcp-Method: tools/call" -H "Mcp-Name: $tool" "${headers[@]}" \
		-d "$(jq -cn --arg tool "$tool" --argjson args "$args" '{jsonrpc: "2.0", id: 1, method: "tools/call",
			params: {name: $tool, arguments: $args, _meta: {"io.modelcontextprotocol/protocolVersion": "2026-07-28",
			"io.modelcontextprotocol/clientInfo": {name: "github-savings", version: "1"},
			"io.modelcontextprotocol/clientCapabilities": {}}}}')" |
		sed -n 's/^data: //p; /^{/p' | tail -n 1 | jq -r "$content_text"
}

# What a client reads from a result: every text item and every embedded resource's text (get_file_contents
# returns the file as a resource).
content_text='[.result.content[]? | .text // .resource.text // empty] | join("\n")'


rows=()
measure() {
	local tool=$1 args=$2 raw through
	raw=$(github_text "$tool" "$args")
	mini_rpc tools/call "$(jq -cn --arg tool "github__$tool" --argjson args "$args" '{name: $tool, arguments: $args}')"
	if jq -e '.error or .result.isError' <<<"$reply" >/dev/null; then
		echo "mini failed $tool $args: $(jq -c '.error // .result.content' <<<"$reply")" >&2
		exit 1
	fi
	through=$(jq -r "$content_text" <<<"$reply")
	rows+=("$(jq -cn --arg tool "$tool" --argjson args "$args" --argjson raw "${#raw}" --argjson mini "${#through}" \
		'{tool: $tool, args: $args, raw: $raw, mini: $mini}')")
	last_raw=$raw
}

for repo in "${repos[@]}"; do
	owner=${repo%/*} name=${repo#*/}
	base=$(jq -cn --arg o "$owner" --arg r "$name" '{owner: $o, repo: $r}')
	measure list_issues "$(jq -c '. + {state: "OPEN", perPage: 10}' <<<"$base")"
	issue=$(jq -r '.issues[0].number' <<<"$last_raw")
	measure issue_read "$(jq -c --argjson n "$issue" '. + {method: "get", issue_number: $n}' <<<"$base")"
	measure list_pull_requests "$(jq -c '. + {state: "open", perPage: 10}' <<<"$base")"
	pull=$(jq -r '.[0].number' <<<"$last_raw")
	measure pull_request_read "$(jq -c --argjson n "$pull" '. + {method: "get", pullNumber: $n}' <<<"$base")"
	measure search_code "$(jq -cn --arg q "repo:$repo ${code_query[$repo]}" '{query: $q, perPage: 10}')"
	measure get_file_contents "$(jq -c '. + {path: "README.md"}' <<<"$base")"
done

printf '%s\n' "${rows[@]}" | jq -rs --arg date "$(date -u +%Y-%m-%d)" --arg version "$("$mini" version)" '
	def pct: if .raw == 0 then 0 else ((.raw - .mini) * 1000 / .raw | round) / 10 end;
	def median: sort | if length % 2 == 1 then .[length / 2 | floor] else (.[length / 2 - 1] + .[length / 2]) / 2 end;
	map(. + {saved: pct}) as $calls
	| ($calls | map(.saved)) as $saved
	| ($calls | map(.raw) | add) as $raw | ($calls | map(.mini) | add) as $mini
	| "Measured \($date) with mini \($version), MCP 2026-07-28, bundled GitHub defaults. Tokens ≈ chars / 4.\n",
	  "| call | arguments | raw chars | mini chars | raw tokens | mini tokens | saved |",
	  "|---|---|---:|---:|---:|---:|---:|",
	  ($calls[] | "| \(.tool) | `\(.args | tostring)` | \(.raw) | \(.mini) | \(.raw / 4 | round) | \(.mini / 4 | round) | \(.saved)% |"),
	  "",
	  "Calls: \($calls | length). Median saving: \($saved | median)%. Range: \($saved | min)% to \($saved | max)%.",
	  "Calls with no saving: \($saved | map(select(. <= 0)) | length).",
	  "Total: \($raw) → \($mini) chars (\((($raw - $mini) * 1000 / $raw | round) / 10)% fewer)."'
