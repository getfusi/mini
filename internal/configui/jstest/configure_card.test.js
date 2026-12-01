import { test } from "node:test";
import assert from "node:assert/strict";
import { html } from "../assets/views.js";
import { ConfigureCard, configureLayout, toolCounts, toolSummary } from "../assets/configure_card.js";
import { renderTree } from "./render.js";

const HINTS = {
  read: { readOnlyHint: true },
  write: { readOnlyHint: false, destructiveHint: false },
  destructive: { readOnlyHint: false, destructiveHint: true },
  unlabelled: undefined,
};
const linear = (kinds, hidden = 0) => ({
  name: "linear",
  state: "ready",
  listed: [],
  tools: kinds.map((kind, i) => ({ name: `t${i}`, hidden: i < hidden, annotations: HINTS[kind] })),
});
const MIX = ["read", "read", "read", "read", "write", "write", "write", "destructive", "destructive", "unlabelled", "unlabelled"];

function card(server, open, onReview = () => {}) {
  const { texts, elements } = renderTree(html`<${ConfigureCard} server=${server} open=${open} onReview=${onReview} onExpand=${() => {}}><p>list</p><//>`);
  const lines = texts.map((t) => t.trim()).filter(Boolean);
  return { lines, button: elements.find((e) => e.type === "button"), links: elements.filter((e) => e.type === "a"), elements };
}

test("After a sign-in the tool list starts folded in the card; mini config, with nothing to greet, shows the plain page", () => {
  assert.equal(configureLayout({ greeted: true, reviewing: false }), "folded");
  assert.equal(configureLayout({ greeted: true, reviewing: true }), "open");
  assert.equal(configureLayout({ greeted: false, reviewing: false }), "page");
  assert.equal(configureLayout({ greeted: false, reviewing: true }), "page");
});

test("Folded, the card shows the summary, how many of each kind are enabled and a Review button, but not the list", () => {
  const { lines, button, links } = card(linear(MIX, 5), false);
  assert.deepEqual(lines, [
    "Configure tools", "Optional", "Review", "6 of 11 tools are enabled.",
    "Read only: 0 of 4 enabled", "Makes changes: 2 of 3 enabled", "Destructive: 2 of 2 enabled", "Not labelled: 2 of 2 enabled",
  ]);
  assert.equal(button.props["aria-expanded"], undefined, "a one-way reveal has no expanded state");
  assert.deepEqual(links, [], "counts only link to sections once the list is open");
});

test("Review opens the list for good: the list and how Apply works appear, the button goes, and each count links to its section", () => {
  let reviewed = 0;
  card(linear(MIX), false, () => reviewed++).button.props.onClick();
  assert.equal(reviewed, 1);
  const { lines, button, links } = card(linear(MIX), true);
  assert.equal(button, undefined, "no control to fold the list again");
  assert.ok(lines.includes("Nothing changes until you click Apply. Labels come from the server and are hints."));
  assert.ok(lines.includes("list"));
  assert.deepEqual(links.map((a) => a.props.href), ["#section-linear-read", "#section-linear-write", "#section-linear-destructive", "#section-linear-unlabelled"]);
});

test("A kind count opens its folded section as it jumps there", () => {
  const opened = [];
  const { elements } = renderTree(html`<${ConfigureCard} server=${linear(MIX)} open=${true} onReview=${() => {}}
    onExpand=${(kind) => opened.push(kind)}><p>list</p><//>`);
  elements.filter((e) => e.type === "a").find((a) => a.props.href === "#section-linear-write").props.onClick();
  assert.deepEqual(opened, ["write"]);
});

test("Review hands focus to the filter it reveals", () => {
  assert.equal(card(linear(MIX), false).button.props["data-refocus"], "tool-filter-linear");
});

test("The summary says how many tools are enabled", () => {
  assert.equal(toolSummary(linear(MIX)), "All 11 tools are enabled.");
  assert.equal(toolSummary(linear(MIX, 2)), "9 of 11 tools are enabled.");
  assert.equal(toolSummary(linear(["read"])), "The 1 tool is enabled.");
  assert.equal(toolSummary(linear(["read", "read"], 1)), "1 of 2 tools is enabled.");
  assert.equal(toolSummary(linear([])), "linear offers no tools.");
});

test("One helper counts the tools on and of each kind", () => {
  assert.deepEqual(toolCounts(linear(MIX, 2)), {
    total: 11, on: 9,
    byKind: { read: { total: 4, on: 2 }, write: { total: 3, on: 3 }, destructive: { total: 2, on: 2 }, unlabelled: { total: 2, on: 2 } },
  });
});

test("A server with no tools has nothing to review or count", () => {
  const { button, lines } = card(linear([]), false);
  assert.equal(button, undefined);
  assert.deepEqual(lines, ["Configure tools", "Optional", "linear offers no tools."]);
});

test("Folded, the card says how many listed tools the server doesn't offer, and what happens if they come back", () => {
  const withAbsent = (listed, newTools = "visible") => ({ ...linear(["read"]), new_tools: newTools, listed });
  const absentLine = (server) => card(server, false).lines.find((line) => line.includes("offered by"));
  assert.equal(absentLine(withAbsent(["gone", "old", "older"])),
    "3 disabled tools aren't offered by linear right now. They'll stay disabled if they come back.");
  assert.equal(absentLine(withAbsent(["gone"])),
    "1 disabled tool isn't offered by linear right now. It'll stay disabled if it comes back.");
  assert.equal(absentLine(withAbsent(["t0", "gone", "old"], "hidden")),
    "2 enabled tools aren't offered by linear right now. They'll be enabled if they come back.");
  assert.equal(absentLine(withAbsent(["T0"])), undefined, "a listed name the server offers, in any case, isn't absent");
  assert.equal(card(withAbsent(["gone"]), true).lines.find((line) => line.includes("offered by")), undefined,
    "open, the note under the list says it");
});
