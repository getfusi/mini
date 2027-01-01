# Logins and tokens

A server signs you in one of two ways:

- **A browser login.** Linear, Slack, Sentry, Atlassian and many others. mini opens the provider's login page and keeps the login for you.
- **A token or API key** that you create on the provider's site and give to mini. GitHub's MCP server works this way.

When `mini init` finishes, it lists each server that still needs a step:

| Line | What to do |
|---|---|
| needs a login | Run `mini login NAME`. |
| needs a token or key | Add a token to the server's file. See [Tokens and API keys](#tokens-and-api-keys). If the provider offers only OAuth apps, see [Your own OAuth app](#your-own-oauth-app). |
| needs VAR, which isn't set | The server's file uses `${VAR}`. Export it and run `mini daemon restart`, or write its value into the file. |
| turned mini away (401) | The server refused the token in its file. Replace it with a working one. |

## Browser logins

```bash
mini login linear
```

mini opens your browser on the provider's login page, and prints the link in case the browser doesn't open. After you approve, the browser comes back to mini on `http://localhost:6464/callback` (port 3118 for Slack), then the terminal prints `logged in to linear` and the browser opens linear's page in mini, which says it's connected and how many of its tools are enabled. Press Review there to choose which ones your agents see. If mini isn't running yet, `mini login` starts it, as an agent would. mini waits 15 minutes for you to finish. If that runs out, it says so and prints the command to try again. Logins come back on the same port, so starting another cancels one still waiting, and its terminal says so.

`mini add` and `mini init` start the same login for a server that needs one, and the browser lands on the server's page the same way. `mini init` saves the servers it adds when it finishes, except one you log in to, which it saves as the login starts so that mini can run the login and show the server's page. If you quit init, it keeps those servers whose login finished and removes the rest. If mini can't start, the login still works, but the browser stops on the login page.

mini keeps the login in `~/.mini/internal/linear.token.json`, readable only by you, and refreshes it when it expires. A running mini uses a new login without a restart: it reconnects the server with it, whether the server was waiting for a login or already connected.

### Logging in again

Run `mini login NAME` again when:

- `mini status` or your agent says the server needs a login or a new login;
- a call fails because the login lacks a permission (a scope);
- you changed the server's URL or OAuth settings. mini stops using a login made for different settings.

Then retry the call. mini doesn't repeat a failed call by itself.

Without a terminal, ask your agent to log you in to the server. mini gives it a link for you to open in a browser on the same computer.

### Adding a server through your agent

You can ask your agent to add a server, such as "add Notion to mini". If the server needs a login:

- **In mini's catalog**, such as Notion or Linear: mini opens the login page.
- **Anywhere else**: your agent should show you the server's address and the site you'll sign in at, then give you the link once you say both look right.

**Check the server's address before you log in.** A fake server can send you to a real company's login page and then use your login itself.

If the server needs a token, add it yourself with `mini add`. Never paste a token into the chat.

## Tokens and API keys

Some servers, such as GitHub, need a token that you create on the provider's site.

1. **Create the token.** For GitHub, go to [github.com/settings/personal-access-tokens](https://github.com/settings/personal-access-tokens). Give it access to the repositories and permissions your tools need, or their calls will fail.
2. **Open the server's file**, such as `~/.mini/servers/github.yaml`.
3. **Add the token** at the top of the file:

   ```yaml
   headers:
       Authorization: Bearer <your token>
   ```

   If `mini init` already put these lines there, remove the `#` in front of each one.
4. **Save the file**, then run `mini status` to check.

You can keep the token out of the file by naming an environment variable instead:

```yaml
headers:
    Authorization: Bearer ${GITHUB_TOKEN}
```

The header is sent as written. Most providers want `Bearer ` before the token, but check the provider's MCP documentation.

For a provider that wants its own header, such as `X-API-Key`, use an `auth:` block:

```yaml
auth:
    type: apikey
    header: X-API-Key
    token: ${ACME_API_KEY}
```

A file can have only one `auth:` block. `type: bearer` with `token:` adds the `Bearer ` prefix for you.

A server that runs as a local command takes its keys as environment variables:

```yaml
command: npx
args: ["-y", "acme-mcp"]
env:
  - ACME_API_KEY=${ACME_API_KEY}
```

### Environment variables

`${NAME}` works in `headers`, `env`, `auth.token` and `auth.client_secret`. If a variable isn't set, mini doesn't connect to that server, and `mini status` names the missing variable.

mini runs in the background and keeps the environment it started with. Apps opened from the Dock or a desktop menu, like Claude Desktop, don't read your shell profile, so when one of them starts mini and a variable is missing, mini reads it from your login shell, the way a new terminal would. It keeps only the variables your server files name, and a server an agent added never gets them. If your profile fails or takes longer than 10 seconds, `mini status` says so. A mini that serves one agent on its own, with `mini connect --no-daemon` or when the background mini can't start, uses only the environment its app gave it.

A server that runs as a local command also sees the other variables mini was started with. To have `mini call` use your terminal's value instead, name the variable in the server's file:

```yaml
env:
  - AWS_PROFILE=${AWS_PROFILE}
```

Your agents always use the value mini has. To change it, restart mini with the new one: `AWS_PROFILE=staging mini daemon restart`.

After you add or change a variable:

1. Export it in your shell profile and open a new terminal.
2. Run `mini daemon restart` from that terminal.

You can also write the token into the file directly. mini writes server files readable only by you, but they're plain text, so keep them out of anything you share or commit.

## Your own OAuth app

A few providers don't let mini register itself. mini's catalog doesn't include them, but you can add one with `mini add NAME --no-connect --url URL` and use an app you create with the provider:

1. In the provider's developer settings, create an OAuth app with the redirect URI `http://localhost:6464/callback`, exactly. If the provider offers an app type for MCP clients, pick it, and enable the scopes its MCP guide lists.
2. In the server's file, add an `auth:` block with the client ID and, if the app has one, the client secret and the issuer:

   ```yaml
   auth:
       type: oauth2
       issuer: <authorization server issuer>
       client_id: 1209876543210
       client_secret: ${ACME_CLIENT_SECRET}
   ```

   The issuer must match the provider's authorization server exactly, including any path or trailing slash. An app without a client secret can leave it out: mini logs in where the server's login runs, shows that site when the login starts, and from then on refuses a login run anywhere else.
3. Run `mini login NAME`.

`mini init` keeps the client ID and port of a server it imports from Claude Code, but not its secret. If the app has one, add `client_secret` and `issuer` yourself.

If port 6464 is taken, set `auth.callback_port` to another port and register that one in the redirect URI instead. If the provider rejects the redirect URI, compare it with the `redirect_uri` in the link `mini login` prints.

## Removing a server

```bash
mini rm linear
```

This deletes the server's file and the login mini saved for it, and your agents stop seeing its tools. It doesn't revoke the login with the provider: to do that, remove mini from the connected apps in the provider's account settings.
