# CLI reference

<!-- Generated from the commands by TestCLIReference_matchesTheCommands in cmd/mini. Change the commands, then run
     go test -tags test ./cmd/mini -run TestCLIReference -update -->

Every mini command, with its arguments and flags. `mini COMMAND --help` prints the same in your terminal. Every command also takes the `--config DIR` flag listed under [mini](#mini).

## mini

mini sits between your agents and the servers they use.

```
mini [--config DIR] [flags]
```

mini sits between your AI agents and the MCP servers they use, like GitHub, Linear and Slack.
You choose what each tool sends back and which tools your agents see.

New here? Run `mini init` to bring in the servers your agents already use and pick more from the catalog.

| Flag | Description |
|---|---|
| `--config DIR` | use the config directory DIR (default `~/.mini`) |
| `-v, --version` | version for mini |

## mini add

Add a server.

```
mini add NAME (--url URL | -- CMD [ARGS...]) [flags]
```

Add a server by its URL with --url, or by the command that starts it after --,
which passes every argument to the command unchanged. To import the servers an AI tool
has, run mini init --from AGENT|PATH.

Examples:

```bash
mini add api --url https://example.com/mcp
mini add local -- npx -y server-package
```

| Flag | Description |
|---|---|
| `--header string` | HTTP header as Key=Value (repeatable) |
| `--no-connect` | skip the connection check and the login |
| `--url string` | HTTP/SSE server URL |

## mini call

Call a server's tool from the terminal (exits 1 if the tool fails).

```
mini call SERVER TOOL [PARAMS] [flags]
```

PARAMS is a JSON object of tool arguments, or - to read it from stdin. `mini ls SERVER TOOL` lists a tool's arguments.

Examples:

```bash
mini call deepwiki read_wiki_structure '{"repoName": "facebook/react"}'
echo '{"repoName": "facebook/react"}' | mini call deepwiki read_wiki_structure -
```

| Flag | Description |
|---|---|
| `-j, --json` | JSON output (projected envelope, default) |
| `-t, --toon` | TOON format (token-oriented object notation) |
| `-r, --raw` | raw upstream response, no projection |
| `--projection string` | try this projection (JSON) on this call instead of the saved one; saves nothing |

## mini cleanup

Delete stored results that have expired.

```
mini cleanup
```

## mini config

Open a server's page in your browser to see and manage its tools.

```
mini config SERVER
```

## mini connect

What agents run to reach mini; add it to an agent's MCP settings.

```
mini connect [flags]
```

| Flag | Description |
|---|---|
| `--log-level string` | log level (debug\|info\|warn\|error) |
| `--standalone` | skip daemon detection, serve directly (useful for debugging) |

## mini daemon

Run mini in the background for your agents; they start it for you.

```
mini daemon [flags]
```

| Flag | Description |
|---|---|
| `--log-level string` | log level (debug\|info\|warn\|error) |

## mini daemon restart

Restart mini with this version and your current environment, keeping agents connected.

```
mini daemon restart
```

## mini daemon status

Show whether mini is running in the background.

```
mini daemon status
```

## mini daemon stop

Stop the running mini; agents start it again when they next need it.

```
mini daemon stop
```

## mini init

Set up mini: bring in your servers, pick more, log in and connect your agents.

```
mini init [flags]
```

Set up mini in four steps:\
&nbsp;&nbsp;1. bring in the servers Claude Code, Codex, Cursor and your other agents use,\
&nbsp;&nbsp;2. pick more from mini's catalog,\
&nbsp;&nbsp;3. log in to the servers that need a browser login,\
&nbsp;&nbsp;4. connect mini to your agents, backing up each settings file it changes.\
Servers that are already in mini are never changed.

With --import, --from or --add, init asks nothing: it adds those servers, leaves logins and
agent settings alone, and prints what is left to do.

Also `mini setup`.

Examples:

```bash
mini init
mini init --import
mini init --from cursor
mini init --add linear,sentry
```

| Flag | Description |
|---|---|
| `--add strings` | catalog servers to add, without asking (comma-separated names) |
| `--from string` | import the servers of one agent (claude-code, claude-desktop, codex, cursor) or config file, without asking |
| `--import` | import the servers of every agent found, without asking |

## mini login

Log in to a server in your browser.

```
mini login NAME
```

## mini ls

List servers, a server's tools, or one tool's details.

```
mini ls [SERVER] [TOOL]
```

List configured servers and check their connections. With SERVER, list its tools and the hints each gives about what it does. With SERVER and TOOL, show the description and arguments.

Also `mini list`.

Examples:

```bash
mini ls
mini ls notion
mini ls notion notion-search
```

## mini prompt

Print one of mini's prompts, such as tune-server.

```
mini prompt [NAME [SERVER]]
```

Prints the instructions of one of mini's prompts, for an agent that can't run it from its own prompt list. With no NAME, lists the prompts. With SERVER, the instructions name that server.

Examples:

```bash
mini prompt
mini prompt tune-server linear
```

## mini rm

Remove a server.

```
mini rm NAME
```

Also `mini remove`.

## mini status

Check each server's connection.

```
mini status
```

## mini test

Check every server for scripts and CI; exits 1 if any fails.

```
mini test [flags]
```

| Flag | Description |
|---|---|
| `--timeout duration` | per-upstream connect timeout (default `30s`) |

## mini version

Print mini's version.

```
mini version
```
