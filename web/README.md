# mini's config page

The page `mini config SERVER` opens: one server's tools, which of them agents can use, and Try it. It's
Preact 11 and strict TypeScript, built by Vite into `internal/configui/dist`, which `go build` embeds and
`internal/configui` serves on 127.0.0.1 with a hand-written `index.html`.

## Run, test, build

Node 24, or another version `engines` in package.json allows; install once with `npm ci --prefix web`.

```bash
npm run --prefix web check     # prettier --check, tsc, oxlint --type-aware, vitest, vite build, dist check
npm run --prefix web test      # vitest only; add a path or -t "name" to narrow it
npm run --prefix web build     # rebuild internal/configui/dist
npm run --prefix web format    # prettier --write
scripts/e2e.sh                 # Playwright smoke tests in e2e/ against a freshly built mini, in a throwaway HOME
```

The smoke tests open the page through the link `mini config` hands its `browser_command`, fail on any console
error, failed request or CSP violation, and check that Apply reaches the server's file and Try it runs a tool.
They're not in `check`, since they need a browser; CI runs them as their own job. `site/fold/check.mjs` uses this
package's Playwright too, so the repo pins one version.

To see the page, build it, then `go build -o mini ./cmd/mini` and run `mini config SERVER` (use a scratch
`HOME` and `--config DIR` to stay off your own setup).

## Rules

- **Commit the build.** `go install` and `go build` need no Node, so `internal/configui/dist` is committed.
  After changing anything under `web/`, or the `internal/webtheme` files it imports, run
  `npm run --prefix web build` and commit what it writes; `check` fails when the committed bundle isn't what
  the sources build.
- **Nothing external.** The page loads only what mini serves: no CDN, font, analytics or other fetch. The
  CSP (`internal/configui/handler.go`) is `default-src 'none'` with `'self'` for scripts, styles, images,
  fonts and fetches, so an outside URL or an inline `<script>`/`style="…"` string fails in the browser.
  Setting a style property from code (`el.style.fontSize`) is fine.
- **Upstream text is text.** Tool names, descriptions, schemas and results come from MCP servers and are
  untrusted: render them as JSX children or attributes, never as HTML. Lint forbids
  `dangerouslySetInnerHTML`, `innerHTML`, `outerHTML` and `insertAdjacentHTML`. An upstream name never goes
  into an `id` (it may hold a space); number the element instead.
- **One login screen.** The "Connected" and "Login failed" screen is also the page the login callback
  serves (`internal/auth/login_page.html`), which inlines everything because its server exits after the
  login. Both take their styles from `internal/webtheme/theme.css` and their colours from `palette.css`,
  their marks and shared words from `sign_in.json`, and fit the name with `fit_name.js` (the login page
  inlines it, allowed by its hash).

## Layout

```
src/
  main.tsx    renders App into #app
  app.tsx     App: the session, then the ServerPage for its one server
  api/        fetch client and the wire types, held to Go's JSON by wire.test.ts
  model/      the page's logic as plain TypeScript: status copy, listing, permission edits, Try it
  hooks/      state and effects: polling, the permission editor, the list's view, tool runs, the copy button, page-wide keys
  views/      components; server_page.tsx wires the hooks to them
  testing/    test setup, a fake mini (fake_api.ts) and helpers that render the whole page
e2e/          Playwright smoke tests against the real mini and a fake MCP server
```

`model/` and `api/` may not import Preact, hooks or views (lint enforces it), so the rules are tested
without rendering.

## Conventions

- Components take one readonly props object; functions stay within 25 lines and files within 300 (lint
  checks the first). Split by concept, not by size alone.
- Tool-list state is grouped, not drilled one prop at a time: `ToolListView` (filter, open rows, folded
  sections, Tab stop, changes-only) from `useToolList`, and `PermissionEditor` (staged edits and Apply) from
  `usePermissionEditor`. Components take the parts they read with `Pick<…>`.
- Heading levels follow the layout through `views/headings.tsx`; style headings by class, not by tag.
- Tests use Testing Library and user-event and find things the way a person does: by role and name, by
  label, by text. Most render the whole `App` against `fakeAPI`; `pollNow` stands in for the next poll.
  Preact runs effects after paint, so wait (`waitFor`) for anything an effect does, such as moving focus.
- A test fails on any `console.error`, which is where `preact/debug` reports misuse.

## Enabled, disabled and the saved list

The page says a tool is enabled or disabled; the server file and the wire store a mode and a list whose
meaning flips with the mode:

| `new_tools` | "Automatically enable new tools" | a tool named in `listed` | a tool not named | server file key       |
| ----------- | -------------------------------- | ------------------------ | ---------------- | --------------------- |
| `visible`   | on                               | disabled                 | enabled          | `permissions.hidden`  |
| `hidden`    | off                              | enabled                  | disabled         | `permissions.visible` |

The Go handlers send each tool's state as `Tool.hidden`; `serverTools` turns it into `ToolView.enabled`,
and everything after that speaks of enabled tools. The mode and the list are read by the helpers in
`model/permission_edits.ts` (`savedNewTools`, `newToolsAfter`, `absentNames`, `permissionsAfter`,
`savedChange`) and, through them, by the copy that describes them: the new-tools setting, the absent note
and the card's absent summary, and the drift notice. Switching the mode rewrites the list so that no tool
changes state, and a listed name the server doesn't offer is kept (the absent note) until it's removed.
