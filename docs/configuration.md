# Configuring mini

You choose what reaches your agents: which fields each tool's results keep, how long text may run, and which tools your agents see at all. mini comes with settings for some popular servers, such as GitHub and Notion, and you can change any of them.

There are three ways to make changes:

- **The config page.** Run `mini config SERVER` to see a server's tools in your browser, turn them on or off, and try a call.
- **Your agent.** Ask it to help you configure a server in mini. If it doesn't know how, copy the prompt from the config page into your chat.
- **The server files.** Edit `~/.mini/servers/SERVER.yaml`.

mini picks up changes to server files within a few seconds, with no restart.

If a server's file has a mistake, the server keeps its previous settings, or stays off if it wasn't running. `mini status` says what to fix.

```
~/.mini/
  config.yaml              # settings for every server
  servers/<name>.yaml      # one file per server
  internal/                # logins, stored results and logs, managed by mini
```

## See what a tool sends back

```bash
mini config github
```

This opens GitHub's page in your browser. Expand a tool, open Try it, fill in the arguments and press Run to see the result your agent would get, and how many tokens mini saved.

From the terminal, `mini call` shows the trimmed result and what was cut, and `-r` shows the server's untrimmed result:

```bash
mini call github list_issues '{"owner":"golang","repo":"go","perPage":3}'
mini call -r github list_issues '{"owner":"golang","repo":"go","perPage":3}'
```

`mini call` uses the running mini, so it reaches the same server as your agent. Add `--no-daemon` to connect separately, with your terminal's [environment variables](logins.md#environment-variables).

The page runs on `127.0.0.1` and opens with a one-time link, so only you can use it. The link works for 10 minutes; to open the page again, or in another browser, run `mini config SERVER` for a new one.

## Disable a tool

On the config page, switch a tool to Disabled, then Apply. Your agents' tool lists change right away, without reconnecting. Switching it back to Enabled brings it back. The page groups tools by what the server says they do: Read only, Makes changes, Destructive, and Not labelled for tools it says nothing about. To turn off a whole group, such as every destructive tool, click its Disable all, then Apply. These groups come from hints the server gives, which aren't guarantees.

In the server file, set the tool to `disabled` under `permissions.tools`:

```yaml
# ~/.mini/servers/github.yaml
permissions:
  tools:
    delete_file: disabled
    merge_pull_request: disabled
```

Your agents never see a disabled tool, and a call to one fails. An agent can turn tools back on with mini's `config` tool. To prevent that, block `config` in your agent's permission settings.

## Keep new tools off until you enable them

Servers add tools over time, and by default mini enables each new one. To keep a server's new tools disabled until you choose them, turn off "Automatically enable new tools" at the top of its tool list on the config page, then Apply. Which tools are enabled doesn't change; from then on, a tool the server adds stays disabled until you enable it there.

In the server file, set `new_tools: disabled` and give each tool that stays on a line. A tool without a line is off:

```yaml
permissions:
  new_tools: disabled
  tools:
    list_issues: enabled
    issue_read: enabled
```

A tool the server no longer offers stays in the file, so it keeps its setting if the server brings it back. The config page names those tools under the list, and Remove from configuration takes them out.

## Drop fields you don't need

Rules for trimming go under `projections`, keyed by tool name. `exclude` removes fields by path:

```yaml
projections:
  list_pull_requests:
    exclude:
      - "[].user.avatar_url"      # from each pull request in the list
  get_me:
    exclude:
      - avatar_url
      - gravatar_id
```

A path starts at the top of the result. `[]` steps into every item of a list, so `"[].user.avatar_url"` is each item's `user.avatar_url`, and `"issues[].labels"` is the `labels` of each item in `issues`. Quote paths that start with `[`. To find a field's path, run the tool with `mini call -r` or on the config page.

A dropped field is left out of the result. When the result gets a `__mini` note, the note lists the field and `read` can fetch it.

> [!NOTE]
> Dropping saves tokens, but it doesn't keep data from your agent. To do that, [disable the tool](#disable-a-tool).

To keep only some fields instead, use `include_only`. It keeps the listed top-level fields, or each item's fields when the result is a list:

```yaml
projections:
  list_pull_requests:
    include_only: [number, title, state, labels, updated_at]
```

## Cap long text

mini cuts long text at 2,000 characters. If a result has just one long text, such as a page or a file, it keeps 25,000. Text inside a list is cut at 2,000 either way.

`text_limits` sets your own cap for any field with that name, at any depth:

```yaml
projections:
  list_issues:
    text_limits:
      body: 1500        # each issue's body in a list
  issue_read:
    text_limits:
      body: 0           # a single issue's body, however long
```

Cut text ends with a mark, like `[mini cut 2969 chars]`, and your agent can fetch the rest with `read`.

`list_limits` keeps the first items of a list, the same way:

```yaml
projections:
  list_issues:
    list_limits:
      labels: 5         # the first 5 labels of each issue
```

## Try a rule before you save it

`mini call --projection` uses a rule for one call without saving it. Write the rule as JSON:

```bash
mini call github list_issues '{"owner":"golang","repo":"go","perPage":3}' --projection '{"text_limits":{"body":500}}'
```

It replaces the tool's saved rule for that call.

## Change the defaults

A rule under `"*"` applies to every tool on that server that has no rule of its own. Settings in `~/.mini/config.yaml` apply to every server:

```yaml
# ~/.mini/config.yaml
default_text_limit: 2000     # cap for text. 0 means no caps at all, except your own rules
doc_text_limit: 25000        # cap for a result's one long text. 0 means it gets default_text_limit
response_format: json        # json, or toon for a more compact text format
log_level: info              # debug, info, warn or error
```

Run `mini daemon restart` after you change `config.yaml`. If the file has a mistake, mini uses its default settings, and `mini status` says what to fix.

## Trimming rules

| Rule | What it does |
|---|---|
| `exclude` | Removes fields by path. |
| `include_only` | Keeps only these top-level fields, or each item's fields in a list. |
| `text_limits` | Caps text in fields with this name, at any depth. `0` means no cap. |
| `list_limits` | Keeps the first items of lists with this name. `default` applies to every list. |
| `format` | `json` or `toon` for this tool, overriding `response_format`. |
| `alias` | Shows the tool to your agents under another name. |

Other settings in a server file:

| Setting | What it does |
|---|---|
| `enabled: false` | Turns the server off without removing it. |
| `tool_timeout: 5m` | How long a tool call may take. The default is 55 seconds. `0` removes the limit. |
| `handshake_timeout: 3m` | How long a server may take to start. The default is 30 seconds, or 1 minute when mini starts a local command in the background. `0` removes the limit. |
| `session_mode: shared` | Runs one copy of the server for all your projects. See [Servers that run on your computer](#servers-that-run-on-your-computer). |
| `permissions.tools` | `enabled` or `disabled` for each tool, by name. |
| `permissions.new_tools: disabled` | Disables every tool without a line under `permissions.tools`. |

When you add a server mini recognizes, such as GitHub, it copies its starting settings into the server's file, where you can change or delete them. They're all in [mini's source](https://github.com/getfusi/mini/tree/main/internal/defaults/projections).

## Servers that run on your computer

Some servers run as a command on your computer, such as Playwright. mini starts one copy per project, in that project's folder, and stops it about 5 minutes after the project's last chat closes. The copy for the project that first started mini runs until mini stops.

A command like `npx` can pick up code from the project's folder, so only open projects you trust.

To run one copy for all your projects, in your home folder, add `session_mode: shared` to the server's file. Do this for a server that can't run twice, such as one that locks a database file.

Cursor uses one mini for all its windows, so its projects share one copy.

## Get back what mini cut

A trimmed result carries a `__mini` note with a `file` and the paths that were cut:

```json {.output}
{
  "__mini": {
    "msg": "Response filtered, some fields were excluded or truncated, use read(<file>, <jq filter>) to fetch full values.",
    "file": "1794658721344",
    "excluded": [".structuredContent | .[].user.avatar_url"],
    "truncated": [{ "path": ".structuredContent | .[].body", "at": [0, 2], "chars": 7012 }]
  }
}
```

Here mini cut 7,012 characters from `body` in items 0 and 2 of the list.

Your agent calls `read` with that `file` and a listed path to get the full value. mini keeps full results for a day (`response_ttl` in `config.yaml`), up to 500 MB (`response_disk_budget_mb`).
