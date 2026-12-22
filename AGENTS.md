# AGENTS.md

Guidance every coding agent and contributor needs on nearly every task in this repository. Keep it to rules and pointers: behaviour detail belongs in code, tests and `docs/internal`, where it is checked and doesn't drift.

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

# Build mini.getfusi.com into a directory (deploys on a stable release, not on pushes to main)
site/build.sh OUT_DIR

# Config page in web/ (Node 24): format, typecheck, lint, tests, build, bundle check; needs npm ci --prefix web once
npm run --prefix web check

# MCP conformance suite (all sets, or agent, cli, legacy, auth); needs npm ci --prefix test/conformance once
scripts/conformance.sh

# Config page smoke tests in a headless browser (web/e2e); needs npm ci --prefix web once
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

mini is a context-optimizing MCP proxy. Agents talk to it via stdio; it routes calls to one or more upstream MCP servers (stdio or HTTP/SSE). It re-exposes each upstream tool directly (`github__list_pull_requests`), alongside `read` for response recovery and `config` for runtime administration.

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

Proxy mode returns the upstream's own result, trimmed in place, with a `__mini` notice (a `file` and the paths cut, for `read`) when something was cut; `internal/toolresult` owns this. `mini call` instead prints a `{data, excluded, truncated, file}` envelope built in `internal/response`; its exit codes are decided in `cmd/mini/call.go`. Either way the raw response is stored under `~/.mini/internal/responses/` only when something was cut.

Config lives in `~/.mini/`: `config.yaml`, one `servers/<name>.yaml` per upstream (projections and permissions go there), and machine-managed state under `internal/`. [docs/configuration.md](docs/configuration.md) covers the format.

### Key packages

| Package | Role |
|---|---|
| `internal/transport` | Upstream connections: stdio, HTTP, and a fake for tests |
| `internal/config` | Config types, YAML loading, server name validation |
| `internal/registry` | Tool index and permission resolution |
| `internal/server` | The MCP server loop, handlers and per-session state |
| `internal/projection` | Trimming rules applied to a response |
| `internal/response` | `mini call` envelope and the raw response store |
| `internal/toolresult` | Proxy-mode result trimming, recovery notice, outputSchema |
| `internal/auth` | OAuth discovery, registration, browser login, saved logins |
| `internal/auth/provider` | Per-server tokens attached to requests, with refresh |
| `internal/daemon` | Background daemon: socket, token, spawn lock, health checks |
| `internal/proxy` | Bridges an agent's stdio to the daemon |
| `internal/invoke` | Connects to one upstream; `mini call`'s tool call |
| `internal/ops` | Operations shared by the CLI, `config` tool and config page |
| `internal/configui` | The browser config page `mini config` opens |
| `internal/toon` | TOON encoder for `response_format: toon` |
| `internal/agents` | Finds agents and edits their MCP config files |
| `internal/catalog` | The server catalog `mini init` offers |
| `cmd/mini/initcmd` | `mini init` flow and its TUI |

[docs/reference/cli.md](docs/reference/cli.md) lists the CLI commands.

### Security defaults

- Server names validated against `config.ValidServerName` (letters, digits, `-`, `_`; no `__` or trailing `_`, so `server__tool` names never collide) at all input boundaries (CLI, MCP protocol, config load)
- Runtime `add_server` via MCP only allows HTTP transports; stdio opt-in via `dangerous_allow_runtime_stdio: true`
- HTTP upstreams block redirects (session token exfiltration prevention)
- Response bodies capped at 64MB; error bodies at 4KB
- Disabled tools (`disabled` under `permissions.tools`, or without a line there under `new_tools: disabled`) are removed from discovery and fail as not found, over MCP and in the CLI. mini does no approval of its own: it passes `readOnlyHint` and `destructiveHint` through for the client to decide.
