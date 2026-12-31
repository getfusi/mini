import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { expect, onTestFinished, test, vi } from "vitest";
import type { ServerView } from "../api/types.ts";
import { readyServer } from "../testing/fake_api.ts";
import { finishGreeting, openedFrom, pollNow, renderApp, toolSwitch } from "../testing/page.tsx";
import { ServerHeader, StatusNotice } from "./server_status.tsx";
import { SignedInPanel } from "./sign_in.tsx";

const HINTS = [{ readOnlyHint: true }, { readOnlyHint: false }, { destructiveHint: true }, undefined];
const linear = (saved: Partial<ServerView> = {}) =>
  readyServer(
    "linear",
    HINTS.map((annotations, i) => ({ name: `t${i}`, permission: i === 0 ? "disabled" : "enabled", annotations })),
    {
      host: "mcp.linear.app",
      permissions: { new_tools: "enabled", tools: { t0: "disabled", gone: "disabled" } },
      ...saved,
    },
  );

test("opened by mini config, the page is the server's: its name, state, purpose and tools", async () => {
  renderApp(linear());
  expect(await screen.findByRole("heading", { level: 1, name: "linear" })).toBeTruthy();
  expect(screen.getByText("ready")).toBeTruthy();
  expect(screen.getByText(/Choose which tools your agents can use/)).toBeTruthy();
  expect(screen.getAllByRole("heading", { level: 2 })).toHaveLength(4);
  expect(document.title).toBe("linear · mini");
});

test("after a sign-in the page greets the server and folds its tools into a card under the greeting", async () => {
  openedFrom("linear", { signIn: true });
  renderApp(linear());
  await finishGreeting();
  expect(await screen.findByText("linear is now connected to mini.")).toBeTruthy();
  expect(screen.getByText("Go back to your terminal or agent. You can close this tab.")).toBeTruthy();
  expect(screen.getByRole("heading", { level: 1, name: "linear" })).toBeTruthy();
  expect(screen.getByText("mcp.linear.app")).toBeTruthy();
  const card = screen.getByRole("region", { name: "Configure tools" });
  expect(within(card).getByText("3 of 4 tools are enabled.")).toBeTruthy();
  expect(
    within(card).getByText("1 disabled tool isn't offered by linear right now. It'll stay disabled if it comes back."),
  ).toBeTruthy();
  expect(within(card).getByText("Read only: 0 of 1 enabled")).toBeTruthy();
  expect(within(card).queryByRole("switch")).toBeNull();
});

test("after a sign-in the greeting shows at once, and a loading card takes the tools' place until they're in", async () => {
  openedFrom("linear", { signIn: true });
  const { api } = renderApp({ ...linear(), state: "logging_in", tools: [] });
  await screen.findByText("mcp.linear.app");
  expect(screen.getByText("linear is now connected to mini.")).toBeTruthy();
  const status = screen.getByRole("status");
  expect(status.textContent).toBe("");
  await finishGreeting();
  const loading = screen.getByRole("region", { name: "Configure tools" });
  expect(within(loading).getByText("Loading tools…")).toBeTruthy();
  expect(status.textContent).toBe("Loading tools…");
  expect(screen.queryByRole("link", { name: "mini is by fusi" })).toBeNull();
  api.queue("/api/server", linear());
  await pollNow(api);
  expect(await screen.findByText("3 of 4 tools are enabled.")).toBeTruthy();
  expect(screen.queryByText("Loading tools…", { ignore: ".visually-hidden" })).toBeNull();
  expect(screen.getByRole("status")).toBe(status);
  expect(status.textContent).toBe("Tools loaded.");
  expect(document.activeElement).toBe(document.body);
  const card = screen.getByRole("region", { name: "Configure tools" });
  expect(card.closest(".fade-in")).toBeNull();
  expect(card.classList.contains("fade-contents")).toBe(true);
  expect(screen.getByRole("link", { name: "mini is by fusi" })).toBeTruthy();
});

test("after a sign-in the tools card and credit wait for the greeting to finish playing", async () => {
  openedFrom("linear", { signIn: true });
  renderApp(linear());
  await screen.findByText("mcp.linear.app");
  expect(screen.queryByRole("region", { name: "Configure tools" })).toBeNull();
  expect(screen.queryByRole("link", { name: "mini is by fusi" })).toBeNull();
  await finishGreeting();
  expect(screen.getByRole("region", { name: "Configure tools" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "mini is by fusi" })).toBeTruthy();
});

test("the tools card shows soon after the greeting's length even when its animation never ends", async () => {
  useFakeClock();
  openedFrom("linear", { signIn: true });
  renderApp(linear());
  await untilShown(() => screen.getByText("mcp.linear.app"));
  await advance(1700);
  expect(screen.queryByRole("region", { name: "Configure tools" })).toBeNull();
  await advance(800);
  expect(screen.getByRole("region", { name: "Configure tools" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "mini is by fusi" })).toBeTruthy();
});

test("opened by mini config, the page has no fusi credit", async () => {
  renderApp(linear());
  await screen.findByRole("heading", { level: 1, name: "linear" });
  expect(screen.queryByRole("link", { name: "mini is by fusi" })).toBeNull();
});

test("Review opens the list for good, with section headings under the card's, and focus in the filter", async () => {
  openedFrom("linear", { signIn: true });
  const { user } = renderApp(linear());
  await finishGreeting();
  await user.click(await screen.findByRole("button", { name: "Review" }));
  const filter = screen.getByRole("searchbox", { name: "Filter tools" });
  await waitFor(() => expect(document.activeElement).toBe(filter));
  expect(screen.queryByRole("button", { name: "Review" })).toBeNull();
  expect(screen.getAllByRole("heading", { level: 3 }).map((h) => h.textContent?.split(/\d/)[0])).toEqual([
    "Read only",
    "Makes changes",
    "Destructive",
    "Not labelled",
  ]);
  expect(sessionStorage.getItem("mini-reviewing-linear")).toBe("1");
  await user.click(screen.getByRole("link", { name: "Destructive: 1 of 1 enabled" }));
  expect(screen.getByRole("button", { name: /^Destructive/ }).getAttribute("aria-expanded")).toBe("true");
});

test("/ on the folded card opens the list and focuses its filter", async () => {
  openedFrom("linear", { signIn: true });
  const { user } = renderApp(linear());
  await finishGreeting();
  await screen.findByRole("button", { name: "Review" });
  await user.keyboard("/");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("searchbox", { name: "Filter tools" })));
});

test("a server that fails after the sign-in gets the failed panel and its notice, never the greeting", async () => {
  openedFrom("linear", { signIn: true });
  renderApp({ name: "linear", state: "needs_login", permissions: { new_tools: "enabled", tools: {} }, tools: [] });
  expect(await screen.findByText("Login failed")).toBeTruthy();
  expect(screen.getByText("mini login linear")).toBeTruthy();
  expect(screen.queryByText("Connected")).toBeNull();
});

test("a server that can't start says why and what to fix, and keeps its header", async () => {
  renderApp({
    name: "broken",
    state: "connecting",
    command: "npx",
    command_problem: "not_on_path",
    config_file: "/x/broken.yaml",
    permissions: { new_tools: "enabled", tools: {} },
    tools: [],
  });
  expect(await screen.findByText("can't start")).toBeTruthy();
  const notice = screen.getByRole("status");
  expect([...notice.querySelectorAll("code")].map((c) => c.textContent)).toEqual(["npx", "command"]);
  expect(notice.textContent).not.toContain("`");
});

test("a server that needs a token links to how to add one, in a new tab so this page keeps watching for it", async () => {
  renderApp({ name: "github", state: "needs_token", permissions: { new_tools: "enabled", tools: {} }, tools: [] });
  const help = await screen.findByRole("link", { name: "See how to add a token" });
  expect(help.getAttribute("href")).toBe("https://mini.getfusi.com/docs/logins/#tokens-and-api-keys");
  expect(help.getAttribute("target")).toBe("_blank");
  expect(screen.queryByText(/mini login/)).toBeNull();
});

test("the greeting says the server is connected before its tools are in, and names the host only when there is one", () => {
  const tools = { shown: false, loading: false, onGreetingPlayed: () => {} };
  render(<SignedInPanel name="linear" server={null} tools={tools} />);
  expect(screen.getByText("linear is now connected to mini.")).toBeTruthy();
  expect(screen.queryByText(/\b0\b/)).toBeNull();
  render(<SignedInPanel name="stdio" server={readyServer("stdio", [])} tools={tools} />);
  expect(screen.getAllByRole("region")[1]?.textContent).toBe(
    "Connectedstdiostdio is now connected to mini.Go back to your terminal or agent. You can close this tab.",
  );
});

test("a status notice puts the command to run on a line of its own", () => {
  render(<StatusNotice server={{ ...linear(), state: "needs_login" }} />);
  expect(screen.getByText("mini login linear").closest("p")?.className).toBe("command");
  render(<ServerHeader server={{ ...linear(), state: "needs_login" }} />);
  expect(screen.getByText("needs login")).toBeTruthy();
});

test("the greeting's name is fitted again when the window resizes", async () => {
  openedFrom("linear", { signIn: true });
  renderApp(linear());
  const heading = await screen.findByRole("heading", { level: 1, name: "linear" });
  await waitFor(() => expect(heading.style.fontSize).toBe("72px"));
  heading.style.fontSize = "";
  await act(() => {
    window.dispatchEvent(new Event("resize"));
  });
  expect(heading.style.fontSize).toBe("72px");
});

test("a staged change survives a refresh that fails and a reconnect that lists no tools", async () => {
  const { api, user } = renderApp(linear());
  await user.click(await screen.findByRole("button", { name: /^Read only/ }));
  await user.click(toolSwitch("t0"));
  api.queue("/api/server", new TypeError("Failed to fetch"), { ...linear(), state: "connecting", tools: [] });
  await pollNow(api);
  await pollNow(api);
  expect(screen.getByText("Connecting to linear…")).toBeTruthy();
  await pollNow(api);
  expect(toolSwitch("t0").getAttribute("aria-checked")).toBe("true");
  expect(screen.getByText("Enable 1 tool")).toBeTruthy();
});

const CONFIGURE_LINEAR = "Help me configure linear in mini. Follow https://mini.getfusi.com/docs/configure-server.md";

test("the copy button puts the server's configure prompt on the clipboard, says so, then goes back", async () => {
  useFakeClock();
  renderApp(linear());
  let button!: HTMLElement;
  await untilShown(() => (button = screen.getByRole("button", { name: "Copy prompt" })));
  fireEvent.click(button);
  await untilShown(() => expect(button.textContent).toBe("Copied"));
  expect(await navigator.clipboard.readText()).toBe(CONFIGURE_LINEAR);
  expect(screen.getByText("Copied", { ignore: "button" }).getAttribute("aria-live")).toBe("polite");
  await advance(1999);
  expect(button.textContent).toBe("Copied");
  await advance(1);
  expect(button.textContent).toBe("Copy");
});

test("a refused copy leaves the prompt on the page and says how to copy it by hand", async () => {
  const { user } = renderApp(linear());
  const button = await screen.findByRole("button", { name: "Copy prompt" });
  vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new DOMException("denied", "NotAllowedError"));
  await user.click(button);
  expect((await screen.findByText(/select it, then copy it/)).getAttribute("aria-live")).toBe("polite");
  expect(screen.getByText(CONFIGURE_LINEAR)).toBeTruthy();
  expect(button.textContent).toBe("Copy");
});

test.each<[string, Partial<ServerView>]>([
  ["connecting", { state: "connecting" }],
  ["failed", { state: "failed" }],
  ["connected with a rejected login", { login_revoked: true }],
])("a server that's %s has no configure prompt", async (_, saved) => {
  renderApp(linear(saved));
  await screen.findByRole("heading", { level: 1, name: "linear" });
  expect(screen.queryByRole("button", { name: "Copy prompt" })).toBeNull();
});

test("after a sign-in the configure prompt comes with the tools, once the greeting has played", async () => {
  openedFrom("linear", { signIn: true });
  renderApp(linear());
  await screen.findByText("mcp.linear.app");
  expect(screen.queryByRole("button", { name: "Copy prompt" })).toBeNull();
  await finishGreeting();
  expect(screen.getByRole("button", { name: "Copy prompt" })).toBeTruthy();
});

test("a trimming-rules mistake shows until it's fixed, and its details stay open when the page refreshes", async () => {
  const config_problem = {
    only_trimming_rules: true,
    rule: "list_issues",
    detail: "projection list_issues: bad format",
  };
  const { api, user } = renderApp(linear({ config_problem }));
  expect(await screen.findByText("invalid config")).toBeTruthy();
  await user.click(screen.getByText("Show details"));
  api.queue("/api/server", linear({ config_problem: { ...config_problem, detail: "still wrong" } }));
  await pollNow(api);
  const detail = await screen.findByText(/still wrong/);
  expect(detail.closest("details")?.open).toBe(true);
  api.queue("/api/server", linear());
  await pollNow(api);
  expect(await screen.findByText("ready")).toBeTruthy();
  expect(screen.queryByText("Show details")).toBeNull();
});

test("a server that isn't connected shows its trimming-rules mistake under its own status", async () => {
  renderApp(linear({ state: "failed", config_problem: { only_trimming_rules: true, detail: "bad format" } }));
  expect(await screen.findByText("failed")).toBeTruthy();
  expect(screen.getByText(/^linear's trimming rules have a mistake/)).toBeTruthy();
});

test.each([
  { entry: "mini config", signIn: false },
  { entry: "sign-in", signIn: true },
])("from $entry, an unreadable file gets one red notice with its details already open", async ({ signIn }) => {
  openedFrom("linear", { signIn });
  const path = "/path/servers/linear.yaml";
  const detail = "session_mode must be shared or per_session";
  renderApp(linear({ state: "failed", unreadable: true, config_file: path, config_problem: { detail } }));
  await screen.findByText(signIn ? "Couldn't connect" : "failed");
  const notices = screen.getAllByRole("status");
  expect(notices.map((notice) => notice.textContent)).toEqual([
    "linear's settings file has a mistake, so linear isn't running. Fix linear.yaml. mini picks it up within seconds.",
  ]);
  const box = notices[0]?.closest(".notice");
  expect(box?.classList.contains("notice-failed")).toBe(true);
  const details = screen.getByText("Show details").closest("details");
  expect(details?.open).toBe(true);
  expect(details?.closest(".notice")).toBe(box);
  expect(details?.querySelector("pre")?.textContent).toBe(`${path}\n${detail}`);
});

test("after a sign-in, a mistake in the settings file shows above the tools card", async () => {
  openedFrom("linear", { signIn: true });
  renderApp(linear({ config_problem: { detail: "bad format", uses_previous: true } }));
  await finishGreeting();
  const problem = await screen.findByText(/^linear's settings file has a mistake/);
  const card = screen.getByRole("region", { name: "Configure tools" });
  expect(problem.compareDocumentPosition(card)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
});

test("a rejected login shows above a mistake in the settings file, since it's what stops agents' calls", async () => {
  renderApp(linear({ login_revoked: true, config_problem: { detail: "bad format", uses_previous: true } }));
  const login = await screen.findByText(/^linear needs a new login/);
  const problem = screen.getByText(/^linear's settings file has a mistake/);
  expect(login.compareDocumentPosition(problem)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
});

function useFakeClock(): void {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  onTestFinished(() => {
    vi.useRealTimers();
  });
}

async function advance(ms: number): Promise<void> {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

// Not vi.waitFor: it advances the fake clock before every check, which would blur the timings these tests pin down.
async function untilShown(check: () => unknown): Promise<void> {
  for (let tries = 0; tries < 50; tries++) {
    try {
      check();
      return;
    } catch {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
    }
  }
  check();
}
