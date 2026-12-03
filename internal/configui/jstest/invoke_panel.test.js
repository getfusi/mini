import { test } from "node:test";
import assert from "node:assert/strict";
import { h } from "../assets/vendor/preact.js";
import { cancelOnEscape, Confirm, InvokePanel, openIfCalled } from "../assets/invoke_views.js";
import { PANEL_LEAVES, renderTree } from "./render.js";

function panelStore(overrides = {}) {
  let run;
  const runs = () => [run ?? { form: { inputs: {}, extra: {}, json: null, errors: {} }, step: { phase: "idle" } }, (change) => {
    run = change(runs()[0]);
  }];
  const tool = { name: "delete_issue", annotations: {}, inputSchema: { properties: { id: { type: "string" } }, required: ["id"] }, ...overrides };
  const render = () => renderTree(h(InvokePanel, { server: "linear", tool, idPrefix: "p", runs }), PANEL_LEAVES);
  const click = (label) => render().elements.find((e) => e.type === "button" && [e.props.children].flat().join("").startsWith(label)).props.onClick();
  return { render, click };
}

test("Run with a required argument left out names it and asks for no confirmation", () => {
  const panel = panelStore();
  panel.click("Run");
  const { texts, elements } = panel.render();
  assert.ok(texts.includes("id is required."));
  assert.equal(elements.filter((e) => e.type === Confirm).length, 0);
});

test("Typing in a field clears its error", () => {
  const panel = panelStore();
  panel.click("Run");
  panel.render().elements.find((e) => e.type === "input").props.onInput({ currentTarget: { value: "I" } });
  assert.ok(!panel.render().texts.includes("id is required."));
});

test("While the confirmation is up the form is locked, and Cancel unlocks it", () => {
  const panel = panelStore();
  const id = () => panel.render().elements.find((e) => e.type === "input");
  id().props.onInput({ currentTarget: { value: "ISS-1" } });
  panel.click("Run");
  const fieldset = () => panel.render().elements.find((e) => e.type === "fieldset");
  assert.equal(fieldset().props.disabled, true);
  const confirm = panel.render().elements.find((e) => e.type === Confirm);
  assert.deepEqual(confirm.props.args, { id: "ISS-1" });
  confirm.props.onCancel();
  assert.equal(fieldset().props.disabled, false);
});

test("A field's error marks the field invalid and describes it", () => {
  const panel = panelStore();
  panel.click("Run");
  const { elements } = panel.render();
  const input = elements.find((e) => e.type === "input");
  const error = elements.find((e) => e.props.class === "field-error");
  assert.equal(input.props["aria-invalid"], "true");
  assert.equal(input.props["aria-describedby"], error.props.id);
});

test("Run stays in place while a call runs, inert, beside Cancel", () => {
  const panel = panelStore();
  panel.render().elements.find((e) => e.type === "input").props.onInput({ currentTarget: { value: "I" } });
  panel.click("Run");
  panel.render().elements.find((e) => e.type === Confirm).props.onRun();
  const { elements } = panel.render();
  const run = elements.find((e) => e.props.id === "p-run");
  assert.equal(run.props["aria-disabled"], "true");
  assert.equal(run.props.onClick, null);
  assert.ok(elements.some((e) => e.type === "button" && [e.props.children].flat().join("") === "Cancel"));
});

test("Escape in the confirmation cancels it without reaching the list", () => {
  let cancelled = 0;
  let stopped = 0;
  const onKeyDown = cancelOnEscape(() => cancelled++);
  onKeyDown({ key: "Escape", stopPropagation: () => stopped++ });
  onKeyDown({ key: "Enter", stopPropagation: () => stopped++ });
  assert.deepEqual([cancelled, stopped], [1, 1]);
});

test("The form leaves out mini's reserved __mini argument", () => {
  const inputSchema = { properties: { q: { type: "string" }, __mini: { type: "object" } } };
  const { elements } = panelStore({ inputSchema }).render();
  assert.deepEqual(elements.filter((e) => e.type === "label").map((e) => e.props.for), ["p-arg-q"]);
});

test("A tool disabled for agents says Run calls it as you, and titles mini's projection as what an agent would get", () => {
  const panel = panelStore({ hidden: true, annotations: { readOnlyHint: true }, inputSchema: {} });
  assert.ok(panel.render().texts.includes("Disabled for agents: this runs as you."));
  const result = {
    agent: { content: [{ type: "text", text: "trimmed for agents" }] },
    raw: { content: [{ type: "text", text: "the server's whole reply" }] },
    raw_tokens: 9, agent_tokens: 3,
  };
  const done = { form: { inputs: {}, extra: {}, json: null, errors: {} }, step: { phase: "done", result } };
  const { elements } = renderTree(h(InvokePanel, { server: "linear", tool: { name: "a", hidden: true, annotations: {}, inputSchema: {} }, idPrefix: "p", runs: () => [done, () => {}] }), PANEL_LEAVES);
  const heading = elements.findIndex((e) => e.type === "h4");
  assert.equal(elements[heading]?.props.children, "What an agent would get if enabled");
  const firstPart = elements.slice(heading).find((e) => e.type === "pre");
  assert.equal(firstPart?.props.children, "trimmed for agents", "the heading must sit over the agent's projection, not the server's reply");
});

test("A Try it fold opens itself only when it mounts on a call, so a fold closed after a run stays closed", () => {
  const done = { form: { inputs: {}, extra: {}, json: null, errors: {} }, step: { phase: "done", result: { agent: {}, raw: {}, raw_tokens: 1, agent_tokens: 1 } } };
  const fold = () => renderTree(h(InvokePanel, { server: "linear", tool: { name: "a", annotations: {}, inputSchema: {} }, idPrefix: "p", runs: () => [done, () => {}] }), PANEL_LEAVES)
    .elements.find((e) => e.type === "details" && e.props.class === "invoke");
  const [first, again] = [fold(), fold()];
  assert.equal(first.ref, openIfCalled);
  assert.equal(again.ref, first.ref, "the same ref on every render, so Preact doesn't apply it again");
  const el = { dataset: { called: first.props["data-called"] }, open: false };
  openIfCalled(el);
  assert.equal(el.open, true, "mounting on a finished call opens the fold");
  const idle = { dataset: { called: "false" }, open: false };
  openIfCalled(idle);
  assert.equal(idle.open, false);
  openIfCalled(null);
});
