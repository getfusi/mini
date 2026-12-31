# Security

mini sits between AI agents and upstream MCP servers. This document describes the threat model, the mitigations in place, and known limitations.


## Threat model

mini is primarily a trust boundary between **untrusted agent output** (tool responses that may contain attacker-controlled text) and **user-controlled resources** (API tokens, local processes, config files).

The key adversary is **prompt injection via tool responses**: malicious content returned by an upstream tool (a GitHub issue body, a web page, a database row) that instructs the agent to call mini tools in ways that exfiltrate credentials or execute unintended commands.

Secondary adversaries are **malicious upstream servers** configured by a user with bad YAML or a supply-chain-compromised config.

Out of scope: a fully compromised host OS, or an attacker who can write to `~/.mini/`.


## Mitigations

### Prompt injection — `add_server`

The highest-risk MCP tool mini exposes to agents is `add_server` (via `config`), because it can register a new upstream server at a URL controlled by the caller. Like `mini add`, it saves the server to `servers/<name>.yaml`, so whatever it accepts also runs on every later start. What it accepts, and how it saves, connects and rolls back, is in `internal/server/config_tool_servers.go`.

**`agent_added: true`**: the saved file records that an agent supplied the server's address or command, and mini keeps treating it as untrusted until the user deletes that line:
- every connection re-checks resolved addresses at dial time (see SSRF blocking below);
- a command it runs starts only while `dangerous_allow_runtime_stdio` is on, so turning the setting off and running `mini daemon restart` stops commands agents added earlier;
- every request its login makes (discovery, registration, token exchange and refresh) is held to public addresses too, and its login page, registration and token endpoints must use HTTPS. So must the server's own address, because the token is sent there: over plain HTTP mini refuses the login. These checks cover mini's own requests. For the login page they cover only the address mini was given, not where the browser goes from there.

**Logging in**: an agent can add any public HTTP server, including one that needs a browser login. `add_server` starts the login and returns its link. When an agent starts a login to an `agent_added` server through mini's `config` tool, mini never opens the browser. An agent with a terminal can still run `mini login`, which does, or `mini add`, which saves the server without `agent_added`. If mini finds no login it can use, or the server needs a token, the add is undone.

**The remaining risk is a fake server.** A server outside the catalog names its own login page and token endpoint. A fake one can name a real vendor's page and its own token endpoint, so a login the user approves on the real page goes to the fake server, which can then act as the user. A vendor where the user already approved mini may not even ask. If the vendor names itself in its reply (`iss`), mini's check stops a fake server that uses its own token endpoint. But a fake one can also name the real vendor as its login server, and then only a vendor that ties its tokens to the server they are for (`resource`) stops it. If mini opened the browser itself, such a login could finish before the user saw anything, so it leaves that to the user. It tells the agent to show the user the server's address and the site they'll sign in at, and to give them the link only if they say both look right. An agent can ignore that, so before opening the link check that you asked for this server and that its own address, not just the login page, is the company's.

**Catalog servers** don't have that risk, because their address is mini's choice, not the agent's. When the URL names a browser-login server in mini's catalog, `add_server` saves the catalog's own URL without `agent_added`, as `mini add` would. mini opens the login page itself, and a vendor that already approved mini may not ask again, so an agent could connect a catalog server without a click.
- The match (`ops.CatalogLoginURL`) is on scheme, host, port and path. Only the ASCII case of the scheme and host, a default or empty port and the slash after a bare host may differ. Anything else, such as a lookalike host, another path or a query, makes it an ordinary agent-added server.
- The catalog is the one built into the binary (`catalog/v1.json`). The copy `mini init` downloads is unsigned and isn't used here.

The login `add_server` starts never cancels one already open for another server. An agent that calls `login` explicitly for a server takes over the callback port from another server's login only while that one still waits in the browser.

**Only the connection is taken from the agent** (`agentServerConfig`): the saved server keeps the agent's `transport`, `url`, `command` and `args`, and every other field keeps mini's default. That includes fields added to the config later. So an agent can't set:

- `auth` — a crafted auth config with a malicious `token_url` would receive the PKCE `code` + `code_verifier` during an OAuth exchange, enough to mint a token on behalf of the user. mini finds the endpoints itself, from the server, with the checks above.
- `headers` — a crafted header map like `{"Authorization": "Bearer <stolen-token>"}` plus an attacker URL would silently forward the token on every subsequent call.
- `env` — credentials injected as environment variables into a spawned command.
- `projections` and `permissions` — agents change these only through `update_config`.
- timeouts — a handshake that never ends would hold the name's lock, and a zero tool timeout removes every call deadline.

Headers, env and auth are the only server fields where `${VAR}` expands, so leaving them out also keeps an agent's server from reading the user's environment. A `${VAR}` in `url`, `command` or `args` fails to load, so `add_server` refuses it.

**Reusing a name**: `add_server` refuses a name that is already configured or running (remove it with `remove_server` first). Adding or removing a server deletes the OAuth token, client registration and OAuth marker stored under its name, because those are keyed by name alone: a server reusing the name would otherwise be sent the old one's token. `add_server` and `remove_server` stop a token refresh or browser login still running for the name before they delete the token, so neither can save it back, and a login that finishes after a remove or a re-add is refused. A saved login also records the server URL, client and token endpoint it was made for. mini refuses it once the URL or `client_id` changes, or a configured `token_url` differs, and refreshes it only at the recorded endpoint. Bundled vendor auth is picked by an HTTP server's host alone, never by a `command` on it.

**Comparing hosts**: a server's address may use non-ASCII letters. mini compares hosts by the ASCII (`xn--`) name it connects to, so an address that only looks like a vendor's never gets that vendor's login settings.

**`remove_server` deletes config**: like `mini rm`, it deletes `servers/<name>.yaml` for any server, including ones the user added. This is deliberate: the config tool does what the CLI does unless an action could gain an agent something, and removing a server can only lose things. The cost is that an agent can permanently delete config the user wrote, or remove a server and add another under its name. Block the `config` tool in the MCP client to keep agents from changing servers.

**SSRF blocking** (`internal/transport/ssrf.go: ValidateURL`):

`add_server` URLs are validated before use. URLs the user writes into config are trusted:
- Scheme must be `http` or `https`
- Loopback hostnames (`localhost`, `*.localhost`) are blocked
- Private TLDs (`.local`, `.internal`) are blocked
- Direct IP references to private ranges are blocked: `127.0.0.0/8`, `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `169.254.0.0/16` (IMDS), `100.64.0.0/10`, `::1/128`, `fc00::/7`, `fe80::/10`, `0.0.0.0/8`
- IPv4-in-IPv6 addresses (`::ffff:127.0.0.1`) are unmapped before range checks

Apart from catalog servers, a server added by `add_server` is saved with `agent_added: true`, so every connection to it, including after a restart, re-checks the resolved IP at dial time. That covers DNS rebinding and a hostname that resolves to a private address. A catalog server skips the dial-time check, like one the user added: its host is a vendor's, and HTTPS stops another machine from answering for it.

**Mitigation**: For defense in depth, deploy mini behind a network policy or firewall that blocks egress to private IP ranges (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 127.0.0.0/8) from the mini process.

**Redirect blocking** (`internal/transport/http.go`):

HTTP upstreams follow zero redirects. A redirect to an attacker URL would bypass the SSRF check performed at config time.

### Server name validation

Server names are validated at every input boundary: CLI flags, MCP protocol `add_server` calls, and config file loading. They may use letters, digits, `-` and `_`, which prevents path traversal via names like `../../../etc` that could escape `~/.mini/servers/`. They may not contain `__` or end in `_`: agents see `server__tool`, so `notes_` would offer the same tool names as `notes` and its calls would reach `notes`.

### HTTP transport only for runtime `add_server`

Agents can only register HTTP upstreams via `add_server` by default. Stdio subprocess execution from agent-controlled commands requires `dangerous_allow_runtime_stdio: true` in global config — an explicit opt-in that surfaces the risk to the user.

**Warning**: When `dangerous_allow_runtime_stdio: true` is set, agents can supply arbitrary `command` and `args` to `add_server`. Because `exec.CommandContext` does not use a shell, shell metacharacter injection is not possible, but **there is no allowlist** — any binary on the host can be executed. This flag grants the agent near-arbitrary command execution on the host, and because `add_server` saves the server, the command runs again on every later start. Only enable it when you fully trust every agent that connects to this mini instance.

`dangerous_allow_private_urls: true` disables SSRF URL validation on `add_server` and the dial-time check, allowing upstreams that resolve to private/loopback addresses. This is intended for test environments where upstream MCPs run on localhost. Do not enable in production.

### Header injection

HTTP header values containing CR, LF, or NUL characters are rejected by Go's `net/http` package before being forwarded to upstreams, preventing header injection attacks.

### Local connections

Agents connect to mini over stdio. The shared daemon listens on a Unix socket in a directory only the current user can open (see [Daemon](#daemon)). It opens TCP ports only on this computer: the config page's, while a page link or session is live (see [Config page](#config-page)), and one that a browser login returns to, while the login is open.

### Session ID

HTTP session IDs are generated with `crypto/rand` (not PID- or time-based) and validated on receipt: regex `^[a-f0-9-]{32,128}$` (minimum 32 chars, hex + hyphens) plus a programmatic check requiring ≥ 16 hex characters to prevent all-hyphen IDs with no real entropy. This prevents session store DoS via unbounded unique IDs.

### Request body size

Requests to the daemon are capped at 1MB (`internal/server/http_validate.go`). With `--no-daemon`, messages over stdio are capped at 64MB. Tool arguments should be kilobytes; a 1MB limit is a 1000× safety margin that still prevents heap exhaustion from malformed/injected inputs.

### Response body size

Upstream response bodies are capped at 64MB. Error bodies from upstreams are capped at 4KB.

### Response file security

Response files written to `~/.mini/internal/responses/` use:
- `0700` directory permissions (restricts access to the running user)
- `0600` file permissions
- Timestamp-based filenames (Unix milliseconds, e.g. `1764300000000.json`). Names are not cryptographically random, but the `0700` directory permission limits access to the owning user, so unguessable names are not required.

The `read` tool (proxy mode) validates requested paths using `filepath.EvalSymlinks` before checking they are within the response directory. Symlinks inside the store that point outside it are rejected — a symlink escape would allow reading arbitrary files accessible to the process user.


## Tool permissions and approval

A tool that is `disabled` under `permissions.tools`, or has no line there under `new_tools: disabled`, is left out of discovery, and calls to it fail as not found, over MCP and in `mini call`. The config page still lists disabled tools and can run them, on purpose: it is where the user decides what to disable.

Agents can turn tools on and off too, through the `config` tool's `update_config`. So disabling a tool keeps agents from using it by accident; it doesn't stop an agent that sets out to turn it back on. To prevent that, block the `config` tool in the MCP client.

mini does not approve calls. Over MCP it exposes upstream tools directly with their `readOnlyHint` and `destructiveHint` annotations, so use your MCP client's approval settings for writes. `mini call` runs any enabled tool; gate it with your agent's shell permission rules.


## OAuth security

The PKCE flow in `internal/auth/oauth.go` correctly:
- Generates a fresh `code_verifier` and `state` nonce per flow
- Validates `state` on callback before accepting the code
- Refuses authorization server metadata whose `issuer` differs from the server it was fetched for, and checks the callback's `iss` against that issuer before the code goes to any token endpoint (RFC 9207 mix-up defense)
- Accepts the callback once, and closes the callback server when the login finishes
- Flushes the HTTP response before signaling (prevents truncation when the server closes)
- When the server publishes no resource metadata, sends its URL as the RFC 8707 `resource` without query or userinfo, so a key in the server URL doesn't reach the authorization server. A `resource` the server publishes is sent as published, query included, as RFC 9728 requires

OAuth endpoints (`auth_url`, `token_url`) in server config files are user-managed and are not validated for SSRF — these are trusted user-authored values, not agent-provided ones. If an agent adds a server via `add_server`, `sc.Auth` is stripped entirely before the server config is stored (see Prompt injection section above).


## URLs in output

Errors, logs, `mini status` and the config page show a server or OAuth URL as `transport.DisplayURL` makes it: scheme, host and path, with no query or userinfo. Request errors are cut down where mini makes the request, and every log handler redacts URLs as a backstop. `test/integration/redaction_integration_test.go` runs each failure path with a keyed URL. The path is kept, so a service that puts its key in the path (Zapier-style `/s/<key>/`) still shows it; put such a key in a header instead where the service allows it.

When a login provider refuses a login or its renewal, the error shows what it said, up to 300 characters. The secrets mini sent it (refresh token, login code and verifier, client secret) are replaced by labels. A client secret of 20 characters or more shows its last four. mini hides the exact values it sent, so it can't recognise one the provider cut short.

## Config page

`mini config SERVER` opens a page for one server, served by the daemon:

- It listens on `127.0.0.1` on a random port, only while a link or session is live, and closes the port once the last one expires.
- The link carries a one-time token in its fragment. The token works once, within 10 minutes, and is exchanged for a bearer that the page keeps in the tab's `sessionStorage`; the page then drops the token from its address bar. A session lasts an hour after the user's last action, and never more than 8 hours.
- Every request must name the page's own `Host`, carry no `Origin` other than the page's, and post only `application/json`. That rejects DNS rebinding, cross-site requests and form posts from other sites open in the same browser. The page sends a strict `Content-Security-Policy`, `Referrer-Policy: no-referrer` and `X-Content-Type-Options: nosniff`.
- A session can list, enable, disable and run only the servers its link was opened for. Running a tool uses the user's credentials, so the bearer is as sensitive as the user's tokens.

### Opening the browser

Other local users can read every process's command line (`ps` on macOS, `/proc` on Linux). So mini never passes a URL that carries a secret, such as the config page link or an OAuth authorization URL with its `state` and PKCE challenge, to the browser opener. It writes a `0600` launcher page with an exclusive random name in `~/.mini/internal/launch/`, which redirects the browser with `no-referrer`, and opens that file. Launchers are removed after ten minutes, or the next time mini opens one if it wasn't running then. The URL is also printed to the user's terminal in case the browser can't read the file.

### Loopback logins on shared hosts

OAuth logins return to `http://localhost:<port>/callback` ([RFC 8252](https://www.rfc-editor.org/rfc/rfc8252) loopback redirect). Loopback is shared by every user on the machine. Another local user who learns a login's authorization URL could complete it with their own account, and mini would then hold their token. Keeping the URL out of argv closes the easy path. On a host you share with people you don't trust, also avoid pasting the printed URL anywhere they can read it.

## Daemon

The daemon listens on `~/.mini/internal/daemon/daemon.sock`. Each time it starts, the daemon restricts `internal/daemon/` to the current user (`0700`). The socket is set to `0600`, and every request except the health check also needs the bearer token stored in `daemon.token`. Liveness is verified with an HTTP health check over the socket; a stale socket left by an unclean exit is reclaimed only after that check fails.

mini creates the config directory as `0700`, but doesn't change the permissions of one that already exists. If other users can read your `~/.mini`, they may be able to read a `config.yaml` or server file you created yourself, and any token in it. `chmod 700 ~/.mini` closes it to them.

The daemon HTTP server sets `ReadHeaderTimeout: 5s` to prevent slowloris-style attacks. No `WriteTimeout` is set because `tool_timeout` limits each call (55 seconds by default, and `0` means no limit) — a fixed write timeout would silently truncate responses for tools with long but legitimate timeouts.


## Reporting vulnerabilities

Please report vulnerabilities privately, never in a public issue, pull request or discussion:

- on GitHub, through [private vulnerability reporting](https://github.com/getfusi/mini/security/advisories/new), or
- by email to security@getfusi.com.

Include the mini version (`mini version`), what an attacker can do, and steps to reproduce. We'll acknowledge your report, keep you updated while we fix it, and credit you in the advisory if you'd like. Please don't disclose the issue publicly until a fix is released.
