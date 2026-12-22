# Troubleshooting

Start with:

```bash
mini status
```

It shows `ok` or the error for each server, with what to do. When mini is running for your agents, this is what they see. Otherwise it checks each server from your terminal, and says so.

## Restart mini

All your agents share one mini that runs in the background. The first agent that needs it starts it, and it keeps the environment and `config.yaml` it started with. When that agent's app didn't read your shell profile, mini reads the variables your server files use from your login shell as it starts.

```bash
mini daemon status    # is it running
mini daemon restart   # restart it with your terminal's current environment
mini daemon stop      # stop it; the next agent starts it again
```

Restart after you change an environment variable a server uses, change `config.yaml`, or install a command a server runs. Your agents stay connected. Changes to server files don't need a restart.

After you upgrade mini, the next agent chat replaces an older mini that's still running.

## Upgrade from v0.1

Some settings have new names in v0.2, and mini doesn't change your files for you. Look for the old names in every file in `~/.mini/servers/`, even if you never edited one: mini v0.1 wrote some of them itself, for example when you added GitHub or disabled a tool on the config page.

| Old setting | New setting |
|---|---|
| `hidden: [delete_file]` under `permissions` | `delete_file: disabled` under `permissions.tools` |
| `new_tools: hidden` | `new_tools: disabled` |
| `visible: [list_issues]` under `permissions` | `list_issues: enabled` under `permissions.tools` |
| `string_limits` | `text_limits` |
| `array_limits` | `list_limits` |
| `default_string_limit` in `~/.mini/config.yaml` | `default_text_limit` |

[Configuring mini](configuration.md#disable-a-tool) shows the new lines in place. Until you change a file, a server with the old `permissions` doesn't connect, and one with the old limits connects without any of its trimming rules. mini ignores `default_string_limit`, with a warning.

Run `mini daemon restart` when you're done, then `mini ls SERVER` for each server you changed. It prints a warning or an error if an old name is left in that server's file.

To log in to a server, `mini auth` is now `mini login`.

## A login timed out

`mini login` waits 15 minutes for the browser to come back. If it runs out, the terminal says so and prints the command to run again, such as `mini login linear`. The browser shows its own error page then, because mini has stopped listening.

If the browser says the page is from an earlier or different login, use the newest login tab, or run `mini login NAME` again.

## Your agent doesn't see mini's tools

1. **Start a new chat**, or restart the agent. Most agents load their MCP servers when a chat starts.
2. **Check the agent has mini.** Look for a `mini` entry in its MCP settings, or see [Connecting agents](agents.md).
3. **Check the agent can run mini.** Agents started from the Dock or a desktop launcher may not find `mini` on their `PATH`. Use the full path from `command -v mini` in the agent's settings.
4. **Check the server.** `mini status` shows whether each server connected. A server that needs a login or a token has no tools until it gets one.
5. **Check it isn't disabled.** A disabled tool doesn't appear. Run `mini config SERVER` to see.

Your agent sees tools named `SERVER__TOOL`, such as `github__list_issues`.

## Common errors

- **`needs a login`**, **`NAME is not logged in`** or **`needs a new login`**: run `mini login NAME`. If the server uses a token instead, as GitHub does, add the token to its file. See [Tokens and API keys](logins.md#tokens-and-api-keys).
- **`turned mini away (401)`**: the server refused the token in its file. Replace it with a working one.
- **`NAME isn't set where mini runs`**: a variable the server file uses isn't set for mini. Set it, then run `mini daemon restart` from that terminal.
- **`${NAME} isn't expanded`**: variables only work in `headers`, `env`, `auth.token` and `auth.client_secret`.
- **`didn't finish within tool_timeout`**: the tool took longer than the limit, 55 seconds unless you changed it. Set a longer `tool_timeout`, such as `tool_timeout: 5m`, in the server's file.
- **`servers/NAME.yml is ignored`**: rename the file so it ends in `.yaml`.
- **`mini ignores NAME`**: the file has a setting mini doesn't know, often a typo. Fix its name or delete the line. The rest of the file still applies.
- **`isn't a setting; rename it to permissions`** or **`move it under permissions`**: mini doesn't load the file, because a tool you meant to turn off could stay on. Fix the line it names.
- **`permissions takes only new_tools and tools`**, **`new_tools is "hidden"`** or **`unknown projection option`**: the server's file has a misspelled setting or one from v0.1. See [Upgrade from v0.1](#upgrade-from-v01).
- **`NAME needs a token`** or **`NAME doesn't let mini log in by itself`**: [add a token](logins.md#tokens-and-api-keys) to the server's file if the provider offers one, or use [your own OAuth app](logins.md#your-own-oauth-app).
- **A call fails with 403 or 404**: the token lacks access to that repository or resource.

Errors, the log and `mini status` show a URL with only its scheme, host and path, for example `https://mcp.example.com/mcp`. mini drops the query and any username or password, since they can hold an API key. That includes URLs inside an upstream server's own error messages. To see the full URL, look in the server's file.

## Logs

mini's background process writes its log to `~/.mini/internal/daemon/daemon.log`. Once it passes 10 MB, mini moves it to `daemon.log.old` and starts a new one. For more detail, set `log_level: debug` in `~/.mini/config.yaml` and run `mini daemon restart`.

Read it before you share it, for example in a bug report, and remove anything private.

## Uninstall

1. **Remove mini from your agents.** `mini init` saved each settings file it changed next to the original, as `*.minibackup.*`, for example `~/.claude.minibackup.json`. Restore those if you haven't changed the files since, or delete the `mini` entry from each agent's MCP settings.
2. **Stop mini:** `mini daemon stop`.
3. **Delete the program:** `brew uninstall --cask mini` if you used Homebrew. Otherwise delete the file that `command -v mini` prints.
4. **Delete your settings, logins and stored results:** `rm -rf ~/.mini`.
