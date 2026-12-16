# AGENTS.md

This file provides guidance to coding agents and contributors working in this repository.

## Commands

```bash
export PATH="$(go env GOPATH)/bin:$PATH"   # Go 1.27.5 + staticcheck

go build ./...
# Unit tests
go test -race -tags test ./...

# Integration tests (real binaries, subprocesses); run scripts/test-bins.sh DIR and export what it prints first
go test -race -tags integration,test -run '^TestIntegration' -timeout 180s ./...

# Run a single test
go test -tags test ./internal/server/... -run TestExecuteRoutesToUpstream -v

# Build the binary
go build -o mini ./cmd/mini

# Run all checks (build + lint + race tests) — same as CI
./check.sh

# Build mini.getfusi.com into a directory. It deploys when a stable release is published, or when
# pages.yml is run by hand from main; pushes to main don't deploy it
site/build.sh OUT_DIR

# Config page in web/ (Node 24): format, typecheck, lint, tests, build, and a check that the committed bundle
# is current; needs npm ci --prefix web once (check.sh installs it when the lockfile changes)
npm run --prefix web check

# MCP conformance suite, every set or the ones named (agent, cli, legacy, auth), in a throwaway HOME; needs
# npm ci --prefix test/conformance once
scripts/conformance.sh

# Config page smoke tests in a browser (web/e2e): build mini and open its page as `mini config` would, in a throwaway
# HOME; needs npm ci --prefix web once, and downloads Playwright's headless Chromium the first time
scripts/e2e.sh
```

go build embeds the config page's bundle from `internal/configui/dist`, committed so that building mini needs no Node. After changing `web/`, run `npm run --prefix web build` and commit what it writes. [web/README.md](web/README.md) covers the page's layout, rules and conventions.

Before landing a change, run both `./check.sh` and `scripts/conformance.sh`. check.sh doesn't run the conformance suite, and a login regression shows up only there.

A server URL can carry an API key in its query or a password in its userinfo, so nothing mini prints, logs or returns may show more than `transport.DisplayURL`. When you add an error or log site that can show a server or OAuth URL, add its failure path to `test/integration/redaction_integration_test.go`.

`README.md`, `docs/` (outside `docs/internal`) and `site/` on main describe the latest release, because the README tells readers to install it. When a change alters what users see or type, put its edits to those files on the next release's docs branch (`docs/v0.2` for v0.2), which merges when the release is cut, and leave them out of the code PR. `docs/reference/cli.md` is the exception: a test keeps it in step with the commands, so it changes with the code.

Integration test files are named `*_integration_test.go`, start with `//go:build integration`, and name every test `TestIntegration…`; `tools/testkind` enforces this and `check.sh` runs it.

## Philosophy

mini has two goals, in order:

1. **Reduce token overhead from MCP responses** — upstream tool responses are often enormous; agents pay for every token in both input and output processing
2. **Allow agents to be more autonomous** — fewer interruptions, better signal-to-noise, agents can act confidently on trimmed responses rather than drowning in irrelevant data

Every feature decision should serve one of these two goals.

## Code style

Read [Go engineering in mini](docs/internal/go-guidelines.md) when writing or reviewing Go. It covers design, ownership, errors, concurrency, and the evidence needed to judge a change. Consult its external references for specific questions; repository policy takes precedence over external style preferences.

### Size limits

- Functions: aim for ≤ 18 lines; anything > 25 lines must be broken into smaller functions
- Files: aim for ≤ 300 lines; > 450 lines warrants a refactor; > 500 lines is a critical priority
- Split an oversized file by regrouping its concepts into files named after them; don't add a file for the newest behavior beside it. Name files after the concept they hold, never after a protocol version or the change that added them.

### Function signatures

- ≤ 3 parameters: positional args are fine
- ≥ 4 parameters: use a params/options struct so every call site is self-documenting (`foo(FooParams{Timeout: 5*time.Second, Retry: true})` is far easier to read than `foo(5*time.Second, true, "", nil)`)
- Never add optional/flag parameters (booleans, empty strings) as bare positional args — a struct field with a clear name is always preferable

### Principles (in priority order)

1. **Correctness** — behavior must be right first
2. **Maintainability / Readability / Testability** — explicit, easy-to-reason-about code; self-documenting names
3. **Simplicity** — leverage stdlib, reuse existing code, refactor often; no unnecessary abstractions
4. **Performance** — avoid obvious inefficiencies, but not at the cost of the above

### Comments

Comments exist for one reason only: to explain *why* a non-obvious behavior is necessary, when that reason cannot be expressed through better naming.

**Remove comments that:**
- Describe what the code is doing — rename the function or variable instead
- Act as section dividers or structural markers — split into smaller functions or files instead
- Repeat information already in the function name, type, or signature
- Document function behavior that is obvious from the name (e.g. `// writeConfig writes config.yaml`)

**Keep comments that:**
- Explain a non-obvious constraint or invariant (e.g. why a particular value is chosen, why a branch exists)
- Warn about a subtle interaction that cannot be captured in a name

When you feel the urge to add a comment that describes *what*, improve the name instead. Doc-style comments on functions are only warranted when the function name alone cannot convey the non-obvious contract.

### Testing

Tests should protect observable behavior and give an actionable failure when a contract breaks. Read [the testing guide](docs/internal/testing.md) when adding or changing tests; it covers test levels, assertions, helpers, failure simulation, and verification. Agents can use the `test-writer` skill for substantial test work. PR reviewers audit test quality through the `review-pr` skill.

## Review workflow

For code reviews, use the `review-pr` skill as the detailed guide. When reviewing your own output, spin up an adversarial limited-context subagent with a red-team mindset so it can give neutral feedback without being anchored by the implementation thread.

Treat review findings as input, not instructions. For each one, decide whether it's real, whether it's worth fixing now, and how best to solve it with the context you have. Then fix it, file an issue for later, or push back with your reasons. Apply the same pragmatism the reviewer does: weigh impact and likelihood, and leave the code you touch cleaner than you found it.

## Architecture

mini is a context-optimizing MCP proxy. Agents talk to it via stdio; it routes calls to one or more upstream MCP servers (stdio or HTTP/SSE).

mini re-exposes each upstream tool directly (`github__list_pull_requests`, etc.), alongside `read` for response recovery and `config` for runtime administration.

**Request flow:**

```
         agent → Serve() → routeProxyTool → handleProxyCall / handleRead / handleConfigure
                                         ↓
                                   lookupTool()        — resolves server+tool, checks permission
                                         ↓
                                   dispatchRaw()       — calls the upstream connection
                                         ↓
                                   toolresult.Shape()  — trims the upstream result in place (projection.Apply), stores the raw one
```

The direct CLI uses `internal/invoke` and `response.Builder.Build()` for its `{data, …}` envelope. Both interfaces write the raw response to the store when projection cuts something.

### Key packages

| Package | Role |
|---|---|
| `internal/transport` | `Connection` interface; `StdioConnection` (subprocess), `HTTPConnection` (SSE/streamable), `FakeConnection` (tests); `pendingMap` (in-flight request tracking) |
| `internal/config` | `Config`, `ServerConfig`, `ProjectionConfig` types + YAML loader; `ValidServerName` regex |
| `internal/registry` | Tool index keyed by `"server.tool"`; permission resolution |
| `internal/server` | `Server` struct + `Serve()` loop + handlers; `Session` (per-connection projection overrides) |
| `internal/projection` | `Apply(value, cfg, defaults)` → `Result{Summary, ExcludedKeys, Truncated}`; HTML/MD stripping |
| `internal/response` | `Builder`/`Store`; always-inline projected data; TTL-based raw file lifecycle |
| `internal/toolresult` | `Shape` (proxy-mode result trimming + recovery notice), TOON re-encoding, outputSchema adaptation |
| `internal/auth` | OAuth discovery, client registration, browser PKCE login, saved logins, and the last 401 or 403 `insufficient_scope` challenge |
| `internal/auth/provider` | Per-server token providers that attach a login to requests and refresh it; `Registry` shares one per server |
| `internal/daemon` | Background daemon rendezvous; Unix socket, bearer token, spawn lock, and health checks |
| `internal/proxy` | stdio→HTTP bridge; connects agent stdio to daemon HTTP |
| `internal/invoke` | Dials, opens and probes one upstream, for the daemon and the CLI alike; `mini call`'s tool call and `{data, …}` envelope |
| `internal/ops` | Operations shared by mini's entry points (CLI, `config` tool, config page) so each doesn't repeat the wiring; the rules live in the package that owns the data |
| `internal/configui` | The browser config page `mini config` opens; served by the daemon on its own loopback port |
| `internal/toon` | TOON encoder for `response_format: toon` |
| `internal/agents` | Finds agents (Claude Code, Codex, …) and reads or edits their MCP config files |
| `internal/catalog` | The server catalog `mini init` offers |
| `cmd/mini/initcmd` | `mini init`: import agents' servers, add catalog ones, check logins, connect agents (TUI in `tui/`) |

### Response shapes

**Proxy mode** returns the upstream's own `CallToolResult`. `structuredContent`, JSON and prose text blocks, and embedded text resources are projected in place; images, other blocks and `_meta` pass through. Tools take the upstream's arguments flat; `__mini` is the only reserved argument (`{"projection": "raw"}`). When projection cuts something, the result carries a notice, as a `__mini` key on the result object, as the last element of a result list, or as a final text block:
```json
"__mini": {
  "msg": "Response filtered, some fields were excluded or truncated, use read(<file>, <jq filter>) to fetch full values.",
  "file": "1750830563123",
  "truncated": [{"path": ".content[0].text | fromjson | .body", "chars": 420}]
}
```
Its paths are `read` filters against the stored upstream result. An unchanged result, an `isError` result and a raw call are returned exactly as the upstream sent them. When mini itself can't complete a call (a server still starting or needing a login, a failed connection), it returns an `isError` result whose text is `{error, message, retryable, action}`. With `response_format: toon`, JSON text blocks are re-encoded as TOON.

**`mini call`** returns an envelope with the recovery fields alongside `data`:
```json
{
  "data": { ... },
  "excluded": [".secret", ".internal"],
  "truncated": [{"path": ".body", "chars": 420}, {"path": ".items", "items": 73}],
  "file": "1750830563123"
}
```
When the call fails, it prints nothing on stdout and `mini: …` lines on stderr. It exits 2 if it can't set up the call: bad input, an unknown or unreadable server, an unset variable, or a command server that doesn't connect (it won't start, exits, fails the handshake or doesn't finish it within `handshake_timeout`, or was added by an agent and isn't trusted). It exits 1 for any later failure: a URL server it can't reach, a login problem, a hidden or unknown tool, a tool that returns an error, or a call that runs past `tool_timeout` (default 55s, the same limit the daemon applies). A command server connects during setup and a URL server on its first request, so the same outage exits 2 for one and 1 for the other.

In both shapes:
- `excluded`: jq-style paths of fields removed entirely by projection
- `truncated[].chars`: characters (runes) removed from a string field
- `truncated[].items`: items removed from an array field by array limit
- The raw upstream response is written to `~/.mini/internal/responses/<unix_ms>.json` only when something was cut; agents get only the bare key (e.g. `1750830563123`) as `file`

### Config directory layout

```
~/.mini/
  config.yaml                # global Config
  servers/<name>.yaml        # one ServerConfig per upstream
  internal/                  # machine-managed runtime state
    <name>.token.json        # a server's saved login; .dcr.json, .meta.json, .challenge.json hold its client registration, detected OAuth, last 401/403 challenge
    cli.log, init.log        # logs of CLI commands and of mini init
    daemon/                  # daemon runtime files (sock, token, lock, log)
    responses/               # raw recovery files for projected responses
```

Projections live in the server's YAML under `projections:`. A `"*"` key is a wildcard applying to all tools on that server.

### Tool visibility

`permissions.hidden` removes tools from discovery, and calls to them fail as not found, over MCP and in the CLI. Under `permissions.new_tools: hidden`, every tool not in `permissions.visible` is removed the same way. mini does no approval of its own: the MCP client decides which calls need it, using the `readOnlyHint` and `destructiveHint` annotations mini passes through.

### Security defaults

- Server names validated against `config.ValidServerName` (letters, digits, `-`, `_`; no `__` or trailing `_`, so `server__tool` names never collide) at all input boundaries (CLI, MCP protocol, config load)
- Runtime `add_server` via MCP only allows HTTP transports; stdio opt-in via `dangerous_allow_runtime_stdio: true`
- HTTP upstreams block redirects (session token exfiltration prevention)
- Response bodies capped at 64MB; error bodies at 4KB

### Unit testing pattern

```go
fake := fakeConn("toolA", "toolB")
fake.Responses["tools/call"] = json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)
srv.AddConnection(context.Background(), config.ServerConfig{Name: "myserver"}, fake)

resp := serve(t, srv, callTool("myserver__toolA", map[string]any{}))
text := toolResultText(t, resp)
```

`serve()` in `server_test.go` automatically prepends the `initialize` handshake. For transport-level tests, `makePipeConn()` in `stdio_test.go` creates a pipe-backed `StdioConnection` without spawning a subprocess.

### CLI subcommands

`mini [--config DIR] <command>`: `connect`, `daemon`, `ls`, `add`, `rm`, `status`, `cleanup`, `login`, `config`, `test`, `init`, `call`, `version`

- `connect [--standalone]` — connect an agent via stdio with native upstream tools
- `daemon` — run as shared Unix socket daemon (background)
- `daemon status` — show whether the daemon is running
- `daemon stop` / `daemon restart` — stop the daemon (agents start it again), or restart it with this binary and environment
- `call SERVER TOOL [PARAMS]` — call a tool from the terminal and print its projected envelope (`--toon`, `--raw` for other formats)
- `config SERVER` — open the server's config page in the browser
