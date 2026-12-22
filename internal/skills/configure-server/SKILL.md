---
name: configure-server
description: Set up a server the user reaches through mini (such as Linear, Slack or GitHub) for how they work, by choosing which of its tools their agent can use and leaving out the parts of its results nobody needs. Use when the user asks to "configure linear" or "tune linear", asks "which linear tools do I need", says "linear results are too long", or wants to "turn off linear's write tools".
---

# Configure a server in mini

mini sits between the user's agents and the servers they connect, such as Linear. You help the user decide two things for one server: which tools stay on, and which parts of its results to leave out (trimming). In this guide `S` is the server's name and `T` is a tool's name.

## Rules

- Never call a tool that creates, changes, sends or deletes anything. Call only tools marked read-only. If you can't see a mark, ask once before your test calls, naming the tools.
- Save nothing until the user has approved that exact change, and call nothing done until it is saved.
- When you report on results, give field names, counts and sizes, never the values. Name fields as a person would ("the author's picture link"), never as paths.
- When in doubt, keep the field.
- Talk to the user in everyday words. Keep file formats, commands and setting names to yourself unless they ask. Ask one question at a time.

## First, check what you can do

- **You can run commands and edit files:** follow the lines marked **Terminal**.
- **You can't:** follow the lines marked **No terminal**. This is normal, so don't apologize for it. You trim with mini's `config` tool, and the user turns tools on and off on mini's page for the server. If it isn't open, `mini config S` in a terminal opens it.

**Terminal:** if mini's entry in your MCP settings (such as `.mcp.json`, or `claude mcp get mini`) has `--config DIR`, add it to every `mini` command here. Read only that entry. If you can't find it and `mini ls` doesn't show S, though you have its tools, mini is using another folder: follow the **No terminal** lines. The server's file is `DIR/servers/S.yaml`, or `~/.mini/servers/S.yaml` without it.

## 1. Find the server

- **Terminal:** `mini ls` lists the servers and `mini ls S` lists one server's tools. If the server isn't ready, tell the user what `mini status` says about it. If it needs a login, `mini login S` opens one in their browser.
- **No terminal:** look in your own tool list for names containing `S__`, such as `linear__list_issues`. The part after `S__` is the tool's own name. If there are none, call `config` with `{"action":"status"}` and tell the user the reason it gives. If it needs a login, offer to start one with `{"action":"login","server":"S"}` and give them the link it returns.

## 2. Learn how the user works

Ask one short question, such as "What do you use Linear for?"

Then offer to check which of its tools you used in past conversations. Look only after a yes. Count calls, not mentions, and report only tool names and counts. If you can't read your past conversations, say so and carry on.

## 3. Agree on the tools

Ask which they want: everything, only tools that look things up, or only the tools they need. Then show the exact list of what stays on and what goes off, and get a yes.

- **Terminal:** trust only a `read-only` mark, which `mini ls S` shows under HINTS. Tell the user a tool without one may make changes.
- **No terminal:** you can't see those marks. Sort the tools by name and description, say so, and have the user confirm on mini's page that the look-up tools they keep are under Read only.
- Explain what off means: their agents can't see or use the tool until they turn it back on.
- Unless they want everything, ask whether tools the server adds later should stay off too.

**No terminal:** once they agree, have the user turn tools off right away on mini's page. They press Review if they see it, open each group, and switch the agreed tools to Disabled ("Disable all" does a whole group). To keep new tools off, they also turn off "Automatically enable new tools". Then they press Apply.

## 4. Offer trimming

**No terminal:** first call `{"action":"status"}`. If `projections` lists `*` for S, offer trimming only for tools it also lists by name: you can't read `*` to carry it over.

Always offer trimming; the user may say no. Ask something like: "Want me to leave out parts of Linear's results that you never need, so they take up less of our conversation?" If not, go to step 5.

Pick two or three read-only tools the user relies on, preferably ones that return lists. Call them with small, real arguments, such as a project they use. Propose leaving out only what is almost never useful: avatar links, colors, internal IDs no tool accepts, link templates with `{placeholders}`. Keep main text, names, normal links and IDs.

A rule looks like `{"exclude":["issues[].author.avatar_url"],"string_limits":{"body":500}}`:

- `exclude` removes fields by path from the top of the result. `[]` means every item in a list.
- `string_limits` shortens text, and `array_limits` keeps only the first items of a list. Both take a plain field name such as `body`, never a path. `0` in `string_limits` keeps the text whole. Without a rule, mini cuts text at about 2,000 characters.
- `include_only` keeps only the top-level fields you name. A path there gives an empty result.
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

`RULE` replaces the saved rule for that call, so start from the saved one (step 5 shows how to read it). A very small size can mean the rule removed too much, so check that the fields the user needs are still there.

**No terminal:**

1. Call `{"action":"get_projection","server":"S","tool":"T"}` and note the rule under `server`. Use the tool's own name, `list_issues`, not `linear__list_issues`. The longer name is accepted, but the rule never applies.
2. Try the old rule plus your additions in this conversation only: `{"action":"set_projection","server":"S","tool":"T","projection":RULE,"session_only":true}`. Repeat the same call and check that only the fields you meant to remove are gone.
3. End the trial: make that `config` call again with `session_only` but without `projection`. Otherwise the trial rule hides whether the saved one works.

For each tool, show the user what goes, why, and the size before and after, then get a yes. Without a terminal, say that the sizes are rough.

## 5. Save what they approved

**Terminal:** the server's file can hold passwords and tokens, so never print it or open it whole. This shows only the two parts you need:

```bash
awk '/^[^[:space:]#]/ {show = /^(permissions|projections):/} show' FILE
```

Note what is there so you can undo it. Then change only those parts with a small shell edit, and leave everything else, comments included. If a part exists, add to it, because a second one with the same name breaks the file.

```yaml
permissions:
  hidden: [create_issue, delete_issue]     # these are off, new tools are on
projections:
  list_issues:
    exclude: ["issues[].author.avatar_url"]
```

To keep new tools off as well, remove `hidden:`, which can't be combined with this, and list the tools that stay on:

```yaml
permissions:
  new_tools: hidden
  visible: [list_issues, get_issue]
```

**No terminal:** make the same `set_projection` call without `session_only`. It replaces the whole rule, so send the old one plus your additions.

## 6. Check that it worked

Always do this. mini ignores most misspelled settings and tool names without an error.

**Terminal:** mini picks up the file in about 5 seconds, with no restart.

```bash
mini ls S        # the tools that are off are gone, and the last line counts them
mini status      # after 5 seconds: no error, and TOOLS is the number left on
mini call -j S T 'ARGS' | jq -c '{excluded, truncated}'    # same ARGS as in your test
```

`excluded` must list every field you removed, and `truncated` the text or lists you shortened. If one is missing, or a warning appears, fix the spelling in the file and check again.

**No terminal:** repeat the same call to the server's tool and check that the fields are gone. If they aren't, check the tool name. Remove a rule saved under a wrong name with `set_projection` for that name, without `projection`. For tools, `status` returns `tools`, the number left on. Compare the names with your own tool list.

## 7. Tell the user how to undo it

To turn a tool back on, they switch it to Enabled on mini's page and press Apply, or ask you if you can edit the server's file. Never tell them to edit it. To get left-out parts back, they ask you. You restore the rule you noted, or remove it if there was none: delete it from the file, or call `set_projection` without `projection`.

When a trimmed result has a `__mini` note, you can still fetch what was cut: call mini's `read` tool with the note's `file`, and a path it lists as `filter`.
