import { screen, within } from "@testing-library/preact";
import { expect, test } from "vitest";
import { readyServer } from "../testing/fake_api.ts";
import { openUnfoldedList, row, rowButton, toolSwitch } from "../testing/page.tsx";

const hostile = '<img src=x onerror="alert(1)">';

test("upstream names, titles, descriptions and argument text render as text, never as HTML", async () => {
  const inputSchema = { properties: { q: { type: "string", description: hostile, enum: [hostile] } } };
  const { user } = await openUnfoldedList(
    readyServer("linear", [{ name: hostile, title: `${hostile} title`, description: hostile, inputSchema }]),
  );
  await user.click(rowButton(hostile));
  expect(screen.getByText(`${hostile} title`)).toBeTruthy();
  expect(within(row(hostile)).getAllByText(hostile).length).toBeGreaterThanOrEqual(3);
  expect(document.querySelector("img[src=x]")).toBeNull();
});

test("each tool's switch is on while enabled and off while disabled", async () => {
  await openUnfoldedList(readyServer("linear", [{ name: "a", hidden: true }, { name: "b" }]));
  expect(toolSwitch("a").getAttribute("aria-checked")).toBe("false");
  expect(toolSwitch("a").textContent).toBe("Disabled");
  expect(toolSwitch("b").getAttribute("aria-checked")).toBe("true");
  expect(toolSwitch("b").textContent).toBe("Enabled");
});

test("the filter shows matching tools, names and titles first, marks the match, and counts what it shows", async () => {
  const { user } = await openUnfoldedList(
    readyServer("linear", [
      { name: "get_team", description: "Finds the issue's team." },
      { name: "list_issues", title: "List issues", description: "Lists `issue` rows." },
      { name: "save_issue", hidden: true },
      { name: "get_user" },
    ]),
  );
  await user.type(screen.getByRole("searchbox", { name: "Filter tools" }), "ISSUE");
  const rows = screen.getAllByRole("listitem").map((li) => li.dataset["tool"]);
  expect(rows).toEqual(["list_issues", "save_issue", "get_team"]);
  expect(screen.getByText("3 of 4 tools · 1 disabled")).toBeTruthy();
  expect(within(row("list_issues")).getAllByText("issue", { selector: "mark" }).length).toBe(3);
});

test("a filter that matches nothing says so", async () => {
  const { user } = await openUnfoldedList(readyServer("linear", [{ name: "a" }]));
  await user.type(screen.getByRole("searchbox", { name: "Filter tools" }), "zzz");
  expect(screen.queryAllByRole("listitem")).toEqual([]);
  expect(screen.getByText("No tools match “zzz”.")).toBeTruthy();
});

test("a row opens to its details, which say what the tool is and drop the preview", async () => {
  const { user } = await openUnfoldedList(
    readyServer("linear", [{ name: "a", description: "Does **one** thing.", annotations: { readOnlyHint: true } }]),
  );
  expect(within(row("a")).getByText("Does one thing.")).toBeTruthy();
  await user.click(rowButton("a"));
  expect(rowButton("a").getAttribute("aria-expanded")).toBe("true");
  const details = document.getElementById(rowButton("a").getAttribute("aria-controls") ?? "");
  expect(details?.textContent).toContain("Does **one** thing.");
  expect(within(row("a")).queryByText("Does one thing.", { selector: ".tool-preview *" })).toBeNull();
  await user.click(within(row("a")).getByText("Annotations"));
  expect(within(row("a")).getByText('{ "readOnlyHint": true }', { normalizer: squash })).toBeTruthy();
  await user.click(rowButton("a"));
  expect(rowButton("a").getAttribute("aria-expanded")).toBe("false");
});

test("an open tool says None when the server sent no annotations, and shows the output schema only when there is one", async () => {
  const { user } = await openUnfoldedList(
    readyServer("linear", [{ name: "a" }, { name: "b", outputSchema: { properties: { id: { type: "string" } } } }]),
  );
  await user.click(rowButton("a"));
  await user.click(rowButton("b"));
  expect(within(row("a")).getByText("None")).toBeTruthy();
  expect(within(row("a")).queryByRole("heading", { name: "Output" })).toBeNull();
  expect(within(row("b")).getByRole("heading", { name: "Output", level: 3 })).toBeTruthy();
});

const mixed = readyServer("neon", [
  { name: "get_a", annotations: { readOnlyHint: true } },
  { name: "drop_a", annotations: { readOnlyHint: false, destructiveHint: true } },
  { name: "add_comment", annotations: { readOnlyHint: false } },
  { name: "drop_b", hidden: true, annotations: { destructiveHint: true }, description: "Drops b." },
  { name: "search", annotations: { title: "Search", openWorldHint: true } },
]);

function section(heading: string): HTMLElement {
  const toggle = screen.getByRole("button", { name: new RegExp(`^${heading}`) });
  return toggle.closest("section") ?? document.body;
}

test("tools are grouped into sections by kind, each with what it means and how many are enabled", async () => {
  await openUnfoldedList(mixed);
  const headings = screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent);
  expect(headings).toEqual([
    "Read only1 of 1 enabled",
    "Makes changes1 of 1 enabled",
    "Destructive1 of 2 enabled",
    "Not labelled1 of 1 enabled",
  ]);
  const toggle = screen.getByRole("button", { name: /^Destructive/ });
  expect(toggle.getAttribute("aria-describedby")).toBe(screen.getByText("Can delete or overwrite things.").id);
  expect(
    within(section("Destructive"))
      .getAllByRole("listitem")
      .map((li) => li.dataset["tool"]),
  ).toEqual(["drop_a", "drop_b"]);
});

test("sections start folded with their counts; a toggle opens one, and a filter shows matching sections open", async () => {
  const { user } = await openUnfoldedList(mixed);
  const toggle = screen.getByRole("button", { name: /^Destructive/ });
  await user.click(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  expect(within(section("Destructive")).queryAllByRole("listitem")).toEqual([]);
  expect(toggle.textContent).toContain("1 of 2 enabled");
  await user.type(screen.getByRole("searchbox", { name: "Filter tools" }), "drop");
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(toggle.getAttribute("aria-disabled")).toBe("true");
  expect(within(section("Destructive")).getAllByRole("listitem")).toHaveLength(2);
});

test("a section's bulk buttons stage its shown tools, and stay put but inert with nothing to change", async () => {
  const { user } = await openUnfoldedList(mixed);
  await user.click(screen.getByRole("button", { name: "Enable all in Destructive" }));
  expect(toolSwitch("drop_b").getAttribute("aria-checked")).toBe("true");
  await user.click(screen.getByRole("button", { name: "Disable all in Destructive" }));
  expect([toolSwitch("drop_a"), toolSwitch("drop_b")].map((s) => s.getAttribute("aria-checked"))).toEqual([
    "false",
    "false",
  ]);
  await user.type(screen.getByRole("searchbox", { name: "Filter tools" }), "drop_a");
  const disable = screen.getByRole("button", { name: "Disable shown in Destructive" });
  expect(disable.getAttribute("aria-disabled")).toBe("true");
  await user.click(screen.getByRole("button", { name: "Enable 1 shown in Destructive" }));
  expect(toolSwitch("drop_a").getAttribute("aria-checked")).toBe("true");
  await user.clear(screen.getByRole("searchbox", { name: "Filter tools" }));
  expect(toolSwitch("drop_b").getAttribute("aria-checked")).toBe("false");
});

test("a row leads with the tool's title without the server's prefix, names the tool under it, and previews the description", async () => {
  await openUnfoldedList(
    readyServer("neon", [
      { name: "run_sql", title: "Neon: Run SQL", description: "Runs **one** statement.\n\nReturns rows." },
      { name: "get_x", annotations: { title: "Get X" } },
      { name: "plain", title: "plain" },
    ]),
  );
  expect(rowButton("run_sql").textContent).toBe("Run SQLrun_sqlRuns one statement. Returns rows.");
  expect(rowButton("get_x").textContent).toBe("Get Xget_x");
  expect(rowButton("plain").textContent).toBe("plain");
});

test("only a Deprecated badge shows on a row, with the server's sentence as its tip, unless the title says so", async () => {
  await openUnfoldedList(
    readyServer("linear", [
      { name: "create_label", description: "Deprecated: use save_label. Creates a label." },
      { name: "old", title: "Old thing (deprecated)", description: "Deprecated: use new." },
      { name: "get_a", annotations: { readOnlyHint: true } },
    ]),
  );
  const badge = within(row("create_label")).getByText("Deprecated", { selector: ".chip" });
  expect(badge.textContent).toBe("DeprecatedFrom the tool's description: Deprecated: use save_label.");
  expect(within(row("old")).queryByText("Deprecated", { selector: ".chip" })).toBeNull();
  expect(rowButton("create_label").getAttribute("aria-describedby")).not.toContain("tooltip");
});

test("a flipped tool says what Apply will do, and its switch shows the state it will have", async () => {
  const { user } = await openUnfoldedList(readyServer("linear", [{ name: "a" }]));
  await user.click(toolSwitch("a"));
  expect(within(row("a")).getByText("will be disabled")).toBeTruthy();
  expect(toolSwitch("a").getAttribute("aria-checked")).toBe("false");
  await user.click(toolSwitch("a"));
  expect(within(row("a")).queryByText("will be disabled")).toBeNull();
});

test("Enter on a switch is kept from flipping it; Space flips it", async () => {
  const { user } = await openUnfoldedList(readyServer("linear", [{ name: "a" }]));
  toolSwitch("a").focus();
  await user.keyboard("{Enter}");
  expect(toolSwitch("a").getAttribute("aria-checked")).toBe("true");
  await user.keyboard(" ");
  expect(toolSwitch("a").getAttribute("aria-checked")).toBe("false");
});

test("the changes-only view lists only staged tools, and a folded section counts its pending ones", async () => {
  const { user } = await openUnfoldedList(mixed);
  await user.click(toolSwitch("drop_b"));
  await user.click(toolSwitch("get_a"));
  await user.click(screen.getByRole("button", { name: "Show 2 tool changes" }));
  expect(screen.getAllByRole("listitem").map((li) => li.dataset["tool"])).toEqual(["get_a", "drop_b"]);
  await user.click(screen.getByRole("button", { name: "Show all tools" }));
  await user.click(screen.getByRole("button", { name: /^Destructive/ }));
  expect(screen.getByRole("button", { name: /^Destructive/ }).textContent).toContain("2 of 2 enabled · 1 pending");
});

function squash(text: string): string {
  return text.replace(/\s+/g, " ").trim();
}
