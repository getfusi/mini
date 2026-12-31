# Changelog

## v0.2.0 — 2026-12-31

**Before you upgrade:** some settings have new names, and mini now refuses settings it doesn't know. [Upgrade from v0.1](docs/troubleshooting.md#upgrade-from-v01) shows what to change.

- **Your agent can set up servers with you** — ask it to "add Notion to mini", log in when the page opens, then ask it which tools to keep and what to trim. For a server outside mini's catalog, [check its address first](docs/logins.md#adding-a-server-through-your-agent). ([#57], [#100], [#107], [#109], [#153], [#157]; fixes [#22])
- **Long documents stay whole** — a result's one long text keeps 25,000 characters instead of 2,000, and a mark shows where mini cut. ([#27], [#93], [#116]; fixes [#24])
- **Each project gets its own local servers** — a server such as Playwright starts in your project's folder, and two projects no longer share a browser tab. `session_mode: shared` goes back to one copy, which runs in your home folder. ([#137], [#138], [#163], [#166])
- **`mini call` uses the running mini** — it's faster and reaches the same server as your agent. `--no-daemon` connects separately, and `--projection` tries a trimming rule without saving it. ([#98], [#140])
- **More time for slow servers** — a local server gets 1 minute to start in the background, and a tool call gets 55 seconds instead of 30. `handshake_timeout` and `tool_timeout` change these limits. ([#82], [#117])
- **Clearer errors** — `mini status` names the setting to fix, and shows what a local server printed before it stopped. When a login can't be renewed, mini shows the reason the provider gave, with your secrets hidden. ([#91], [#113], [#114], [#130], [#148], [#155], [#162], [#164], [#165]; fixes [#26])
- **`mini init` keeps more of your setup** — it keeps tools turned off if you turned them off in Codex, unless another agent you import from allows them, and the OAuth app details of servers from Claude Code. ([#21], [#50]; fixes [#20], [#49])
- **No repeated tool calls** — mini never sends a call again when it can't tell whether the tool ran. ([#118], [#128])
- **More reliable** — a broken server reply or a slow `read` filter no longer takes mini down, and long numbers, such as IDs, reach the server exactly as typed. ([#129], [#133])
- **Tools keep the server's order** — they're no longer sorted by name. mini refuses a server with more than 1,000 tools. ([#121], [#149])
- **Renamed settings** — `permissions.hidden` and `visible` are now one line per tool under `permissions.tools`. `string_limits`, `array_limits` and `default_string_limit` are now `text_limits`, `list_limits` and `default_text_limit`. ([#110], [#112])
- **Renamed commands** — `mini auth` is now `mini login`, and `mini connect --standalone` is now `mini connect --no-daemon`. ([#55], [#143]; fixes [#23])
- **Removed** — `mini test` (use `mini status`), `mini completion`, the `--from-*` options of `mini add` (use `mini init --from`), `strip_markup`, `auto_strip_threshold`, `content_fields` and `max_pending_requests`. ([#63], [#77], [#87], [#148], [#152]; fixes [#31])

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

[#20]: https://github.com/getfusi/mini/issues/20
[#21]: https://github.com/getfusi/mini/pull/21
[#22]: https://github.com/getfusi/mini/issues/22
[#23]: https://github.com/getfusi/mini/issues/23
[#24]: https://github.com/getfusi/mini/issues/24
[#26]: https://github.com/getfusi/mini/issues/26
[#27]: https://github.com/getfusi/mini/pull/27
[#31]: https://github.com/getfusi/mini/issues/31
[#49]: https://github.com/getfusi/mini/issues/49
[#50]: https://github.com/getfusi/mini/pull/50
[#55]: https://github.com/getfusi/mini/pull/55
[#57]: https://github.com/getfusi/mini/pull/57
[#63]: https://github.com/getfusi/mini/pull/63
[#77]: https://github.com/getfusi/mini/pull/77
[#82]: https://github.com/getfusi/mini/pull/82
[#87]: https://github.com/getfusi/mini/pull/87
[#91]: https://github.com/getfusi/mini/pull/91
[#93]: https://github.com/getfusi/mini/pull/93
[#98]: https://github.com/getfusi/mini/pull/98
[#100]: https://github.com/getfusi/mini/pull/100
[#107]: https://github.com/getfusi/mini/pull/107
[#109]: https://github.com/getfusi/mini/pull/109
[#110]: https://github.com/getfusi/mini/pull/110
[#112]: https://github.com/getfusi/mini/pull/112
[#113]: https://github.com/getfusi/mini/pull/113
[#114]: https://github.com/getfusi/mini/pull/114
[#116]: https://github.com/getfusi/mini/pull/116
[#117]: https://github.com/getfusi/mini/pull/117
[#118]: https://github.com/getfusi/mini/pull/118
[#121]: https://github.com/getfusi/mini/pull/121
[#128]: https://github.com/getfusi/mini/pull/128
[#129]: https://github.com/getfusi/mini/pull/129
[#130]: https://github.com/getfusi/mini/pull/130
[#133]: https://github.com/getfusi/mini/pull/133
[#137]: https://github.com/getfusi/mini/pull/137
[#138]: https://github.com/getfusi/mini/pull/138
[#140]: https://github.com/getfusi/mini/pull/140
[#143]: https://github.com/getfusi/mini/pull/143
[#148]: https://github.com/getfusi/mini/pull/148
[#149]: https://github.com/getfusi/mini/pull/149
[#152]: https://github.com/getfusi/mini/pull/152
[#153]: https://github.com/getfusi/mini/pull/153
[#155]: https://github.com/getfusi/mini/pull/155
[#157]: https://github.com/getfusi/mini/pull/157
[#162]: https://github.com/getfusi/mini/pull/162
[#163]: https://github.com/getfusi/mini/pull/163
[#164]: https://github.com/getfusi/mini/pull/164
[#165]: https://github.com/getfusi/mini/pull/165
[#166]: https://github.com/getfusi/mini/pull/166
