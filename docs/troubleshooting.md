# Troubleshooting

Start with:

```bash
mini status
```

It shows `ok`, a warning or an error for each server, with what to do. When mini is running for your agents, this is what they see. Otherwise it checks each server from your terminal, and says so.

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

Some settings have new names in v0.2. mini doesn't change your files for you, and it refuses a file that still has an old name. Look in `~/.mini/config.yaml` and in every file in `~/.mini/servers/`, even if you never edited one: mini v0.1 wrote some of these settings itself, for example when you added GitHub or turned off a tool on the config page.

In `~/.mini/config.yaml`:

| Old setting | New setting |
|---|---|
| `default_string_limit` | `default_text_limit` |
| `disable_auth_browser_open` | `disable_login_browser_open` |
| `auto_strip_threshold`, `content_fields` | Delete them. mini no longer strips HTML and Markdown. |

If you leave an old name in this file, mini ignores the whole file and uses its default settings.

In each server's file:

| Old setting | New setting |
|---|---|
| `hidden: [delete_file]` under `permissions` | `delete_file: disabled` under `permissions.tools` |
| `visible: [list_issues]` under `permissions` | `list_issues: enabled` under `permissions.tools` |
| `new_tools: hidden` | `new_tools: disabled` |
| `string_limits` | `text_limits` |
| `array_limits` | `list_limits` |
| `strip_markup` | Delete it. mini no longer strips HTML and Markdown. |
| `max_pending_requests` | Delete it. mini no longer has this limit. |

Until you fix the file, a server with an old `permissions` setting or `max_pending_requests` doesn't connect. One with the old limits or `strip_markup` connects, but without any of its trimming rules. [Configuring mini](configuration.md#disable-a-tool) shows the new settings in place.

When you're done:

1. Run `mini daemon restart`.
2. Run `mini status`. It names each file that still has an old name, with the line or the setting to fix.
3. Fix those and run `mini status` again, until no file has a problem. It may show only one mistake per file at a time.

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

- **`needs a login`**, **`NAME is not logged in`** or **`needs a new login`**: run `mini login NAME`.
- **`turned mini away (401)`**: the server refused the token in its file. Replace it with a working one.
- **`NAME isn't set where mini runs`**: a variable the server file uses isn't set for mini. Set it, then run `mini daemon restart` from that terminal.
- **`${NAME} isn't expanded`**: variables only work in `headers`, `env`, `auth.token` and `auth.client_secret`.
- **`didn't finish within tool_timeout`**: the tool took longer than the limit, 55 seconds unless you changed it. Set a longer `tool_timeout`, such as `tool_timeout: 5m`, in the server's file.
- **`the call may have run`** or **`the tool may still finish`**: mini lost the server, or stopped waiting, before it had an answer. mini doesn't repeat the call. Check whether it worked before you run it again.
- **`servers/NAME.yml is ignored`**: rename the file so it ends in `.yaml`.
- **`unknown setting on line 3`**: the file has a setting mini doesn't know, often a typo or a name from v0.1. Fix that line or delete it. Until you do, a server that's already running keeps its previous settings, even though `mini status` shows the error, and any other server stays off. For `config.yaml`, mini uses its default settings; after you fix it, run `mini daemon restart`.
- **`invalid config`** on a server's page: the server's file has a mistake. The page names the file to fix, and Show details says what's wrong. The server's tools still work meanwhile.
- **`permissions takes only new_tools and tools`** or **`must be enabled or disabled`**: the server's file has a misspelled setting or one from v0.1, and mini doesn't use the file until you fix it. See [Upgrade from v0.1](#upgrade-from-v01).
- **A warning about trimming rules** in `mini status`: a rule has a misspelled name, one from v0.1, or a value of the wrong kind. The warning names the rule and usually its line, and says what's wrong with it. The server's tools still work, but without its trimming rules, or with the previous ones if mini had already loaded them.
- **`it didn't start within handshake_timeout`**: the server's command took too long to start. Run the command in a terminal to see why. If it's only slow, set a longer limit, such as `handshake_timeout: 3m`, in the server's file.
- **`hasn't connected yet; mini keeps trying`**: wait a minute, then run `mini status` again. The first start of a server that runs with a command like `npx` can be slow, because it downloads the server. `mini ls` waits only 15 seconds, so a slow server can look broken there.
- **`NAME needs a token`**: logging in doesn't work for this server. Create a token and [add it to the server's file](logins.md#tokens-and-api-keys). `mini ls` shows this as `needs-token`.
- **`NAME doesn't let mini log in by itself`**: [add a token](logins.md#tokens-and-api-keys) if the provider offers one, or use [your own OAuth app](logins.md#your-own-oauth-app).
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
