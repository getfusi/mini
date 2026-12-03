import { test } from "node:test";
import assert from "node:assert/strict";
import { html, ServerHeader, StatusNotice, ToolList } from "../assets/views.js";
import { ArgumentFields } from "../assets/invoke_views.js";
import { foldedSections } from "../assets/listing.js";
import { expand, renderTree } from "./render.js";

const hostile = '<img src=x onerror="alert(1)">';

test("ToolList renders upstream text as text nodes, never as HTML", () => {
  const title = `${hostile} title`;
  const server = { name: "linear", tools: [{ name: hostile, title, description: hostile }] };
  const { texts, elements } = renderTree(html`<${ToolList} server=${server} />`);
  assert.equal(texts.filter((t) => t === hostile).length, 2, "the name and description preview should appear as text");
  assert.ok(texts.includes(title), "the title should appear as text");
  assert.equal(elements.filter((e) => e.type === "img").length, 0);
  assert.equal(elements.filter((e) => "dangerouslySetInnerHTML" in e.props).length, 0);
});

test("ToolList shows each tool's switch on while enabled and off while disabled", () => {
  const server = { name: "linear", tools: [{ name: "a", hidden: true }, { name: "b" }] };
  const { elements } = renderTree(html`<${ToolList} server=${server} />`);
  const switches = elements.filter((e) => e.props.role === "switch");
  assert.deepEqual(switches.map((e) => [e.props["aria-label"], e.props["aria-checked"]]), [["Enable a", "false"], ["Enable b", "true"]]);
  assert.deepEqual(switches.map((e) => expand(e.props.children).filter((n) => typeof n === "string").join("")), ["Disabled", "Enabled"]);
  assert.deepEqual(elements.filter((e) => e.type === "li").map((e) => e.props.class), ["tool is-hidden", "tool"]);
});

test("ToolList's filter carries the id Review and / hand focus to", () => {
  const { elements } = renderTree(html`<${ToolList} server=${{ name: "linear", tools: [{ name: "a" }] }} />`);
  assert.equal(elements.find((e) => e.props.class === "tool-filter")?.props.id, "tool-filter-linear");
});

test("StatusNotice shows a remedy's command on a line of its own, and names in code, never in backticks", () => {
  const login = renderTree(html`<${StatusNotice} server=${{ name: "linear", state: "needs_auth" }} />`);
  const command = login.elements.find((e) => e.props.class === "command");
  assert.deepEqual(expand(command.props.children).filter((n) => typeof n === "string"), ["mini auth linear"]);
  assert.equal(expand(command.props.children).find((n) => typeof n === "object").type, "code", "one element selects all of it");

  const server = { name: "linear", state: "connecting", command: "npx", command_problem: "not_on_path", config_file: "/x/linear.yaml" };
  const missing = renderTree(html`<${StatusNotice} server=${server} />`);
  assert.deepEqual(missing.elements.filter((e) => e.type === "code").map((e) => e.props.children), ["npx", "command"]);
  assert.equal(missing.elements.filter((e) => e.props.class === "command").length, 0, "nothing to run, so no command line");
  for (const view of [login, missing]) assert.ok(!view.texts.join("").includes("`"), JSON.stringify(view.texts));
});

test("ServerHeader labels the state in words", () => {
  const { texts } = renderTree(html`<${ServerHeader} server=${{ name: "linear", state: "needs_auth" }} />`);
  assert.deepEqual(texts, ["linear", "needs login"]);
});

function listOf(tools, open) {
  const server = { name: "linear", tools };
  return renderTree(html`<${ToolList} server=${server} expanded=${new Set(open)} onToggle=${() => {}} />`);
}

test("ToolList toggles a row by its tool's name", () => {
  let toggled = null;
  const server = { name: "linear", tools: [{ name: "a" }, { name: "b" }] };
  const { elements } = renderTree(html`<${ToolList} server=${server} expanded=${new Set()} onToggle=${(n) => (toggled = n)} />`);
  elements.filter((e) => e.props.class === "tool-row")[1].props.onClick();
  assert.equal(toggled, "b");
});

test("ToolList expands only the open rows, and says so to assistive tech", () => {
  const { elements } = listOf([{ name: "a" }, { name: "b" }, { name: "c" }], ["a", "c"]);
  const rows = elements.filter((e) => e.props.class === "tool-row");
  const panels = elements.filter((e) => e.props.class === "tool-details");
  assert.deepEqual(rows.map((r) => r.props["aria-expanded"]), ["true", "false", "true"]);
  assert.deepEqual(panels.map((p) => p.props.id), [rows[0].props["aria-controls"], rows[2].props["aria-controls"]]);
});

test("ToolList gives each server's panels their own ids", () => {
  const ids = ["linear", "github"].flatMap((name) => {
    const server = { name, tools: [{ name: "a" }] };
    const { elements } = renderTree(html`<${ToolList} server=${server} expanded=${new Set(["a"])} onToggle=${() => {}} />`);
    return elements.filter((e) => e.props.class === "tool-details").map((e) => e.props.id);
  });
  assert.equal(new Set(ids).size, 2, `panel ids ${ids} should differ between servers`);
});

const fieldsOf = (schema) =>
  renderTree(html`<${ArgumentFields} schema=${schema} form=${{ inputs: {}, extra: {}, errors: {} }} idPrefix="t" onInput=${() => {}} />`);

function detailOf(tool) {
  return listOf([tool], [tool.name]);
}

test("An expanded row renders upstream text as text nodes, never as HTML", () => {
  const { texts, elements } = detailOf({
    name: "search",
    title: hostile,
    description: hostile,
    inputSchema: { properties: { q: { type: "string", description: hostile, enum: [hostile] } } },
  });
  assert.ok(texts.filter((t) => t.includes(hostile)).length >= 2, "hostile strings should appear as text");
  const fields = fieldsOf({ properties: { q: { type: "string", description: hostile, enum: [hostile] } } });
  assert.ok(fields.texts.includes(hostile), "a field's description too");
  for (const tree of [elements, fields.elements]) {
    assert.equal(tree.filter((e) => e.type === "img").length, 0);
    assert.equal(tree.filter((e) => "dangerouslySetInnerHTML" in e.props).length, 0);
  }
});

test("An expanded row shows the output schema only when the tool has one", () => {
  const headings = (tool) => detailOf(tool).elements.filter((e) => e.type === "h3").map((e) => e.props.children);
  assert.deepEqual(headings({ name: "a", inputSchema: {} }), []);
  assert.deepEqual(headings({ name: "a", inputSchema: {}, outputSchema: { properties: {} } }), ["Output"]);
});

test("Each argument's form field carries its type, required mark and description", () => {
  const { texts } = fieldsOf({ properties: { query: { type: "string", description: "Search text" } }, required: ["query"] });
  for (const want of ["query", "string", "required", "Search text"]) assert.ok(texts.includes(want), want);
});

test("Only a cleared string field says it sends empty text", () => {
  const schema = { properties: { s: { type: "string" }, n: { type: "integer" }, tags: { type: "array", items: { type: "string" } } } };
  const cleared = { s: { state: "set", text: "" }, n: { state: "set", text: "" }, tags: { state: "set", text: "" } };
  const form = { inputs: cleared, extra: {}, errors: {} };
  const { texts } = renderTree(html`<${ArgumentFields} schema=${schema} form=${form} idPrefix="t" onInput=${() => {}} />`);
  assert.equal(texts.filter((t) => t === "sends empty text").length, 1);
});

test("A form field lists an array argument's allowed values", () => {
  const { texts } = fieldsOf({ properties: { labels: { type: "array", items: { enum: ["bug", "ui"] } } } });
  assert.ok(texts.includes(`"bug", "ui"`));
});

test("Arguments from the JSON view are named even when the form has no field for any", () => {
  const form = { inputs: {}, extra: { q: "x" }, errors: {} };
  const { texts } = renderTree(html`<${ArgumentFields} schema=${{ additionalProperties: true }} form=${form} idPrefix="t" onInput=${() => {}} />`);
  assert.ok(texts.includes("q"), texts.join("|"));
});

test("The form says when it can't list a composed schema's arguments, and when there are none", () => {
  const composed = fieldsOf({ allOf: [{ properties: { q: { type: "string" } } }] }).texts.join("");
  assert.match(composed, /see the JSON schema, and edit as JSON/);
  assert.ok(fieldsOf({ properties: {} }).texts.includes("Takes no arguments."));
});

test("ToolList shows only the tools matching the filter, and counts them", () => {
  const server = { name: "linear", tools: [{ name: "list_issues" }, { name: "save_issue", hidden: true }, { name: "get_team" }] };
  const { texts, elements } = renderTree(html`<${ToolList} server=${server} query="ISSUE" onQuery=${() => {}} />`);
  const names = elements.filter((e) => e.props.class === "tool-name").map(textOf);
  assert.deepEqual(names, ["list_issues", "save_issue"]);
  assert.ok(texts.includes("2 of 3 tools · 1 disabled"));
});

test("ToolList says when no tool matches the filter", () => {
  const server = { name: "linear", tools: [{ name: "a" }] };
  const { elements } = renderTree(html`<${ToolList} server=${server} query="zzz" onQuery=${() => {}} />`);
  assert.equal(elements.filter((e) => e.type === "ul").length, 0);
  assert.ok(elements.some((e) => e.type === "p" && expand(e.props.children).join("") === "No tools match “zzz”."));
});

test("ToolList passes what the user types to onQuery", () => {
  let typed = null;
  const server = { name: "linear", tools: [{ name: "a" }] };
  const { elements } = renderTree(html`<${ToolList} server=${server} onQuery=${(q) => (typed = q)} />`);
  elements.find((e) => e.type === "input").props.onInput({ currentTarget: { value: "iss" } });
  assert.equal(typed, "iss");
});

test("A tool's switch sits beside its disclosure button, not inside it", () => {
  const { elements } = renderTree(html`<${ToolList} server=${{ name: "linear", tools: [{ name: "a" }] }} onFlip=${() => {}} />`);
  const line = elements.find((e) => e.props.class === "tool-line");
  const buttons = expand(line.props.children).filter((e) => e.type === "button");
  assert.deepEqual(buttons.map((b) => b.props.class), ["tool-row", "switch"]);
  assert.ok(!expand(buttons[0].props.children).some((e) => e.type === "button"));
});

test("A staged tool says what will happen, and its switch shows the state it will have", () => {
  const edits = { wanted: new Map([["a", true]]), removed: new Set() };
  const { texts, elements } = renderTree(html`<${ToolList} server=${{ name: "linear", tools: [{ name: "a" }] }} edits=${edits} onFlip=${() => {}} />`);
  assert.equal(elements.find((e) => e.type === "li").props.class, "tool is-hidden is-staged");
  assert.ok(texts.includes("will be disabled"));
  assert.equal(elements.find((e) => e.props.role === "switch").props["aria-checked"], "false");
});

test("The switch passes its tool to onFlip", () => {
  let flipped = null;
  const tool = { name: "a" };
  const { elements } = renderTree(html`<${ToolList} server=${{ name: "linear", tools: [tool] }} onFlip=${(t) => (flipped = t)} />`);
  elements.find((e) => e.props.role === "switch").props.onClick();
  assert.equal(flipped.name, "a");
});

test("ToolList gives only the current row's buttons a Tab stop, and describes the arrow keys there", () => {
  const server = { name: "linear", tools: [{ name: "a" }, { name: "b" }] };
  const { elements } = renderTree(html`<${ToolList} server=${server} current=${{ name: "b", index: 1 }} />`);
  const stops = (cls) => elements.filter((e) => e.props.class === cls).map((e) => e.props.tabindex);
  assert.deepEqual(stops("tool-row"), [-1, 0]);
  assert.deepEqual(stops("switch"), [-1, 0]);
  const hint = elements.find((e) => e.props.class === "tool-keys");
  assert.deepEqual(elements.filter((e) => e.props.class === "tool-row" && e.props["aria-describedby"]).map((e) => e.props["aria-describedby"]), [hint.props.id]);
});

const mixed = {
  name: "neon",
  tools: [
    { name: "get_a", annotations: { readOnlyHint: true } },
    { name: "drop_a", annotations: { readOnlyHint: false, destructiveHint: true } },
    { name: "add_comment", annotations: { readOnlyHint: false } },
    { name: "drop_b", hidden: true, annotations: { destructiveHint: true }, description: "Drops b." },
    { name: "search", annotations: { title: "Search", openWorldHint: true } },
  ],
};

const textOf = (node) => expand(node.props.children).filter((n) => typeof n === "string" || typeof n === "number").join("").trim();
const sectionsOf = (elements) => elements.filter((e) => e.type === "section").map((section) => {
  const nodes = expand(section.props.children);
  return {
    toggle: nodes.find((e) => e.props?.class === "section-toggle"),
    about: nodes.find((e) => e.props?.class === "section-about"),
    names: nodes.filter((e) => e.props?.class?.split(" ").includes("tool-name")).map(textOf),
    bulk: nodes.filter((e) => e.type === "button" && e.props.class === "flip"),
  };
});

const isDestructive = (section) => section.toggle.props.id.endsWith("-destructive");

test("Tools are grouped into sections by kind, each with its line and how many are enabled", () => {
  const { elements } = renderTree(html`<${ToolList} server=${mixed} />`);
  const sections = sectionsOf(elements);
  assert.deepEqual(sections.map((s) => [textOf(s.toggle), textOf(s.about), s.names]), [
    ["Read only1 of 1 enabled", "Looks things up; changes nothing.", ["get_a"]],
    ["Makes changes1 of 1 enabled", "Creates or updates things, but doesn't delete.", ["add_comment"]],
    ["Destructive1 of 2 enabled", "Can delete or overwrite things.", ["drop_a", "drop_b"]],
    ["Not labelled1 of 1 enabled", "The server doesn't say what these do.", ["search"]],
  ]);
  assert.deepEqual(sections.map((s) => s.toggle.props["aria-describedby"]), sections.map((s) => s.about.props.id));
});

test("A section's toggle collapses it but keeps its count, and a text filter shows it open", () => {
  const flipped = [];
  const collapsed = new Set(["destructive"]);
  const view = (query) => sectionsOf(renderTree(html`<${ToolList} server=${mixed} query=${query} collapsed=${collapsed} onCollapse=${(k) => flipped.push(k)} />`).elements).find(isDestructive);
  const closed = view("");
  assert.equal(closed.toggle.props["aria-expanded"], "false");
  assert.deepEqual(closed.names, []);
  assert.match(textOf(closed.toggle), /1 of 2 enabled/);
  closed.toggle.props.onClick();
  assert.deepEqual(flipped, ["destructive"]);
  const filtered = view("drop");
  assert.equal(filtered.toggle.props["aria-expanded"], "true");
  assert.deepEqual(filtered.names, ["drop_a", "drop_b"]);
});

test("A section's bulk buttons sit beside its toggle and act on the section's shown tools", () => {
  const calls = [];
  const onSetMany = (tools, hide) => calls.push([tools.map((t) => t.name), hide]);
  const destructive = (query) => sectionsOf(renderTree(html`<${ToolList} server=${mixed} query=${query} onSetMany=${onSetMany} />`).elements).find(isDestructive);
  const all = destructive("");
  assert.deepEqual(all.bulk.map(textOf), ["Disable all", "Enable all"]);
  assert.equal(all.bulk[0].props["aria-label"], "Disable all in Destructive");
  assert.ok(!expand(all.toggle.props.children).some((e) => e.type === "button"), "no button inside the toggle");
  all.bulk.forEach((b) => b.props.onClick());
  const shown = destructive("drop_a");
  assert.deepEqual(shown.bulk.map(textOf), ["Disable 1 shown", "Enable shown"]);
  assert.deepEqual(shown.bulk.map((b) => b.props["aria-disabled"]), ["false", "true"], "a button with nothing to change stays, inert");
  assert.equal(shown.bulk[1].props.onClick, null);
  shown.bulk[0].props.onClick();
  assert.deepEqual(calls, [[["drop_a", "drop_b"], true], [["drop_a", "drop_b"], false], [["drop_a"], true]]);
});

test("A row shows no kind badge, only a Deprecated one carrying the server's sentence", () => {
  const server = { name: "linear", tools: [
    { name: "create_label", annotations: { readOnlyHint: false, idempotentHint: true, openWorldHint: true }, description: "Deprecated: use save_label. Creates a label." },
    { name: "get_a", annotations: { readOnlyHint: true } },
  ] };
  const { elements } = renderTree(html`<${ToolList} server=${server} />`);
  const chips = elements.filter((e) => e.props.class?.startsWith("chip"));
  assert.deepEqual(chips.map(textOf), ["DeprecatedFrom the tool's description: Deprecated: use save_label."]);
  assert.equal(chips[0].props.class, "chip chip-plain has-tip");
});

test("A row leads with the tool's title, names the tool under it, and previews its description", () => {
  const server = {
    name: "neon",
    tools: [
      { name: "run_sql", title: "Run SQL", description: "Runs **one** statement.\n\nReturns rows." },
      { name: "get_x", annotations: { title: "Get X" } },
      { name: "plain", title: "plain" },
    ],
  };
  const { elements } = renderTree(html`<${ToolList} server=${server} />`);
  const rows = elements.filter((e) => e.props.class === "tool-row").map((row) =>
    expand(row.props.children).filter((e) => typeof e === "object" && e.type === "span" && e.props.class !== "tool-head")
      .map((e) => [e.props.class, textOf(e)]));
  assert.deepEqual(rows, [
    [["tool-label", "Run SQL"], ["tool-name tool-sub", "run_sql"], ["tool-preview", "Runs one statement. Returns rows."]],
    [["tool-label", "Get X"], ["tool-name tool-sub", "get_x"]],
    [["tool-name", "plain"]],
  ]);
  assert.equal(elements.find((e) => e.props.class === "tool-preview").props["aria-hidden"], "true");
});

test("An open row drops the preview, since its details show the whole description", () => {
  const tool = { name: "a", description: "Does a thing." };
  const { elements } = listOf([tool], ["a"]);
  assert.equal(elements.filter((e) => e.props.class === "tool-preview").length, 0);
  assert.ok(elements.some((e) => e.props.class === "description" && textOf(e) === "Does a thing."));
});

test("The changes-only view lists only staged tools, opens their sections, and a collapsed section counts its pending ones", () => {
  const edits = { wanted: new Map([["drop_b", false], ["get_a", true]]), removed: new Set() };
  const view = (changesOnly) => sectionsOf(renderTree(html`<${ToolList} server=${mixed} edits=${edits} collapsed=${foldedSections()} changesOnly=${changesOnly} />`).elements);
  assert.deepEqual(view(true).map((s) => [s.toggle.props["aria-expanded"], s.names]), [["true", ["get_a"]], ["true", ["drop_b"]]]);
  const destructive = view(false).find(isDestructive);
  assert.equal(destructive.toggle.props["aria-expanded"], "false");
  assert.match(textOf(destructive.toggle), /2 of 2 enabled · 1 pending/);
});

test("foldedSections folds every kind: each section keeps its heading, count and bulk actions, but no rows", () => {
  const sections = sectionsOf(renderTree(html`<${ToolList} server=${mixed} collapsed=${foldedSections()} onSetMany=${() => {}} />`).elements);
  assert.deepEqual(sections.map((s) => [textOf(s.toggle), s.toggle.props["aria-expanded"], s.names, s.bulk.map(textOf)]), [
    ["Read only1 of 1 enabled", "false", [], ["Disable all", "Enable all"]],
    ["Makes changes1 of 1 enabled", "false", [], ["Disable all", "Enable all"]],
    ["Destructive1 of 2 enabled", "false", [], ["Disable all", "Enable all"]],
    ["Not labelled1 of 1 enabled", "false", [], ["Disable all", "Enable all"]],
  ]);
});

test("A search puts name and title matches first in a section and marks the matched text", () => {
  const server = { name: "linear", tools: [
    { name: "get_team", description: "Finds the issue's team." },
    { name: "list_issues", title: "List issues", description: "Lists `issue` rows." },
  ] };
  const { elements } = renderTree(html`<${ToolList} server=${server} query="issue" />`);
  const rows = elements.filter((e) => e.props.class === "tool-row");
  assert.deepEqual(rows.map((r) => textOf(expand(r.props.children).find((e) => e.props?.class === "tool-head"))), ["List issues", "get_team"]);
  const marks = elements.filter((e) => e.type === "mark").map(textOf);
  assert.deepEqual(marks, ["issue", "issue", "issue", "issue"], "title, name, preview code and the other preview");
  assert.ok(elements.some((e) => e.type === "code" && e.props.class === "inline-code"), "backticks become inline code");
});

test("A row drops the server's own name from the front of a title, and skips a Deprecated badge the title already gives", () => {
  const server = { name: "linear", tools: [
    { name: "save_issue", title: "Linear: Save issue" },
    { name: "old", title: "Old thing (deprecated)", description: "Deprecated: use new." },
  ] };
  const { elements } = renderTree(html`<${ToolList} server=${server} />`);
  assert.deepEqual(elements.filter((e) => e.props.class === "tool-label").map(textOf), ["Save issue", "Old thing (deprecated)"]);
  assert.equal(elements.filter((e) => e.props.class?.startsWith("chip")).length, 0);
});

test("An open tool shows the annotations the server sent, or None", () => {
  const annotationsOf = (tool) => {
    const { elements } = listOf([tool], [tool.name]);
    const box = elements.find((e) => e.type === "details" && expand(e.props.children).some((c) => c.type === "summary" && textOf(c) === "Annotations"));
    return textOf(expand(box.props.children).find((c) => c.type === "pre"));
  };
  assert.equal(annotationsOf({ name: "a" }), "None");
  assert.equal(annotationsOf({ name: "b", annotations: { readOnlyHint: true } }), '{\n  "readOnlyHint": true\n}');
});

test("Enter on a switch is kept from flipping it; Space still does, as a button click", () => {
  const { elements } = renderTree(html`<${ToolList} server=${{ name: "linear", tools: [{ name: "a" }] }} onFlip=${() => {}} />`);
  const toggle = elements.find((e) => e.props.role === "switch");
  const prevented = [];
  for (const key of ["Enter", " "]) toggle.props.onKeyDown({ key, preventDefault: () => prevented.push(key) });
  assert.deepEqual(prevented, ["Enter"]);
});
