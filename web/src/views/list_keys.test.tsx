import { screen, waitFor, within } from "@testing-library/preact";
import { expect, test } from "vitest";
import { readyServer } from "../testing/fake_api.ts";
import { openUnfoldedList, row, rowButton, toolSwitch } from "../testing/page.tsx";

const three = readyServer("linear", [
  { name: "a" },
  { name: "b" },
  { name: "c", inputSchema: { properties: { q: { type: "string" } } } },
]);

test("the list is one Tab stop, at the row last focused", async () => {
  const { user } = await openUnfoldedList(three);
  const stops = (): string[] => ["a", "b", "c"].filter((n) => rowButton(n).tabIndex === 0);
  expect(stops()).toEqual(["a"]);
  expect(toolSwitch("a").tabIndex).toBe(0);
  expect(rowButton("a").getAttribute("aria-describedby")).toBe(screen.getByText(/Up and down arrows/).id);
  await user.click(rowButton("b"));
  expect(stops()).toEqual(["b"]);
  expect(toolSwitch("a").tabIndex).toBe(-1);
});

test("arrows, Home and End move between rows, keeping to the same control", async () => {
  const { user } = await openUnfoldedList(three);
  rowButton("a").focus();
  await user.keyboard("{ArrowDown}");
  expect(document.activeElement).toBe(rowButton("b"));
  await user.keyboard("{End}");
  expect(document.activeElement).toBe(rowButton("c"));
  await user.keyboard("{ArrowDown}");
  expect(document.activeElement).toBe(rowButton("c"));
  await user.keyboard("{Home}");
  expect(document.activeElement).toBe(rowButton("a"));
  toolSwitch("b").focus();
  await user.keyboard("{ArrowUp}");
  expect(document.activeElement).toBe(toolSwitch("a"));
});

test("Escape in a Try it field keeps the row open; elsewhere in the row it closes it and focuses its button", async () => {
  const { user } = await openUnfoldedList(three);
  await user.click(rowButton("c"));
  await user.click(within(row("c")).getByText("Try it"));
  const q = within(row("c")).getByRole("textbox", { name: /q/ });
  await user.type(q, "half typed");
  await user.keyboard("{Escape}");
  expect(rowButton("c").getAttribute("aria-expanded")).toBe("true");
  expect(document.activeElement).toBe(q);
  expect(q).toHaveProperty("value", "half typed");
  within(row("c")).getByRole("button", { name: /^Run/ }).focus();
  await user.keyboard("{Escape}");
  expect(rowButton("c").getAttribute("aria-expanded")).toBe("false");
  expect(document.activeElement).toBe(rowButton("c"));
});

test("/ moves focus to the filter, but types a slash in a field", async () => {
  const { user } = await openUnfoldedList(three);
  const filter = screen.getByRole("searchbox", { name: "Filter tools" });
  rowButton("a").focus();
  await user.keyboard("/");
  expect(document.activeElement).toBe(filter);
  await user.keyboard("a/b");
  expect(filter).toHaveProperty("value", "a/b");
});

test("when a focused control goes away with nowhere to point, focus moves to the list's Tab stop", async () => {
  const { user } = await openUnfoldedList(three);
  await user.click(toolSwitch("b"));
  const discard = screen.getByRole("button", { name: "Discard" });
  await user.click(discard);
  expect(screen.queryByRole("button", { name: "Discard" })).toBeNull();
  await waitFor(() => expect(document.activeElement).toBe(rowButton("b")));
});
