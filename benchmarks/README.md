# Shared fixtures

`fixtures/` contains MCP response data shared by the eval runner, fake MCP integration tests, and bundled-projection shape regression tests. It includes captured responses and hand-written examples used to exercise representative tool shapes.

Keep each fixture at `fixtures/<server>/<tool>.json`. Use the `.live.json` suffix for a response captured from a live MCP session and `.schema.json` for an input schema. Shape regression tests protect required fields in bundled projections; they do not measure token savings or agent task quality. Use the evals for end-to-end behavior assessment.

For a captured response, call the tool through mini with raw output enabled and copy the saved MCP response from mini's internal response store. The upstream MCP server may transform API data, so raw REST responses are not interchangeable with MCP responses.

## GitHub savings

`github-savings.sh` measures how much smaller common GitHub MCP results are through mini than straight from GitHub:

```bash
GITHUB_TOKEN=... benchmarks/github-savings.sh [path/to/mini]
```

It needs bash 4 or newer (macOS ships bash 3.2; `brew install bash`), curl and jq.

**Method.** Each call goes to `api.githubcopilot.com/mcp` twice under MCP 2026-07-28, the version mini negotiates with it. *Raw* is the text a client that connects directly reads from the result. *Through mini* is the text `mini connect` returns for the same call with the bundled GitHub defaults and the global 2,000-character string limit. Both count every text item and embedded resource text, which is how `get_file_contents` returns a file. Tokens are approximated as characters / 4.

The workload is six read calls an agent makes on each of golang/go, kubernetes/kubernetes and microsoft/vscode: `list_issues` (10 open), `issue_read` of that list's first issue, `list_pull_requests` (10 open), `pull_request_read` of that list's first pull request, `search_code` (10 results) and `get_file_contents` of README.md. The repositories change daily, so a rerun gives different numbers; the script prints the date and each call's arguments.

**What it doesn't measure.**

- The cut text is one `read` away. Shorter results save tokens when the agent skims and moves on, but not when the agent then reads the rest: the `read` call and its result cost tokens too.
- Whether the agent still finishes its task. Use the evals for that.
- Linear, Slack and other servers.
