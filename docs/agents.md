# Connecting agents

Every agent talks to mini the same way: it runs `mini connect` as an MCP server. All your agents then share one mini, its servers and its logins.

## With mini init

`mini init` finds these agents and offers to connect each one:

| Agent | Settings file mini edits |
|---|---|
| Claude Code | `~/.claude.json` |
| Codex | `~/.codex/config.toml` (or `$CODEX_HOME/config.toml`) |
| Cursor | `~/.cursor/mcp.json` |
| Claude Desktop | `~/Library/Application Support/Claude/claude_desktop_config.json` on macOS, `~/.config/Claude/claude_desktop_config.json` on Linux |

It adds a `mini` entry and turns off the servers it imported into mini, so their tools don't show up twice. If a server in Codex allows only some of its tools, mini keeps that choice, unless another agent you import from allows more. mini then tells you which file to edit. Before changing a file, it saves a copy next to it, named like `~/.claude.minibackup.json`.

Start a new chat or restart the agent after that, so it loads mini.

## By hand

### Claude Code

```bash
claude mcp add -s user mini -- mini connect
```

### Codex

```bash
codex mcp add mini -- mini connect
```

### Cursor, Claude Desktop and other agents

Add mini to the agent's MCP settings file:

```json
{
  "mcpServers": {
    "mini": { "command": "mini", "args": ["connect"] }
  }
}
```

If the agent can't find `mini`, give the full path that `command -v mini` prints, such as `/usr/local/bin/mini`. Agents started from the Dock or a desktop launcher often have a shorter `PATH` than your terminal.

Then remove or turn off the servers you moved into mini, so the agent doesn't connect to them twice.

## What your agent sees

- **Your servers' tools**, named `SERVER__TOOL`, such as `github__list_pull_requests` or `linear__list_issues`. Tools you've disabled aren't listed.
- **`read`**, which fetches the parts of a result that mini cut. Your agent uses it when a result's `__mini` note lists something it needs.
- **`config`**, which lets your agent check mini's status, start a login, turn tools on or off, change how results are trimmed, and [add](logins.md#adding-a-server-through-your-agent) or remove servers. To prevent that, block the `config` tool in your agent's permission settings. Servers an agent adds get [stricter checks](privacy.md).

Your agent's own approval settings still decide which tools it may run without asking.

## Interactive cards (MCP Apps)

mini doesn't show interactive cards, like a PDF viewer or a chart. Your agent gets the tool's text result instead. If you want a server's cards, connect it to your client directly. Tracking issue: [getfusi/mini#51](https://github.com/getfusi/mini/issues/51).

## Disconnecting an agent

Delete the `mini` entry from the agent's MCP settings, or restore the `*.minibackup.*` copy if you haven't changed the file since. Turn back on any servers you want the agent to use directly.
