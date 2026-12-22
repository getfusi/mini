# How clients handle large MCP responses

> Companion to [claude-code-mcp-loading.md](claude-code-mcp-loading.md) and
> [codex-mcp-loading.md](codex-mcp-loading.md), which cover tool schemas. This doc covers what
> happens to a `CallToolResult` once a client receives it. Checked 2026-12-20 against source at
> these commits: Codex `b294c915a6`, OpenCode `b7df66701c`, Pi `8c9aa787a`, pi-mcp-adapter
> `1382423`, pi-mcp-extension `4e1b243`, Grok Build `2bdd1d6a` (2026-09-29), OpenClaw
> `b7448f378e27`. Claude Code was checked against its public docs and, for the field
> handling and the over-limit behaviour, by running version 2.1.353 on 2026-12-21. Codex was also run (CLI 0.177.4) on 2026-12-21.

## Size limits

| Client | Limit | Past the limit |
|---|---|---|
| Claude Code | 50,000 chars for a successful result with no image. Separate `MAX_MCP_OUTPUT_TOKENS`, default 25,000 tokens (counting method not documented). | Saves the full result to the session's `tool-results` directory and gives the model the file path and a preview of about the first 2,000 chars. A tool can raise its own threshold to 500,000 chars with `_meta["anthropic/maxResultSizeChars"]` in its `tools/list` entry. Transcript viewer warns at 10,000 tokens. Error results are not saved: past ~11,000 chars they keep the first and last 5,000. |
| Codex, the default exec route | The script's printed output: 10,000 tokens (bytes/4, about 40,000 bytes) per exec call. The model can raise or lower it with a `// @exec: {"max_output_tokens": N}` first line. The script itself receives the whole result uncut. | Keeps head and tail with a `…N tokens truncated…` marker. The dropped part is not saved anywhere the model can read. |
| Codex, direct calls (opt-in via `direct_only_tool_namespaces`) | Model `truncation_policy` (10,000 tokens for every bundled model) x 1.2 for MCP results, with tokens counted as bytes/4: ~48,000 UTF-8 bytes. Unknown models get 12,000 bytes. | Keeps head and tail 50/50 with a `…N tokens truncated…` marker. Several text blocks share one budget in order: the block that overflows is middle-cut and later text blocks are dropped. The dropped part is not saved anywhere the model can read. Overrides: `tool_output_token_limit`, and per tool `[mcp_servers.<server>.tools.<tool>] output_token_limit`. |
| OpenCode | 2,000 lines or 51,200 bytes over all text blocks joined. Global `tool_output: {max_lines, max_bytes}` only. | Keeps head and tail (about half each) with a `[lines X-Y of M cut …; full output saved to <file>]` note. Full text is saved under the data directory's `tool-output/` for 7 days. |
| Pi (built-in MCP) | Direct or deferred mode: 20,480 bytes over all text blocks. Codemode (the default): script output capped at 40,000 chars. | Direct: head and tail, about 10 KB each, full text saved to a temp file. Codemode: head and tail of the script output. |
| Pi add-on pi-mcp-adapter | 2,000 lines or 51,200 bytes | Keeps the head and saves the full text. A single line over 50 KB shows only a notice. |
| Pi add-on pi-mcp-extension | None | Nothing is cut. |
| Grok Build | 20,000 bytes over all text joined. Overrides: `[mcp] max_output_bytes`, `GROK_MAX_MCP_OUTPUT_BYTES`. | Keeps the head only. Full output is saved to the session folder with a pointer. |
| OpenClaw | Total text of one result, by the model's context window: 64,000 chars at 200k tokens or more, 32,000 at 100k or more, 16,000 below. No config override. | Keeps ~70% head and 30% tail with a `[... N chars omitted … Full output: <path>]` marker and saves the full text to a temp file. |

## Which fields reach the model

| Client | Fields shown |
|---|---|
| Claude Code | `structuredContent` alone when present. Text blocks are dropped, embedded resource text still shows. Otherwise every content block. On `isError` only `content`. |
| Codex, the default exec route | The script receives the whole `CallToolResult` as JSON minus `_meta`: `content`, `structuredContent` and `isError` together. Text blocks and `structuredContent` both show, so a mirrored result costs twice (the dedup flag is off). |
| Codex, direct calls | When `structuredContent` is present and not null, only that, as compact JSON. Every content block is dropped, including on errors. Otherwise every content block. An opt-in flag (off by default) sends both. `isError` and result `_meta` are never shown. |
| OpenCode | Direct calls: `content` only, and `structuredContent` only when `content` is empty. `_meta` never shown. |
| Pi (built-in) | Every content block. `structuredContent` only when `content` is empty. `_meta` dropped. |
| pi-mcp-adapter | Every content block, then `structuredContent` appended by default. |
| pi-mcp-extension | Every content block. `structuredContent` only when `content` is empty. |
| Grok Build | Appends `structuredContent` JSON last unless a text block already holds the same JSON. Drops `resource_link`, audio and `_meta`. |
| OpenClaw | Sends `structuredContent` as its own text block, and drops a text block only when it mirrors it exactly. Validates successful `structuredContent` against `outputSchema`, and a mismatch is a protocol error. |

Other facts that touch results:

- OpenCode runs MCP tools in Code Mode by default: the model's script gets `structuredContent`, or
  the JSON text parsed, uncut. Pi's default codemode hands the script the whole result uncut. In
  both, only what the script returns is limited.
- Codex compacts input schemas over 5,000 bytes and does not send `outputSchema` in direct mode.
  Every model in its catalog sets `tool_mode: code_mode_only`, which overrides the `code_mode`
  feature flags. So code mode is the only route for catalog models, whatever the number of tools.
  Direct calls apply only to servers listed under `features.code_mode.direct_only_tool_namespaces`
  and to models with no `tool_mode`.
- Grok Build always reaches MCP tools through tool search and cuts descriptions at 2,048 chars.
- OpenClaw cuts descriptions at 1,200 chars and server instructions at 2,000. Tool search is on
  by default.
- Claude Code cuts descriptions and server instructions at 4,096 chars when loaded upfront and
  16,384 when loaded through tool search.

## What this means for mini

- Codex is the client where a cut is unrecoverable. By default a result must fit about 40,000
  bytes once printed as JSON, which escapes quotes and newlines. Direct calls allow about 48,000.
- The 25,000-char whole-document cap in the bundled rules is a token-cost choice, not a client
  limit. It fits Claude Code, Codex, OpenCode and OpenClaw (200k models). 25K is the 90th
  percentile of sampled public Confluence pages.
- Grok Build and Pi direct calls cut at about 20 KB. Both save the full text, so the cost is a
  second read.
- Code mode in Pi, OpenCode and Codex passes the result to a script uncut, so mini's trimming is
  the only bound there.
- Clients that drop the end of an oversized result (Codex direct calls with several blocks, Grok
  Build) lose a notice placed last. Past 50,000 chars Claude Code shows the model only a preview of the
  start, so a notice placed last is seen only if the model reads the saved file.
- Claude Code shows only `structuredContent` when it is present, so a notice must be inside it.
  Codex does the same on direct calls. By default it shows text and `structuredContent` together,
  so a mirrored result costs double there.
- Strings with no rule get the 2K default (~500-700 tokens). A cut only saves tokens when the
  agent usually stops at it, which holds for lists and search but not for single-item gets.
- A cut text ends in ` [mini cut N chars]`, because the notice alone is easy to miss: in agent
  tests on 2026-12-22 Haiku found an answer in the cut part in 0 of 10 runs without the mark and 26 of 40 with it.
  Without the number (`[mini trimmed this field]`) it was 9 of 20. Pointing the mark at `read` did not help. Sonnet and
  Terra found it in every run, mark or not. A list cut has no mark: agents read the rest in 11 of
  12 runs from the notice alone, and an extra item could break the tool's `outputSchema`.
- `read` returns the stored field unprojected. A jq string slice (`.body[5000:]`) fetches only
  the part that was cut.
