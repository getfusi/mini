# Configuring mini

You choose what reaches your agents: which fields each tool's results keep, how long text may run, and which tools your agents see at all. mini comes with settings for GitHub, Slack, Linear and Atlassian to start from, and you can change any of them.

There are two ways to make changes:

- **The config page.** Run `mini config SERVER` to see a server's tools in your browser, turn them on or off, and try a call.
- **The server files.** Each server has a file, `~/.mini/servers/SERVER.yaml`, that you can edit in any text editor.

mini picks up changes to server files within a few seconds, with no restart.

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

This opens GitHub's page in your browser. It lists every tool with its description and arguments, and a filter narrows a long list. Expand a tool, fill in its arguments and press Run to see the result your agent would get, and roughly how many tokens it takes with and without mini's trimming.

From the terminal, `mini call` shows the same result, and `-r` shows the server's untrimmed result:

```bash
mini call github list_issues '{"owner":"golang","repo":"go","perPage":3}'
mini call -r github list_issues '{"owner":"golang","repo":"go","perPage":3}'
```

The page runs on `127.0.0.1` and opens with a one-time link, so only you can use it. The link works for 10 minutes; to open the page again, or in another browser, run `mini config SERVER` for a new one.

## Disable a tool

On the config page, switch a tool to Disabled, then Apply. Your agents' tool lists change right away, without reconnecting. Switching it back to Enabled brings it back. The page groups tools by what the server says they do: Read only, Makes changes, Destructive, and Not labelled for tools it says nothing about. To turn off a whole group, such as every destructive tool, click its Disable all, then Apply. These groups come from hints the server gives, which aren't guarantees.

In the server file, list the tools under `permissions.hidden`:

```yaml
# ~/.mini/servers/github.yaml
permissions:
  hidden: [delete_file, merge_pull_request]
```

Your agents never see a disabled tool, and a call to one fails. For the tools they do see, your agent's own approval settings still decide what runs without asking.

## Keep new tools off until you enable them

Servers add tools over time, and by default mini enables each new one. To keep a server's new tools disabled until you choose them, turn off "Automatically enable new tools" at the top of its tool list on the config page, then Apply. Which tools are enabled doesn't change; from then on, a tool the server adds stays disabled until you enable it there.

In the server file, this lists the enabled tools instead of the disabled ones:

```yaml
permissions:
  new_tools: hidden
  visible: [list_issues, get_issue]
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
> Dropping saves tokens; it doesn't keep data from your agent. To do that, disable the tool.

To keep only some fields instead, use `include_only`. It keeps the listed top-level fields, or each item's fields when the result is a list:

```yaml
projections:
  list_issues:
    include_only: [number, title, state, labels, updated_at]
```

## Cap long text

Every string is capped at 2,000 characters unless a rule says otherwise, except the one long text block or file in a tool's answer, which is capped at 25,000. `string_limits` sets a cap for any field with that name, at any depth:

```yaml
projections:
  list_issues:
    string_limits:
      body: 1500        # each issue's body in a list
  issue_read:
    string_limits:
      body: 25000       # a single issue's body; 0 means no cap
```

When mini cuts text, the result says so in a `__mini` note, and your agent can fetch the rest with `read`. mini skips a cut that would save less than the note costs, so a trimmed result is never longer than the original.

`array_limits` keeps the first items of a list, the same way:

```yaml
projections:
  list_issues:
    array_limits:
      labels: 5         # the first 5 labels of each issue
```

## Change the defaults

A rule under `"*"` applies to every tool on that server. Settings in `~/.mini/config.yaml` apply to every server:

```yaml
# ~/.mini/config.yaml
default_string_limit: 2000   # cap for every string; 0 means no cap
response_format: json        # json, or toon for a more compact text format
log_level: info              # debug, info, warn or error
```

The one long text block or file in a tool's answer gets 25,000 characters instead of `default_string_limit`.

Changes to `config.yaml` take effect after `mini daemon restart`.

## Trimming rules

| Rule | What it does |
|---|---|
| `exclude` | Removes fields by path. |
| `include_only` | Keeps only these top-level fields, or each item's fields in a list. |
| `string_limits` | Caps text in fields with this name, at any depth. `0` means no cap. |
| `array_limits` | Keeps the first items of lists with this name. `default` applies to every list. |
| `strip_markup: true` | Strips HTML and Markdown from every string. |
| `format` | `json` or `toon` for this tool, overriding `response_format`. |

Other settings in a server file:

| Setting | What it does |
|---|---|
| `enabled: false` | Turns the server off without removing it. |
| `tool_timeout: 5m` | How long a call may take. The default is 55 seconds. `0` removes the limit. |
| `permissions.hidden` | Tools disabled for your agents. |
| `permissions.new_tools: hidden` | Keeps tools the server adds later disabled; list the enabled tools under `permissions.visible`. |

When you add a server mini recognizes, such as GitHub, it copies its starting settings into the server's file, where you can change or delete them. They're all in [mini's source](https://github.com/getfusi/mini/tree/main/internal/defaults/projections).

## Get back what mini cut

A trimmed result carries a `__mini` note with a `file` and the paths that were cut:

```json
{
  "__mini": {
    "msg": "Response filtered, some fields were excluded or truncated, use read(<file>, <jq filter>) to fetch full values.",
    "file": "1794658721344",
    "excluded": [".structuredContent | .[].user.avatar_url"],
    "truncated": [{ "path": ".structuredContent | .[1].body", "chars": 1933 }]
  }
}
```

Your agent calls `read` with that `file` and a listed path to get the full value. mini keeps full results in `~/.mini/internal/responses/` for a day (`response_ttl` in `config.yaml`), and deletes the oldest first once they pass 500 MB (`response_disk_budget_mb`). A result mini didn't change has no note and isn't stored.
