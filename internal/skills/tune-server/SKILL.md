---
name: tune-server
description: Fit a server the user reaches through mini to how they work, by making its results shorter and listing the tools they never use so they can switch them off. Use when the user asks to tune a server (such as "tune linear"), says a server's results are too long, or wants to hide tools they don't use.
---

# Tune a server in mini

You measure, try and propose. The user decides. No rule is saved until the user approves it, and only the user hides tools.

## Rules

- Measure only with tools that only read. Pick tools whose `readOnlyHint` is `true`. If a tool has no hint, or you are not sure it only reads, ask the user before calling it. Never call a tool that creates, updates, deletes, sends, posts, merges, runs or deploys anything.
- Use only these `config` actions: `status`, `get_projection`, `set_projection`. Never `add_server`, `remove_server`, `reload` or `login`.
- Show the user one before/after table and one hide list. Save a rule only after the user approves that exact rule.
- Never hide a tool yourself, and never edit the server's file to do it. The user switches tools off on the server's page (step 11).
- Keep the user's data private. Report field paths, character counts and reasons, never field values or samples.
- When in doubt, keep the field.

## Steps

The `mini` commands in these steps must act on the same config directory as the `config` tool. If mini was set up with `--config DIR`, in the command that printed these instructions or in mini's entry in your MCP settings, add `--config DIR` to every `mini` command below. If `mini ls` does not list the servers that `status` listed, the directory is wrong. Ask the user for it and do not measure.

1. Take the server from the user's request: "tune linear" means `linear`. Run `config` `{"action":"status"}`. If the user named no server, list the servers in the reply and ask which one. If the server is not under `servers` in the reply, stop and tell the user what `status` says about it.
2. Ask the user which of the server's tools they use and which they never use. `mini ls S` lists them with hints.
3. From the tools they use, pick the 3 to 5 read-only ones that return the most, preferring list and search tools.
4. For each, read its current rule: `config` `{"action":"get_projection","server":S,"tool":T}`. Write the tool name as `mini ls S` shows it (the server's own name, the same one `mini call` takes), not with the prefix your tool list adds, such as `S__T`. `set_projection` accepts a prefixed name but saves a rule that never applies. The reply holds only the tool's own rule, never the server-wide `*` rule. `status` lists the rule names each server has, `*` included. If `*` is listed, read the server's file (`servers/S.yaml` in mini's config directory, `~/.mini/` by default) before saving, because a rule for a tool replaces the `*` rule for that tool instead of adding to it.
5. Measure with small real arguments the user agrees to, such as a repo or channel they use. In `mini call`, write the tool name as `mini ls S` shows it (the server's own name). Keep payloads out of your context with a shell, and measure both sides as compact JSON so the sizes compare:
   ```bash
   mini call -r S T 'ARGS' | jq -c . | wc -c        # untrimmed size
   mini call -j S T 'ARGS' | jq -c .data | wc -c    # size with the saved rule
   mini call -j S T 'ARGS' | jq -c .truncated       # fields the saved rule cuts, and by how much
   mini call -r S T 'ARGS' | jq -r '[paths(type=="string") as $p
     | {p: ($p | map(if type=="number" then "[]" else . end) | join(".") | gsub("\\.\\[\\]"; "[]")),
        n: (getpath($p) | length)}]
     | group_by(.p) | map({p: .[0].p, total: (map(.n) | add), max: (map(.n) | max)})
     | sort_by(-.total) | .[:25][] | "\(.total)\t\(.max)\t\(.p)"'
   ```
   The last command lists the fields that take the most characters. Never compare plain `mini call` output with `-r`: it is an indented envelope.
6. Propose a rule per tool, within these limits:
   - `exclude` only fields that are almost never useful in normal work: URL templates (with `{placeholder}` parts), node IDs no tool accepts, always-empty internal flags, display-only fields such as colors and avatar URLs. A field's name alone is not enough reason.
   - Never exclude content (`body`, `description`, `message`, `text`), identifiers, links, or a field the tool lets the caller ask for by name.
   - `string_limits` and `array_limits` are keyed by field name, at any depth, not by path: `{"body": 500}` works, `{"items[].body": 500}` does nothing. Add a `string_limits` entry (0 keeps the field whole, a number caps it) only for a field that the `truncated` list shows is being cut and that the user needs whole, or to cap a field that repeats across list items.
   - No `array_limits` that shrink a page the caller asked for. No `include_only` on get tools. On list tools use it only when you can name every field an agent needs.
   - Paths start at the top of the result. `exclude` takes paths, and `[]` steps into each list item, as in `issues[].labels`. `include_only` takes top-level field names only and keeps each named field whole; `{"include_only":["issues[].id"]}` returns an empty result.
7. Try each rule on a single call, saving nothing:
   ```bash
   mini call -j S T 'ARGS' --projection '{"exclude":["issues[].url"]}' | jq -c .data | wc -c
   ```
   The rule replaces the saved one for that call only; it does not add to it. It can't be used with `-r`, and `alias` can't be tried. Bad input exits with code 2. Look at what came back, not only its size: a result that is empty or missing the fields the user needs is a wrong rule, not a saving.
8. Propose the tools to hide: only tools the user said they never use, and only this server's own tools (`config` and `read` are mini's). Hiding removes a tool from every agent's list and from `mini call`.
9. Show the user one table: tool, size before, size after, what each rule cuts and why, and any `read` calls an agent would need now. Under it, list the tools you propose to hide. Say that only the user can hide them, and can show them again later on the same page.
10. Save only the rules the user approves: `config` `{"action":"set_projection","server":S,"tool":T,"projection":{...}}`. It replaces the tool's whole rule, so start from the rule `get_projection` returned.
11. If the user wants to hide any of the listed tools, ask them to run `mini config S`, which opens the server's page in their browser, switch each of those tools from Enabled to Disabled, and press Apply.

## Reading a trimmed result

A trimmed result carries a `__mini` notice with a `file` and the paths cut. To get a cut value, call `read` with that `file` and a listed path as `filter`. If an agent would need `read` often for a field, keep the field.

## Done when

The user has a measured before and after for each tool, every saved rule was approved, the user knows how to switch off any tools they chose to hide, and no tool that writes was called.
