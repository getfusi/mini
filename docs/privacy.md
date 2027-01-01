# Privacy and security

mini runs on your computer. Your tools' answers go from each server to mini, and from mini to your agent, without passing through fusi or anyone else.

## What mini sees

mini handles everything that passes between your agents and the servers you add: the tool calls your agents make, the results the servers send back, and the logins and tokens those servers need. It needs them to trim results, disable tools and log in for you.

## What mini sends over the network

- **To the servers you add**, the calls your agents make, with that server's login or token.
- **To a server's login provider**, the requests a browser login needs, such as exchanging and refreshing a login.
- **To mini.getfusi.com**, one request for mini's catalog of servers when you run `mini init`. It carries no account, name or usage data. If the request fails, mini uses the catalog it was built with.

That's all. mini has no telemetry, analytics or crash reporting, and it doesn't check for updates.

When you log in to a provider that supports it, the provider may fetch mini's public client description from mini.getfusi.com. That request comes from the provider, not from your computer.

## What stays on your computer

Everything mini keeps is in `~/.mini`:

| What | Where |
|---|---|
| Your settings | `~/.mini/config.yaml` and `~/.mini/servers/*.yaml` |
| Browser logins | `~/.mini/internal/NAME.token.json` |
| Full results, so your agent can fetch what mini cut | `~/.mini/internal/responses/`, deleted after a day while mini is running, or when it next starts |
| mini's log | `~/.mini/internal/daemon/daemon.log` |

mini writes logins and the files it creates so only your user can read them. They're stored as plain files, not in your system's keychain, so anyone who can read your home folder can read them.

## Keeping tokens safe

- Put tokens in environment variables and write `${GITHUB_TOKEN}` in the server file, rather than the token itself. See [Tokens and API keys](logins.md#tokens-and-api-keys). If the app that started mini didn't have a variable, mini reads it from your login shell. It keeps only the variables your server files name, in memory, and never logs them.
- Don't commit or share `~/.mini`.
- `mini rm NAME` deletes a server's saved login. To revoke it entirely, remove mini from the connected apps in the provider's account settings.

## Who can reach mini

- Agents reach mini through a socket only your user can open, and each connection proves itself with a token mini keeps in `~/.mini`.
- The config page runs on `127.0.0.1` and opens with a one-time link.
- During a browser login, mini listens on `localhost:6464` (3118 for Slack) until the provider sends you back, or for 15 minutes.

## What your agents can change

Your agents can use mini's `config` tool to turn a server's tools on or off, change how results are trimmed, start a login, and add or remove servers. It doesn't show them a server's tokens, headers or environment variables. mini never takes login settings, headers or environment variables from an agent. A server an agent adds from outside mini's catalog is marked `agent_added: true` in its file and gets stricter checks: mini won't connect it to private network addresses, won't run a local command for it unless you allow that, and won't log in to it over unencrypted `http://`. mini also doesn't open the login page for it. Your agent gets a link to give you, once you've [checked the addresses](logins.md#adding-a-server-through-your-agent). To stop agents changing your servers or turning tools back on, block the `config` tool in your agent's permission settings.

Disabling a tool keeps it out of your agents' tool lists, and calls to it fail. For every other tool, your agent's own approval settings decide what runs without asking.

## Reporting a security problem

Please report it privately, as [SECURITY.md](https://github.com/getfusi/mini/blob/main/SECURITY.md) describes, not in a public issue. SECURITY.md also explains what mini protects against and its known limits.
