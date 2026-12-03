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
which passes every argument to the command unchanged. One --from-* flag imports
another app's servers instead.

Examples:

```bash
mini add api --url https://example.com/mcp
mini add local -- npx -y server-package
```

| Flag | Description |
|---|---|
| `--from-claude string` | import from Claude Desktop / Claude Code config JSON |
| `--from-codex string` | import from Codex config.toml |
| `--from-cursor string` | import from Cursor mcp.json config |
| `--from-openclaw string` | import from OpenClaw (MoltBot) openclaw.json config |
| `--header string` | HTTP header as Key=Value (repeatable) |
| `--no-connect` | skip connectivity check and OAuth authorization |
| `--url string` | HTTP/SSE server URL |

## mini auth

Log in to a server in your browser.

```
mini auth NAME
```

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
| `-r, --raw` | raw upstream response, no projection |
| `-t, --toon` | TOON format (token-oriented object notation) |

## mini cleanup

Delete stored results that have expired.

```
mini cleanup
```

## mini completion

Generate the autocompletion script for the specified shell.

```
mini completion
```

Generate the autocompletion script for mini for the specified shell.
See each sub-command's help for details on how to use the generated script.

## mini completion bash

Generate the autocompletion script for bash.

```
mini completion bash
```

Generate the autocompletion script for the bash shell.

This script depends on the 'bash-completion' package.
If it is not installed already, you can install it via your OS's package manager.

To load completions in your current shell session:

	source <(mini completion bash)

To load completions for every new session, execute once:

#### Linux:

	mini completion bash > /etc/bash_completion.d/mini

#### macOS:

	mini completion bash > $(brew --prefix)/etc/bash_completion.d/mini

You will need to start a new shell for this setup to take effect.

| Flag | Description |
|---|---|
| `--no-descriptions` | disable completion descriptions |

## mini completion fish

Generate the autocompletion script for fish.

```
mini completion fish [flags]
```

Generate the autocompletion script for the fish shell.

To load completions in your current shell session:

	mini completion fish | source

To load completions for every new session, execute once:

	mini completion fish > ~/.config/fish/completions/mini.fish

You will need to start a new shell for this setup to take effect.

| Flag | Description |
|---|---|
| `--no-descriptions` | disable completion descriptions |

## mini completion powershell

Generate the autocompletion script for powershell.

```
mini completion powershell [flags]
```

Generate the autocompletion script for powershell.

To load completions in your current shell session:

	mini completion powershell | Out-String | Invoke-Expression

To load completions for every new session, add the output of the above command
to your powershell profile.

| Flag | Description |
|---|---|
| `--no-descriptions` | disable completion descriptions |

## mini completion zsh

Generate the autocompletion script for zsh.

```
mini completion zsh [flags]
```

Generate the autocompletion script for the zsh shell.

If shell completion is not already enabled in your environment you will need
to enable it.  You can execute the following once:

	echo "autoload -U compinit; compinit" >> ~/.zshrc

To load completions in your current shell session:

	source <(mini completion zsh)

To load completions for every new session, execute once:

#### Linux:

	mini completion zsh > "${fpath[1]}/_mini"

#### macOS:

	mini completion zsh > $(brew --prefix)/share/zsh/site-functions/_mini

You will need to start a new shell for this setup to take effect.

| Flag | Description |
|---|---|
| `--no-descriptions` | disable completion descriptions |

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
&nbsp;&nbsp;3. log in to the servers that sign in through a browser,\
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
