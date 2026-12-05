import { act, render, screen, waitFor, within } from "@testing-library/preact";
import { expect, test } from "vitest";
import type { ServerView } from "../api/types.ts";
import { readyServer } from "../testing/fake_api.ts";
import { openedFrom, pollNow, renderApp, toolSwitch } from "../testing/page.tsx";
import { ServerHeader, StatusNotice } from "./server_status.tsx";
import { SignedInPanel } from "./sign_in.tsx";

const HINTS = [{ readOnlyHint: true }, { readOnlyHint: false }, { destructiveHint: true }, undefined];
const linear = (saved: Partial<ServerView> = {}) =>
  readyServer(
    "linear",
    HINTS.map((annotations, i) => ({ name: `t${i}`, hidden: i === 0, annotations })),
    { host: "mcp.linear.app", listed: ["t0", "gone"], ...saved },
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

test("after a sign-in the page ends with a quiet fusi credit under the tools card", async () => {
  openedFrom("linear", { signIn: true });
  renderApp(linear());
  const card = await screen.findByRole("region", { name: "Configure tools" });
  const credit = screen.getByRole("link", { name: "mini is by fusi" });
  expect(credit.getAttribute("href")).toBe("https://getfusi.com");
  expect(credit.querySelector("img")?.getAttribute("src")).toBe("theme/fusi-icon.webp");
  expect(card.compareDocumentPosition(credit) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

test("after a sign-in the fusi credit waits for the tools, so it never shows under the loading greeting", async () => {
  openedFrom("linear", { signIn: true });
  const { api } = renderApp({ ...linear(), state: "logging_in", tools: [] });
  expect(await screen.findByText("Loading tools…")).toBeTruthy();
  expect(screen.queryByRole("link", { name: "mini is by fusi" })).toBeNull();
  api.queue("/api/server", linear());
  await pollNow(api);
  expect(await screen.findByRole("link", { name: "mini is by fusi" })).toBeTruthy();
});

test("opened by mini config, the page has no fusi credit", async () => {
  renderApp(linear());
  await screen.findByRole("heading", { level: 1, name: "linear" });
  expect(screen.queryByRole("link", { name: "mini is by fusi" })).toBeNull();
});

test("Review opens the list for good, with section headings under the card's, and focus in the filter", async () => {
  openedFrom("linear", { signIn: true });
  const { user } = renderApp(linear());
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
  await screen.findByRole("button", { name: "Review" });
  await user.keyboard("/");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("searchbox", { name: "Filter tools" })));
});

test("a server that fails after the sign-in gets the failed panel and its notice, never the greeting", async () => {
  openedFrom("linear", { signIn: true });
  renderApp({ name: "linear", state: "needs_auth", new_tools: "visible", listed: [], tools: [] });
  expect(await screen.findByText("Sign-in failed")).toBeTruthy();
  expect(screen.getByText("mini auth linear")).toBeTruthy();
  expect(screen.queryByText("Connected")).toBeNull();
});

test("a server that can't start says why and what to fix, and keeps its header", async () => {
  renderApp({
    name: "broken",
    state: "connecting",
    command: "npx",
    command_problem: "not_on_path",
    config_file: "/x/broken.yaml",
    new_tools: "visible",
    listed: [],
    tools: [],
  });
  expect(await screen.findByText("can't start")).toBeTruthy();
  const notice = screen.getByRole("status");
  expect([...notice.querySelectorAll("code")].map((c) => c.textContent)).toEqual(["npx", "command"]);
  expect(notice.textContent).not.toContain("`");
});

test("the greeting waits for the tools, never counting zero, and names the host only when there is one", () => {
  render(<SignedInPanel name="linear" server={null} />);
  expect(screen.getByText("Loading tools…")).toBeTruthy();
  expect(screen.queryByText(/\b0\b/)).toBeNull();
  render(<SignedInPanel name="stdio" server={readyServer("stdio", [])} />);
  expect(screen.getAllByRole("region")[1]?.textContent).toBe(
    "Connectedstdiostdio is now connected to mini.Go back to your terminal or agent. You can close this tab.",
  );
});

test("a status notice puts the command to run on a line of its own", () => {
  render(<StatusNotice server={{ ...linear(), state: "needs_auth" }} />);
  expect(screen.getByText("mini auth linear").closest("p")?.className).toBe("command");
  render(<ServerHeader server={{ ...linear(), state: "needs_auth" }} />);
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
