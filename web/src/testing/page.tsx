import { act, render, screen, waitFor, within } from "@testing-library/preact";
import { expect, vi } from "vitest";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import type { ServerView } from "../api/types.ts";
import { App } from "../app.tsx";
import { fakeAPI, type FakeAPI } from "./fake_api.ts";

export interface Page {
  readonly api: FakeAPI;
  readonly user: UserEvent;
}

// Opens the page from a link to server, unless the test set its own; await what the test needs next.
export function renderApp(server: ServerView): Page {
  return renderAppWith(() => {}, server);
}

export function renderAppWith(prepare: (api: FakeAPI) => void, server: ServerView): Page {
  if (!location.hash) openedFrom(server.name);
  const api = fakeAPI(server);
  prepare(api);
  const user = userEvent.setup();
  render(<App />);
  return { api, user };
}

export function openedFrom(server: string, { signIn = false } = {}): void {
  history.replaceState(null, "", `/#t=entry&s=${server}${signIn ? "&login=1" : ""}`);
}

export async function openUnfoldedList(server: ServerView): Promise<Page> {
  const page = renderApp(server);
  await screen.findAllByRole("searchbox", { name: "Filter tools" });
  for (const toggle of screen.queryAllByRole("button", { expanded: false }).filter(isSectionToggle)) {
    await page.user.click(toggle);
  }
  return page;
}

function isSectionToggle(button: HTMLElement): boolean {
  return button.classList.contains("section-toggle");
}

// Ends the greeting's animation, which the tools under it wait for.
export async function finishGreeting(how: "animationend" | "animationcancel" = "animationend"): Promise<void> {
  const rule = await waitFor(() => document.querySelector(".sign-in-rule") ?? fail("no greeting"));
  await act(() => {
    rule.dispatchEvent(new Event(how, { bubbles: true }));
  });
}

// happy-dom's device has no preference; this one asks for reduced motion.
export function preferReducedMotion(): void {
  const matchMedia = window.matchMedia.bind(window);
  vi.spyOn(window, "matchMedia").mockImplementation((query) =>
    matchMedia(query.replace("prefers-reduced-motion: no-preference", "prefers-reduced-motion: reduce")),
  );
}

// Waits until the poll's reply is handled.
export async function pollNow(api: FakeAPI): Promise<void> {
  const polls = (): number => api.paths().filter((p) => p === "/api/server").length;
  const before = polls();
  await act(() => {
    // The page polls when its window regains focus.
    window.dispatchEvent(new Event("focus"));
  });
  await waitFor(() => expect(polls()).toBeGreaterThan(before));
  await act(() => new Promise((resolve) => setTimeout(resolve)));
}

export function row(name: string): HTMLElement {
  const item = screen.getAllByRole("listitem").find((li) => li.dataset["tool"] === name);
  if (!item) throw new Error(`no row for ${name}`);
  return item;
}

export function rowButton(name: string): HTMLElement {
  return within(row(name)).getAllByRole("button")[0] ?? fail(`no button in ${name}'s row`);
}

export function toolSwitch(name: string): HTMLElement {
  return screen.getByRole("switch", { name: `Enable ${name}` });
}

export function fail(message: string): never {
  throw new Error(message);
}
