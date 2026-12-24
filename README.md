# mini

**mini** sits between your agents and their [MCP](https://modelcontextprotocol.io) servers. It lets you:

- remove fields your agents don't need
- turn off tools you don't want agents to call, e.g. writes and deletes
- cap the length of long fields, e.g. bodies and descriptions
- call any MCP tool from your terminal: `mini call github get_me`

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/call-flow-dark.svg">
  <img alt="Your tools send a full answer to mini, you choose what passes, and your agent gets a trimmed answer" src="docs/images/call-flow-light.svg">
</picture>

**Before:** one pull request from a `list_pull_requests` page:

```jsonc
{
  "number": 83077,
  "title": "cmd/compile: avoid copying byte slices in read-only string ranges",
  // a long description
  "body": "Reuse a byte slice's backing storage…",
  "user": {
    "login": "gopher",
    "profile_url": "https://github.com/gopher",
    "avatar_url": "https://avatars.githubusercontent.com/u/1234567?v=4"
  }
}
```

**After:** what the agent gets through mini:

```jsonc
{
  "number": 83077,
  "title": "cmd/compile: avoid copying byte slices in read-only string ranges",
  // capped at 2,000 characters
  "body": "Reuse a byte slice's backing storage…",
  "user": {
    "login": "gopher",
    "profile_url": "https://github.com/gopher"
    // avatar_url removed
  }
}
```

<sub>An illustration of mini's GitHub settings, not a measurement.</sub>

When mini cuts a long text, a mark shows where, and the agent can fetch the rest with mini's `read` tool. Full responses are stored for a while so the agent doesn't have to repeat the request. Small cuts that wouldn't pay for that note aren't made. Excluding a field saves tokens, but it doesn't hide data from your agent. To keep a tool's data from your agents, disable the tool, and block mini's `config` tool in your agent's settings so the agent can't turn it back on.

The full docs are on [mini.getfusi.com/docs](https://mini.getfusi.com/docs/), and in [docs/](docs/) here.

## Install

```bash
# Homebrew
brew install --cask getfusi/tap/mini

# Install script
curl -fsSL https://mini.getfusi.com/install.sh | sh

# Go
go install github.com/getfusi/mini/cmd/mini@latest
```

## Connect to your agents

### Quick setup: mini init

```bash
mini init
```

`mini init` walks you through setup:

- Imports the MCP servers your agents already use
- Lets you add more from mini's catalog
- Logs you in to servers that need it
- Connects mini to your agents

### Manual setup

Register `mini connect` as an MCP server:

```bash
claude mcp add -s user mini -- mini connect   # Claude Code
codex mcp add mini -- mini connect            # Codex
```

Any other client takes the same command in its MCP config:

```json
{
  "mcpServers": {
    "mini": { "command": "mini", "args": ["connect"] }
  }
}
```

Your agent sees each upstream tool under the `mini` server, named like `github__list_pull_requests`.

## Add a server and make your first call

### Example: GitHub MCP

```bash
# Export a token first. The single quotes below keep the variable out of the
# server file; mini reads it from your environment when it connects.
export GITHUB_TOKEN=...

# Add the server
mini add github \
  --url https://api.githubcopilot.com/mcp \
  --header 'Authorization=Bearer ${GITHUB_TOKEN}'

# Check it connected
mini status

# Try a call
mini call github list_pull_requests '{"owner":"golang","repo":"go","perPage":5}'
```

mini recognizes GitHub's URL and installs its bundled projections. Every tool is enabled, and your MCP client's approval settings control writes.

### Other servers

```bash
mini add linear --url https://mcp.linear.app/mcp   # OAuth: mini add opens the login
mini add sentry --url https://mcp.sentry.dev/mcp
mini add slack  --url https://mcp.slack.com/mcp
mini add atlassian --url https://mcp.atlassian.com/v2/mcp
```

To skip the `mini init` questions, use `mini init --import` (every agent found), `mini init --from cursor` (one agent or config file), or `mini init --add linear,sentry` (catalog servers). These leave logins and agent configs alone and print what's left to do.

mini works with any MCP server, and ships with [extra trimming rules](internal/defaults/projections/) for some popular ones, such as GitHub and Notion.

## See and manage a server's tools

`mini config github` opens GitHub's page in your browser.
- **What the page shows:** every tool, with its description, the arguments it takes, and whether it's enabled. Tools are grouped into Read only, Makes changes, Destructive and Not labelled, going by the hints the server gives, and a filter narrows a long list.
- **After a login:** the page says the server is connected, then sums up its tools by kind, with the list folded behind Review. `mini config` shows the list straight away. Either way, each kind starts folded; click its heading to open it.
- **Turning tools off:** switch a tool to Disabled or back to Enabled, then Apply. mini saves the change to `servers/github.yaml`, and your agents' tool list changes right away, with no reconnect.
- **Trying a tool:** expand it, open Try it, fill in the arguments and Run it to see what your agent would get back, and how many tokens mini saved.
- **Getting help from your agent:** copy the prompt on the page into your agent. It helps you choose which tools to keep and what to trim.
- **When something's wrong:** if the server is still connecting, needs a login or a token, can't start, or has a mistake in its file, the page says so and what to do.

The page is private to you: it runs on `127.0.0.1` and opens with a one-time link.

## How it works

mini runs on your machine. When your agent calls a tool, mini forwards the call to the server that owns it, trims the response with that tool's projection, and returns the result.

## One mini for all your agents

All your agent sessions share one mini, so each upstream server gets one connection instead of one per chat. `mini connect` starts the shared daemon when it isn't running, and replaces one left running by an older mini after an upgrade. Check it with `mini daemon status`.

The daemon keeps the environment it started with. If the app that started it never read your shell profile, as apps opened from the Dock don't, mini reads the variables your server files use (`${VAR}`) from your login shell when it starts. After you set or change one of those variables, or install a command a server runs, run `mini daemon restart`; your agents stay connected.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/shared-mini-dark.svg">
  <img alt="Without mini, three agents open 6 connections to GitHub and Linear. With mini, they share one mini and 2 connections." src="docs/images/shared-mini-light.svg">
</picture>

## Configuration

```
~/.mini/
  config.yaml              # global settings
  servers/<name>.yaml      # one file per upstream server
  internal/                # machine-managed runtime state
```

A server file:

```yaml
# ~/.mini/servers/github.yaml
transport: http
url: https://api.githubcopilot.com/mcp
auth:
  type: bearer
  token: "${GITHUB_TOKEN}"
projections:
  list_issues:
    text_limits:
      body: 1500     # cap each issue body at 1,500 chars
```

Edit the files in `~/.mini/servers/`, or disable tools from `mini config SERVER`; mini picks up those changes without a restart. Changes to `config.yaml` or to environment variables need one. More in [Configuring mini](docs/configuration.md).

## Recovering filtered data

When mini cuts something, the result carries a `__mini` notice with a `file` key and the paths it cut. The full upstream result is saved on disk. The agent calls `read` with that `file` and a path to get back just what it needs. Details are in [Configuring mini](docs/configuration.md#get-back-what-mini-cut).

## Using mini from the CLI

`mini call` runs a tool without an agent. Use it in scripts and CI, to see what a tool returns before you write a projection, or from an agent that runs commands but has weak MCP support:

```bash
mini call github list_pull_requests '{"owner":"golang","repo":"go","perPage":3}'
mini call -t github list_issues '{"owner":"golang","repo":"go","state":"open","perPage":10}'
mini call -r github get_file_contents '{"owner":"golang","repo":"go","path":"README.md"}'
```

It uses the running mini when there is one. Add `--no-daemon` to connect from your terminal instead.

## Commands

```
mini connect [--no-daemon]                Connect an agent (stdio MCP)
mini daemon                               Run as a shared background daemon
mini daemon status                        Check whether the daemon is running
mini daemon restart                       Restart it with this version and your current environment
mini daemon stop                          Stop it; agents start it again when they need it

mini ls [SERVER [TOOL]]                   List servers and check connections, or a server's tools
mini add NAME (--url URL | -- CMD [ARGS...])  Add a server
mini rm NAME                              Remove a server
mini status                               Server health and tool counts
mini test [--timeout T]                   CI health check (exits 1 on any failure)
mini login NAME                           Log in to a server in your browser
mini config SERVER                        Open a server's page to see, disable and try its tools
mini init [--import | --from AGENT | --add NAMES]  Setup wizard
mini cleanup                              Delete expired response files

mini call [-j|-t|-r] SERVER TOOL [JSON]   Invoke a tool directly
mini version                              Print mini's version
```

Every command and flag is in the [CLI reference](docs/reference/cli.md).

## Uninstall

1. Remove mini from your agents. `mini init` saved each config it changed next to the original, as `*.minibackup.*` (for example `~/.claude.minibackup.json`). Restore those if you haven't changed the configs since, or delete the `mini` entry from each agent's MCP settings.
2. Stop mini: `mini daemon stop`.
3. Delete the program: `brew uninstall --cask mini` for Homebrew, otherwise delete the `mini` file that `command -v mini` prints.
4. Delete your settings, saved logins and stored responses: `rm -rf ~/.mini`.
