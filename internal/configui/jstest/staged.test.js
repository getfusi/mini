import { test } from "node:test";
import assert from "node:assert/strict";
import { html } from "../assets/views.js";
import { AbsentNote, ApplyBar, DroppedNote, nameList, NewToolsSetting } from "../assets/staged.js";
import { NO_EDITS } from "../assets/hiding.js";
import { message } from "../assets/model.js";
import { renderTree } from "./render.js";

const server = { name: "linear", new_tools: "visible", listed: ["old_tool"], tools: [{ name: "a", hidden: false }] };
const hideA = { ...NO_EDITS, wanted: new Map([["a", true]]) };
const IDLE = { kind: "idle" };

function bar(props) {
  return renderTree(html`<${ApplyBar} server=${server} edits=${hideA} phase=${IDLE} drift=${null} ...${props} />`);
}

const button = (elements, label) => elements.find((e) => e.type === "button" && [e.props.children].flat().join("").trim() === label);

test("ApplyBar shows nothing without staged changes", () => {
  assert.deepEqual(bar({ edits: NO_EDITS }).elements, []);
});

test("ApplyBar lists the staged changes with Discard and Apply", () => {
  const { texts, elements } = bar({});
  assert.ok(texts.some((t) => t.trim() === "Disable 1 tool"));
  assert.equal(button(elements, "Apply").props.disabled, false);
  assert.ok(button(elements, "Discard"));
});

test("ApplyBar keeps both buttons focusable but inert while applying, and says so in its status", () => {
  const { elements } = bar({ phase: { kind: "applying" } });
  for (const label of ["Apply", "Discard"]) {
    assert.equal(button(elements, label).props["aria-disabled"], "true");
    assert.equal(button(elements, label).props.onClick, null);
  }
  assert.equal([elements.find((e) => e.props.class === "apply-status").props.children].flat().join("").trim(), "Applying…");
});

test("ApplyBar points focus at its status, which can take it, once the buttons go", () => {
  const { elements } = bar({ edits: NO_EDITS, phase: { kind: "saved" } });
  const status = elements.find((e) => e.props.class === "apply-status");
  assert.equal(elements[0].props["data-refocus"], status.props.id);
  assert.equal(status.props.tabindex, "-1");
});

test("DroppedNote names the tools whose staged change was dropped, politely", () => {
  assert.deepEqual(renderTree(html`<${DroppedNote} dropped=${[]} />`).elements, []);
  const { elements } = renderTree(html`<${DroppedNote} dropped=${["save_issue"]} />`);
  assert.equal(elements[0].props.role, "status");
  assert.equal([elements[0].props.children].flat().join(""), "save_issue is no longer offered, so its change was dropped.");
});

test("ApplyBar keeps the changes and shows why Apply failed", () => {
  const { texts, elements } = bar({ phase: { kind: "failed", message: message("mini won't rewrite linear.yaml") } });
  assert.ok(texts.includes("mini won't rewrite linear.yaml"));
  assert.equal(elements.find((e) => e.props.class === "apply-error").props.role, "alert");
  assert.ok(button(elements, "Apply"));
});

test("ApplyBar says the change is saved only once Apply succeeded and nothing is staged", () => {
  const { texts, elements } = bar({ edits: NO_EDITS, phase: { kind: "saved" } });
  assert.ok(texts.some((t) => t.trim() === "Saved. Agents see the change now."));
  assert.equal(elements[0].props.class, "apply-bar is-saved");
  assert.equal(bar({}).elements[0].props.class, "apply-bar");
});

test("ApplyBar holds Apply until a change made outside the page is reviewed", () => {
  const change = { newTools: null, listing: "visible", added: ["b"], removed: ["c"] };
  const before = bar({ drift: { change, reviewed: false } });
  assert.ok(before.texts.some((t) => t.startsWith("These settings changed outside this page.")));
  assert.equal(button(before.elements, "Apply").props.disabled, true);
  assert.ok(button(before.elements, "Review"));

  const after = bar({ drift: { change: { ...change, newTools: null, listing: "visible" }, reviewed: true } });
  assert.equal(button(after.elements, "Apply").props.disabled, false);
  assert.deepEqual(after.elements.filter((e) => e.type === "code").map((e) => e.props.children), ["b", "c"]);
});

test("ApplyBar's changes toggle counts the changed tools and flips the changes-only view", () => {
  const flips = [];
  const off = button(bar({ onChangesOnly: (on) => flips.push(on) }).elements, "Show 1 tool change");
  assert.equal(off.props["aria-pressed"], "false");
  off.props.onClick();
  const on = button(bar({ changesOnly: true, onChangesOnly: (v) => flips.push(v) }).elements, "Show all tools");
  assert.equal(on.props["aria-pressed"], "true");
  on.props.onClick();
  assert.deepEqual(flips, [true, false]);
});

const prose = (texts) => texts.join("").replace(/\s+/g, " ").trim();
const absent = (props) => renderTree(html`<${AbsentNote} server=${server} edits=${NO_EDITS} onRemove=${() => {}} ...${props} />`);

test("AbsentNote names the tools the server stopped offering and says they stay disabled", () => {
  const gone = { ...server, listed: ["old_tool", "older_tool"] };
  const { texts, elements } = absent({ server: gone });
  assert.equal(prose(texts.slice(0, -1)), "linear doesn't offer old_tool and older_tool right now. Your configuration still lists " +
    "them as disabled, so they'll stay disabled if linear adds them back.");
  assert.deepEqual(elements.filter((e) => e.type === "code").map((e) => e.props.children), ["old_tool", "older_tool"]);
  assert.ok(button(elements, "Remove from configuration"));
});

test("AbsentNote words one name in the singular, and an allow-list's names as enabled", () => {
  assert.ok(prose(absent({}).texts).includes("still lists it as disabled, so it'll stay disabled if linear adds it back."));
  const allowList = { ...server, new_tools: "hidden" };
  assert.ok(prose(absent({ server: allowList }).texts).includes("still lists it as enabled, so it'll be enabled if linear adds it back."));
});

test("AbsentNote stages removing every name, and can undo it", () => {
  let pressed = 0;
  button(absent({ onRemove: () => pressed++ }).elements, "Remove from configuration").props.onClick();
  assert.equal(pressed, 1);
  const staged = absent({ edits: { ...NO_EDITS, removed: new Set(["old_tool"]) } });
  assert.ok(staged.texts.includes("will be removed"));
  assert.ok(button(staged.elements, "Undo"));
  assert.equal(staged.elements[0].props.class, "notice absent is-staged");
});

test("AbsentNote hides while the tool filter matches none of its names, as the rows do", () => {
  assert.deepEqual(absent({ query: "issue" }).elements, []);
  assert.ok(button(absent({ query: " OLD " }).elements, "Remove from configuration"));
});

test("AbsentNote shows nothing when every saved name matches a tool, or while a mode switch is staged", () => {
  assert.deepEqual(absent({ server: { ...server, listed: ["A"] } }).elements, []);
  assert.deepEqual(absent({ edits: { ...NO_EDITS, newTools: "hidden" } }).elements, []);
});

test("nameList shows up to five names, and otherwise four and how many more", () => {
  const names = (n) => Array.from({ length: n }, (_, i) => `t${i}`);
  const words = (parts) => parts.map((p) => (typeof p === "string" ? p : p.code)).join("");
  assert.equal(words(nameList(names(1))), "t0");
  assert.equal(words(nameList(names(5))), "t0, t1, t2, t3 and t4");
  assert.equal(words(nameList(names(7))), "t0, t1, t2, t3 and 3 more");
});

const setting = (props) => renderTree(html`<${NewToolsSetting} server=${server} edits=${NO_EDITS} onFlip=${() => {}} ...${props} />`);

test("NewToolsSetting names the server, reads the saved mode, and explains what each state means", () => {
  const on = setting({});
  const about = (view) => prose([view.elements.find((e) => e.props.class === "new-tools-about").props.children].flat());
  assert.ok(prose(on.texts).startsWith("Automatically enable new tools when linear updates the tool list"));
  assert.equal(about(on), "MCP servers update their tools regularly. We recommend leaving this on so your agents get new tools.");
  assert.equal(on.elements.find((e) => e.props.role === "switch").props["aria-checked"], "true");
  const off = setting({ server: { ...server, new_tools: "hidden" } });
  assert.equal(about(off), "Tools linear adds later stay disabled until you enable them here. Tools enabled now stay enabled.");
  assert.equal(off.elements.find((e) => e.props.role === "switch").props["aria-checked"], "false");
  assert.equal(about(setting({ edits: { ...NO_EDITS, newTools: "hidden" } })), "Tools linear adds later stay disabled until you enable them here. Tools enabled now stay enabled.",
    "a staged switch shows the text for the state it will have");
});

test("NewToolsSetting shows a staged switch as staged, and its switch calls onFlip", () => {
  let flipped = 0;
  const { texts, elements } = setting({ edits: { ...NO_EDITS, newTools: "hidden" }, onFlip: () => flipped++ });
  assert.ok(texts.includes("will be disabled"));
  assert.equal(elements[0].props.class, "new-tools card is-staged");
  const toggle = elements.find((e) => e.props.role === "switch");
  assert.equal(toggle.props["aria-checked"], "false");
  toggle.props.onClick();
  assert.equal(flipped, 1);
});

test("ApplyBar counts in Show N tool changes only the tool rows it can show, not a staged removal or switch", () => {
  const edits = { ...hideA, removed: new Set(["old_tool"]), newTools: "hidden" };
  const removal = { ...hideA, removed: new Set(["old_tool"]) };
  const { texts, elements } = bar({ edits: removal });
  assert.ok(texts.some((t) => t.trim() === "Disable 1 tool, remove 1 tool linear no longer offers from your configuration"));
  assert.ok(button(elements, "Show 1 tool change"));
  assert.ok(bar({ edits }).texts.some((t) => t.trim() === "Turn off automatic enabling of new tools (tools enabled now stay enabled), disable 1 tool"));
  assert.equal(button(bar({ edits: { ...NO_EDITS, removed: new Set(["old_tool"]) } }).elements, "Show 1 tool change"), undefined);
});
