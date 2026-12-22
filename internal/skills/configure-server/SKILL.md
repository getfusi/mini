---
name: configure-server
description: Set up a server the user reaches through mini, by choosing which of its tools their agent can use and which parts of its results to leave out. Use when the user asks to configure or tune a server or connected app, asks which of its tools they need, says its results are too long, or wants to turn off its write tools.
---

# Configure a server in mini

mini sits between the user's agents and the servers they connect. Help the user decide two things for one server: which tools stay on, and which parts of its results to leave out (trimming). Here `S` is the server's name and `T` is a tool's name.

## Rules

- Call only tools marked read-only, never one that creates, changes, sends or deletes anything. If you can't see a mark, ask once before your test calls, naming the tools.
- Save nothing until the user has approved that exact change, and call nothing done until it is saved.
- When you report on results, give field names, counts and sizes, never the values. Name fields as a person would ("the author's picture link"), never as paths.
- When in doubt, keep the field.
- Talk to the user in everyday words. Mention file formats, commands and setting names only if they ask. Ask one question at a time.

## First, check what you can do

- **You can run commands and edit files:** follow the **Terminal** lines.
- **You can't:** follow the **No terminal** lines. This is normal, so don't apologize. You read and change the server's settings with mini's `config` tool.

**Terminal:** if mini's entry in your MCP settings (such as `.mcp.json`, or `claude mcp get mini`) has `--config DIR`, add it to every `mini` command here. Read only that entry. If you can't find it and `mini ls` doesn't show S, though you have its tools, mini uses another folder: follow **No terminal**. The server's file is `DIR/servers/S.yaml`, or `~/.mini/servers/S.yaml` without it.

## 1. Find the server

- **Terminal:** `mini ls` lists the servers and `mini ls S` lists one server's tools. If the server isn't ready, tell the user what `mini status` says about it. If it needs a login, `mini login S` opens one in their browser.
- **No terminal:** call `config` with `{"action":"get_config","server":"S"}`. If you don't know S's exact name, leave `server` out and the error lists the names. It returns every tool, on or off, with its `permission`, `read_only` mark and trimming rule, `projection`. Note the answer so you can undo your changes. If S isn't connected, tell the user why: `{"action":"status"}` says. If S needs a login, offer to start one with `{"action":"login","server":"S"}` and give them the link it returns.

## 2. Learn how the user works

If you run on the user's computer and can read their past chats, ask: "May I search your past chats to see which S tools you use most, and how? Your app may ask you to approve a command or two." Search only after a yes. If they say no, you find nothing, or you can't read past chats (a cloud client, for example), ask "What do you use S for?" and don't press.

**Terminal:** in Claude Code and Codex, count with this exact command, changing only `S`. Don't write your own search: chats also hold tool lists, mentions and copies, so it would report tools the user never used. If it can't run, ask what they use S for instead. In another client, count only entries that record an actual call.

```bash
find ~/.claude/projects ~/.codex/sessions -name '*.jsonl' -exec perl -ne '
  while (/"type":"(?:tool_use|McpToolCall)","id":"([^"]+)","(?:name|server)":"([^"]+)"(?:,"tool":"([^"]+)")?/g) {
    ($id, $name) = ($1, $3 ? "$2__$3" : $2);
    print "$id $1\n" if $name =~ /(?:^|__)S__(.+)/ }' {} + 2>/dev/null |
  sort -u | cut -d' ' -f2 | sort | uniq -c | sort -rn
```

Background agents' calls count too, so numbers can look high. Then check which arguments are common for the top tools and, if practical, which result fields mattered later. Tell the user only tool names, counts and a plain summary, never quotes from chats or private argument values. An unused tool may still be needed.

## 3. Agree on the tools

Ask which they want: everything, only tools that look things up, or only the tools they need. Suggest a starting list from the counts if you have them. Then list exactly what stays on and what goes off, counted from `mini ls S` or `get_config`, ask with it if tools added later stay off too, and get a yes first.

- Trust only a read-only mark: `mini ls S` shows it under HINTS, and `get_config` as `"read_only": true`. Tell the user a tool without one may make changes.
- Explain that agents can't see or use a tool that's off until the user turns it back on.

**No terminal:** save it with one call, without `new_tools` if new tools should stay on:

```json
{"action":"update_config","server":"S","new_tools":"disabled","tools":{"create_issue":{"permission":"disabled"}}}
```

## 4. Offer trimming

Always offer trimming: "Want me to leave out parts of S's results that you never need, so they take up less of our conversation?" If not, go to step 5.

Pick two or three read-only tools the user relies on, starting with the most used, preferably ones that return lists. Call them with small, real arguments, such as a project they use, but don't reuse any from past chats. Propose leaving out only what is almost never useful: avatar links, colors, internal IDs no tool accepts, link templates with `{placeholders}`. Keep main text, names, normal links and IDs, and any field that mattered in past chats.

A rule looks like `{"exclude":["issues[].author.avatar_url"],"text_limits":{"body":500}}`:

- `exclude` removes fields by path from the top of the result. `[]` means every item in a list.
- `text_limits` shortens text, and `list_limits` keeps only the first items of a list. Both take a plain field name such as `body`, never a path. `0` in `text_limits` keeps the text whole. Without a rule, mini cuts text at about 2,000 characters, or 25,000 when the result is one long document.
- `include_only` keeps only the top-level fields you name. A path gives an empty result.
- A tool's rule replaces the server's `*` rule, which covers tools without their own. Carry over the parts of `*` that still matter.

**Terminal:** send results through `jq` so they stay out of your context. Use the tool's own name, as `mini ls S` shows it.

```bash
# The fields that take the most characters: total, longest, path
mini call -r S T 'ARGS' | jq -r '[paths(type=="string") as $p
  | {p: ($p | map(if type=="number" then "[]" else . end) | join(".") | gsub("\\.\\[\\]"; "[]")),
     n: (getpath($p) | length)}]
  | group_by(.p) | map({p: .[0].p, total: (map(.n) | add), max: (map(.n) | max)})
  | sort_by(-.total) | .[:25][] | "\(.total)\t\(.max)\t\(.p)"'

mini call -j S T 'ARGS' | jq -c .data | wc -c                        # size now
mini call -j S T 'ARGS' --projection 'RULE' | jq -c .data | wc -c    # size with RULE, saving nothing
```

`RULE` replaces the saved rule for that call, so start from the saved one (step 5 shows how to read it). Check that the fields the user needs are still there, above all if the size is very small.

**No terminal:**

1. Start from the tool's `projection` in `get_config`, or the `*` rule if it has none. Add to it, without `alias`.
2. Try it in this conversation only: `{"action":"update_config","server":"S","session_only":true,"tools":{"T":{"projection":RULE}}}`. Repeat the same call to T and check that only the fields you meant to remove are gone. If the user doesn't want it, send `"projection":null` the same way to end the trial.

For each tool, show the user what goes, why, and the size before and after, then get a yes. Without a terminal, say that the sizes are rough.

## 5. Save what they approved

**Terminal:** the server's file can hold passwords and tokens, so never print it or open it whole. This shows only the two parts you need, without comments, which can hold a token too:

```bash
awk '/^[^ \t\r#]/ {show = /^(permissions|projections):/} show && !/^[ \t]*#/' FILE
```

Note what is there so you can undo it. Then change only those parts with a small shell edit, leaving everything else, comments included. If a part exists, add to it, because a second one with the same name breaks the file.

```yaml
permissions:
  tools:
    create_issue: disabled     # new tools stay on
    delete_issue: disabled
projections:
  list_issues:
    exclude: ["issues[].author.avatar_url"]
```

To keep new tools off as well, add `new_tools: disabled`. It turns off every tool without a line, so give each tool that stays on its own:

```yaml
permissions:
  new_tools: disabled
  tools:
    list_issues: enabled
    get_issue: enabled
```

**No terminal:** make the same `update_config` call without `session_only`. That also ends the trial.

## 6. Check that it worked

**Terminal:** always check, because mini accepts a misspelled tool name without an error. An unknown setting makes mini refuse the whole file, a mistake under `projections` drops only that server's trimming rules, and `mini status` says what to fix. mini picks up the file in about 5 seconds, with no restart.

```bash
mini ls S        # the tools that are off are gone, and the last line counts them
mini status      # after 5 seconds: no error, and TOOLS is the number left on
mini call -j S T 'ARGS' | jq -c '{excluded, truncated}'    # same ARGS as in your test
```

`excluded` must list every field you removed, and `truncated` the text or lists you shortened. If one is missing, or a warning appears, fix the spelling and check again.

**No terminal:** `update_config` refuses what it doesn't know, and its reply shows the settings now, with a `note` if it couldn't check. Repeat the call to the server's tool and check the fields are gone. If a tool turned on doesn't appear, a new chat picks it up.

## 7. Tell the user how to undo it

They ask you to turn a tool back on or to bring back left-out parts, or switch the tool to Enabled on mini's page (`mini config S` opens it) and press Apply. Never tell them to edit the file. Turn a tool on only when they ask: change the file, or send `"permission":"enabled"`. To bring parts back, restore the rule you noted, or remove it if there was none: delete it from the file, or send `"projection":null`.

When a trimmed result has a `__mini` note, you can still fetch what was cut: call mini's `read` tool with the note's `file`, and a path it lists as `filter`.
