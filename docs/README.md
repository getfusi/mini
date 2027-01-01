# mini docs

mini sits between your AI agents and the tools they use. These pages cover how to set it up and run it day to day.

![Your tools send a full answer to mini, you choose what passes, and your agent gets a trimmed answer](images/call-flow-light.svg#gh-light-mode-only)
![Your tools send a full answer to mini, you choose what passes, and your agent gets a trimmed answer](images/call-flow-dark.svg#gh-dark-mode-only)

1. [Getting started](getting-started.md): install mini, run `mini init`, and make a first call through your agent.
2. [Connecting agents](agents.md): Claude Code, Codex, Cursor and Claude Desktop, and setting up any other agent by hand.
3. [Configuring mini](configuration.md): choose which fields to trim, cap long text and disable tools, from the config page or the server files.
4. [Logins and tokens](logins.md): browser logins, API tokens, where they're kept, logging in again and removing a server.
5. [Troubleshooting](troubleshooting.md): restarting mini, upgrading from v0.1, logins that time out, logs, missing tools and uninstalling.
6. [Privacy and security](privacy.md): what mini sees, what stays on your computer and where secrets live.
7. [CLI reference](reference/cli.md): every command and its flags.

How we build mini is in [internal](internal/), for contributors.
