# Getting started

mini runs on macOS and Linux. Windows isn't supported yet.

## Install

Pick one. Each installs the same `mini` program.

```bash
# The install script puts mini in /usr/local/bin, or ~/.local/bin if that isn't writable
curl -fsSL https://mini.getfusi.com/install.sh | sh

# Homebrew
brew install --cask getfusi/tap/mini

# Go 1.27 or newer
go install github.com/getfusi/mini/cmd/mini@latest
```

You can [read the install script](https://github.com/getfusi/mini/blob/main/install.sh) before you run it. To choose the folder, set `MINI_INSTALL_DIR`.

Check that it's on your `PATH`:

```bash
mini version
```

## Set up with mini init

```bash
mini init
```

`mini init` walks you through four steps:

1. **Import.** It finds the MCP servers your agents already use and offers to move them into mini.
2. **Add.** You can add more servers from mini's catalog, such as GitHub, Linear, Slack and Atlassian.
3. **Log in.** It opens your browser for each server that needs a login.
4. **Connect.** It adds mini to your agents' MCP settings, keeping a backup of each file it changes.

At the end it lists anything left to do, such as a token to paste into a server's file. [Logins and tokens](logins.md) explains each line.

To skip the questions, use `mini init --import` (every server your agents use), `mini init --from cursor` (one agent or config file), or `mini init --add linear,sentry` (servers from the catalog). These leave logins and agent settings alone and print what's left to do.

## Make a first call

Start a new chat in your agent, so it loads mini, and ask for something a server can answer, for example:

> List the five most recent pull requests in golang/go.

Your agent sees each server's tools under mini, named like `github__list_pull_requests`. A long text that mini cut ends with a mark, and the result has a short `__mini` note that says what was cut. Your agent can ask mini's `read` tool for the rest.

You can also call a tool from your terminal, without an agent:

```bash
mini call github list_pull_requests '{"owner":"golang","repo":"go","perPage":5}'
```

## Check it worked

```bash
mini status
```

```
NAME    TRANSPORT  STATUS                                                   TOOLS
github  http       ok                                                       41
linear  http       error: linear is not logged in; run `mini login linear`  -
```

Every server should say `ok`. If one doesn't, its error says what to do. A server that runs as a command on your computer, such as one that starts with `npx`, may need up to a minute the first time, while it downloads. See [Troubleshooting](troubleshooting.md) if your agent doesn't show mini's tools.

## Next

- [Configuring mini](configuration.md): choose what your agents get from each tool.
- [Connecting agents](agents.md): add mini to an agent by hand.
