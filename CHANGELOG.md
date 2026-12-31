# Changelog

## v0.2.0 — 2026-12-31

**Before you upgrade:** some settings have new names. mini doesn't convert your old files, and it now refuses settings it doesn't know, so change the old names first. [Upgrade from v0.1](docs/troubleshooting.md#upgrade-from-v01) shows how.

- **Renamed settings** — `permissions.hidden` and `visible` are now one line per tool, such as `delete_file: disabled` under `permissions.tools`. `string_limits`, `array_limits` and `default_string_limit` are now `text_limits`, `list_limits` and `default_text_limit`.
- **Misspelled settings are refused** — mini names the line to fix instead of ignoring it. A running server keeps its previous settings meanwhile. A mistake in `config.yaml` makes mini use its default settings, and one in a trimming rule turns off only that server's trimming.
- **Mistakes are easier to find** — `mini status` names the trimming rule to fix and its line, and says what's wrong with it.
- **A server's page stays accurate** — while the server's file has a mistake, its page says `invalid config` and shows the tool settings mini is still using.
- **Your agent can set up a server with you** — ask it which tools to keep and what to trim, or copy the prompt from the server's page. `mini call --projection` tries a trimming rule without saving it.
- **Long documents stay whole** — a result's one long text keeps up to 25,000 characters instead of 2,000. Where mini does cut text, a mark such as `[mini cut 2969 chars]` shows it.
- **Clearer logins** — `mini auth` is now `mini login`, and your agent can start a login too. When a server such as GitHub needs a token instead, mini says so and links to the steps.
- **Your agent can add servers that need a login** — ask it to "add Notion to mini" and log in when the page opens. For a server outside mini's catalog, your agent asks you to check the address first. [Adding a server through your agent](docs/logins.md#adding-a-server-through-your-agent) says what to look for.
- **Lookalike addresses are easier to spot** — when you log in, mini shows the name it really connects to, so `lіnear.app` with a foreign letter shows up as `xn--...`.
- **More time for slow servers** — a server that has to download first gets up to 1 minute to start, and a tool call gets 55 seconds instead of 30. `handshake_timeout` and `tool_timeout` change these limits.
- **Each project gets its own local servers** — a server that runs on your computer, such as Playwright or Serena, now starts in your project's folder, with one copy for each project. Files land in the right project, and two projects no longer share a browser tab. `session_mode: shared` goes back to one copy.
- **No leftover browsers** — mini gives a server time to close its browser before stopping it, and stops a project's servers about 5 minutes after its last chat closes.
- **`mini call` uses the running mini** — it answers faster and works with the same server as your agent. `--no-daemon` connects from your terminal instead.
- **No repeated tool calls** — mini never sends a tool call twice after an error that leaves it unclear whether the tool ran, and never sends one to a server you changed or removed while the call was starting.
- **One problem no longer stops mini** — a server that sends a broken reply, or a `read` filter that crashes, no longer takes mini down with it, and a filter stops after 5 seconds.
- **Clearer reasons when a local server stops** — mini shows what the server printed before it stopped, and no longer hangs while closing one.
- **Complete tool lists** — mini uses a server's tool list only when all of it loaded, and refuses a server with more than 1,000 tools.
- **Exact numbers** — a long number, such as an ID, reaches the server exactly as you typed it in `mini call` or on the config page.
- **Clearer reloads** — when your agent asks mini to reload its settings, mini names any server it skipped because it was busy.
- **Renamed flag** — `mini connect --standalone` is now `mini connect --no-daemon`. If an agent's settings use the old flag, change it there.
- **Tools in the server's order** — your agent sees each server's tools in the order the server lists them, instead of sorted by name.
- **Slow `read` filters stop on time** — a filter that replaces text across a very large result could run for minutes past its limit.
- **Removed: `mini test`** — use `mini status`, which checks every server and exits with an error when one isn't working. When mini isn't running, it now waits as long as each server's `handshake_timeout`. While mini is running, a server that's still connecting doesn't count as an error.
- **Removed: `strip_markup`**, and the `auto_strip_threshold` and `content_fields` settings — stripping HTML and Markdown could lose text and links without telling your agent.
- **Also removed** — `mini completion`, and the `--from-*` options of `mini add`. To import servers, use `mini init --from`.

## v0.1.1 — 2026-12-07

- **Straight to a server's tools after signing in** — when `mini init` runs a login, the browser lands on that server's tools. The page says the server is connected at once and shows a loading card while its tools are listed, then fades the tools card in.
- **Try it starts from the schema's values** — required arguments are filled in with the defaults a tool's schema supplies, and small snags in an open tool and Try it are fixed.
- **A quieter tool list** — the arrow-key hint is gone from the config page; screen readers still hear it.
- **Results stay readable for a day** — mini keeps full results for 24 hours instead of one hour (`response_ttl`). When a result has expired, `read` tells the agent to call the tool again.
- **Less noise after `mini init`** — it points to `init.log` only when setup logged a warning.
- Sign-in pages credit fusi.

## v0.1.0 — 2026-12-04

First public release. mini is a local MCP proxy: your agents connect to mini, mini connects to your MCP servers, and tool results come back trimmed the way you set them up, so you decide what your agents spend tokens on.

- **Trimmed results** — agents get each server's own tools and results, trimmed in place by per-tool projections: excluded fields, string and array limits, and HTML and Markdown stripping. A trimmed result carries a `__mini` notice listing what was cut, and the `read` tool fetches it back. A cut that wouldn't pay for its notice isn't made, so a result is never larger than the server's. Default projections ship for GitHub, Slack, Linear and Atlassian.
- **One mini for all your agents** — Claude Code, Codex, Cursor and other MCP clients share one running mini and one connection to each server. Servers connect concurrently, and a broken server file only skips that server.
- **`mini init` sets you up** — it imports the MCP servers you already use in Claude Code, Claude Desktop, Codex and Cursor, offers more from a curated catalog, runs browser logins, and connects mini to your agents, backing up each config it changes. `--import`, `--from` and `--add` set up servers without asking.
- **A page for each server** — `mini config SERVER` opens the server's page in your browser, starting mini first if it isn't running.
  - It lists the server's tools, with their descriptions, inputs and outputs, and a filter.
  - It says what state the server is in, and gives one next step that works: log in, set a missing variable, fix a command that can't run, or turn the server back on.
  - **Hide and show tools:** toggle tools, review the staged changes, and Apply. mini saves them to the server's file, and agents' tool lists change at once, with no reconnect.
  - **Try a tool:** fill in its arguments and Run it to see exactly what an agent would get: the result as mini trims it, how many tokens that saves, and what the server sent. A tool that doesn't declare itself read-only asks before it runs, and one declared destructive gets a stronger warning.
- **Server changes apply without a restart** — a running mini picks up added, edited and removed server files, projection and hidden-tool edits, and new logins, and tells agents their tool list changed. `config.yaml` and environment variables are read at startup. When an app opened from the Dock starts mini without a variable a server file uses, mini reads it from your login shell, as a new terminal would; servers an agent added never get it.
- **OAuth that keeps working** — logins run in the browser, connect the server at once, and land on the server's page to choose its tools. Tokens refresh before they expire and after a 401. mini identifies itself with a client ID metadata document and falls back to dynamic client registration. When a sign-in fails, the page and the terminal both say what went wrong and what to do next.
- **Works with old and new clients** — MCP 2026-07-28, including tool-list lifetimes, and earlier revisions negotiated properly on both sides. Trimmed results stay valid against each tool's advertised `outputSchema`, so clients that validate results accept them.
- **TOON output** — `response_format: toon` and `mini call -t` encode JSON results as [TOON](https://github.com/toon-format/toon): lossless, and much smaller than JSON for lists of records.
- **A CLI for scripts and checks** — `mini call` runs a tool directly and returns the trimmed data with what was cut, `mini ls` shows each server's connection state and tools, and `mini test` exits non-zero when a server is unhealthy.
- **Safe defaults** — mini runs locally over a private Unix socket with bearer authentication, and the config page uses a one-time link on `127.0.0.1`. HTTP servers can't redirect mini elsewhere. An agent can add only HTTP servers at runtime, unless you allow commands with `dangerous_allow_runtime_stdio: true`.
