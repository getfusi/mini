# Configuring mini

You choose what reaches your agents: which fields each tool's results keep, how long text may run, and which tools your agents see at all. mini comes with settings for some popular servers, such as GitHub and Notion, and you can change any of them.

There are three ways to make changes:

- **The config page.** Run `mini config SERVER` to see a server's tools in your browser, turn them on or off, and try a call.
- **Your agent.** Ask it to help you configure a server in mini. Agents that load skills from MCP servers get mini's guide for this on their own. For any other agent, copy the prompt from the config page, or paste in the link to [the guide](https://mini.getfusi.com/docs/configure-server.md).
- **The server files.** Each server has a file, `~/.mini/servers/SERVER.yaml`, that you can edit in any text editor. The file name must end in `.yaml`. mini ignores a `.yml` file, and `mini status` tells you to rename it.

mini picks up changes to server files within a few seconds, with no restart.

Check your spelling. If a server's file has a mistake, such as a setting mini doesn't know, mini refuses the whole file. A server that's already running keeps its previous settings until you fix the file or restart mini. Any other server stays off until you fix it. A mistake under `projections` affects only that server's trimming rules, and the server still works.

While a running server's file has a mistake, its page says `invalid config` and what to fix. The page shows the tool settings in use, and can't save changes until you fix the file.

To check your files, run `mini status`. It names the line or the setting to fix in each one. If the mistake is in a trimming rule, run `mini test` to see what's wrong with it.

```
~/.mini/
  config.yaml              # settings for every server
  servers/<name>.yaml      # one file per server
  internal/                # logins, stored results and logs, managed by mini
```

Capital letters don't matter in server names: `mini ls GitHub` and `mini ls github` list the same tools.

## See what a tool sends back

```bash
mini config github
```

This opens GitHub's page in your browser. It lists every tool with its description and arguments, and a filter narrows a long list. Expand a tool, open Try it, fill in the arguments and press Run to see the result your agent would get, and roughly how many tokens it takes with and without mini's trimming.

From the terminal, `mini call` shows the trimmed result and what was cut, and `-r` shows the server's untrimmed result:

```bash
mini call github list_issues '{"owner":"golang","repo":"go","perPage":3}'
mini call -r github list_issues '{"owner":"golang","repo":"go","perPage":3}'
```

`mini call` uses the running mini, so it reaches the same server your agent is using. For example, it sees the page your agent has open in Playwright, if you run it from the same project. A server that runs on your computer gets the environment variables mini was started with. To use the ones in your terminal instead, such as `AWS_PROFILE=staging`, add `--no-daemon`, or [name the variable in the server's file](logins.md#environment-variables). `--no-daemon` connects to the server separately. If you changed the server itself, `mini ls SERVER --no-daemon` shows its new tools; run `mini daemon restart` for your agents to get them.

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

Your agents never see a disabled tool, and a call to one fails. An agent can turn tools on and off too, with mini's `config` tool. To prevent that, block `config` in your agent's permission settings. For enabled tools, your agent's own approval settings still decide what runs without asking.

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

When a result has one long text, such as a page, a file or a single issue, mini keeps up to 25,000 characters of it. mini cuts any other text at 2,000 characters: text inside a list, or each text when a result has several long ones.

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

A text that mini cuts ends with a mark, like `[mini cut 2969 chars]`, which comes on top of the cap. The result also gets a `__mini` note that says what was cut, and your agent can fetch the rest with `read`. mini skips a cut that would save less than the note costs, so a trimmed result is never longer than the original.

`list_limits` keeps the first items of a list, the same way:

```yaml
projections:
  list_issues:
    list_limits:
      labels: 5         # the first 5 labels of each issue
```

## Try a rule before you save it

`mini call --projection` uses a rule for one call and saves nothing. Write the rule as JSON:

```bash
mini call github list_issues '{"owner":"golang","repo":"go","perPage":3}' --projection '{"text_limits":{"body":500}}'
```

It replaces the tool's saved rule for that call, so include the parts of the saved rule you want to keep.

Without a terminal, ask your agent to try a rule in your current chat before it saves anything. Its `config` tool can do that.

## Change the defaults

A rule under `"*"` applies to every tool on that server that has no rule of its own. Settings in `~/.mini/config.yaml` apply to every server:

```yaml
# ~/.mini/config.yaml
default_text_limit: 2000     # cap for text. 0 means no caps at all, except your own rules
doc_text_limit: 25000        # cap for a result's one long text. 0 means it gets default_text_limit
response_format: json        # json, or toon for a more compact text format
log_level: info              # debug, info, warn or error
```

Changes to `config.yaml` take effect after `mini daemon restart`. If the file has a setting mini doesn't know, mini ignores the whole file and uses its default settings. `mini status` then says so and names the line.

## Trimming rules

| Rule | What it does |
|---|---|
| `exclude` | Removes fields by path. |
| `include_only` | Keeps only these top-level fields, or each item's fields in a list. |
| `text_limits` | Caps text in fields with this name, at any depth. `0` means no cap. |
| `list_limits` | Keeps the first items of lists with this name. `default` applies to every list. |
| `strip_markup: true` | Strips HTML and Markdown from every string. |
| `format` | `json` or `toon` for this tool, overriding `response_format`. |
| `alias` | Shows the tool to your agents under another name. In your terminal and the server file, keep using its original name. |

Other settings in a server file:

| Setting | What it does |
|---|---|
| `enabled: false` | Turns the server off without removing it. |
| `tool_timeout: 5m` | How long one tool call may take, such as `90s` or `5m`. The default is 55 seconds. `0` removes the limit. |
| `handshake_timeout: 3m` | How long mini waits for the server to start and connect. The default is 30 seconds, or 1 minute when mini starts a local command in the background, since the first start may have to download it. `0` removes the limit. |
| `session_mode: shared` | Runs one copy of the server for all your projects. See [Servers that run on your computer](#servers-that-run-on-your-computer). |
| `permissions.tools` | `enabled` or `disabled` for each tool, by name. |
| `permissions.new_tools: disabled` | Keeps tools without a line under `permissions.tools` disabled, including ones the server adds later. |

When you add a server mini recognizes, such as GitHub, it copies its starting settings into the server's file, where you can change or delete them. They're all in [mini's source](https://github.com/getfusi/mini/tree/main/internal/defaults/projections).

## Servers that run on your computer

Some servers run as a command on your computer, such as Playwright, which controls a browser, or Serena, which edits code. mini starts a copy of each one for every project you use it in, in that project's folder. Screenshots and other files land in the project you're working on, and two projects don't share a browser tab. Chats in the same project share one copy.

- **Starting:** the first call in a project waits for the server to start.
- **Stopping:** a project's copy stops about 5 minutes after its last chat closes, and closes any browser it opened. In the project whose chat first started mini, it keeps running until mini stops.
- **Sharing:** to run one copy for all your projects, add `session_mode: shared` to the server's file. Do this for a server that can only run one copy at a time, such as one that locks a database file; otherwise it fails to start in your other projects. Chrome DevTools always works this way.

This works in Claude Code and Codex. Cursor uses one mini for all its windows, so mini can't tell which project you're in, and all your projects share one copy.

## Get back what mini cut

A trimmed result carries a `__mini` note with a `file` and the paths that were cut:

```json
{
  "__mini": {
    "msg": "Response filtered, some fields were excluded or truncated, use read(<file>, <jq filter>) to fetch full values.",
    "file": "1794658721344",
    "excluded": [".structuredContent | .[].user.avatar_url"],
    "truncated": [{ "path": ".structuredContent | .[].body", "at": [0, 2], "chars": 7012 }]
  }
}
```

Here mini shortened `body` in two items of the list. `at` says which, counting from 0, and `chars` is how many characters it cut in total. For a shortened list, `items` says how many items it left out.

Your agent calls `read` with that `file` and a listed path to get the full value. For one item, it puts the item's number in the path, as in `.[2].body`. mini keeps full results in `~/.mini/internal/responses/` for a day (`response_ttl` in `config.yaml`), and deletes the oldest first once they pass 500 MB (`response_disk_budget_mb`). A result mini didn't change has no note and isn't stored.
