import { test } from "vitest";
import assert from "node:assert/strict";
import {
  absentNames,
  applyRequestAfter,
  changedUnderneath,
  driftOf,
  editCounts,
  editor,
  EDITOR_START,
  editSummary,
  flipNewTools,
  flipRemoval,
  flipTool,
  hasEdits,
  newToolsAfter,
  NO_EDITS,
  permissionFor,
  savedChange,
  setTools,
  enabledAfter,
} from "./permission_edits.ts";
import { serverTools } from "./tools.ts";

const tool = (name, on = server) => serverTools(on).find((t) => t.name === name);

const saved = (tools, new_tools = "enabled") => ({ new_tools, tools });

const server = {
  name: "linear",
  permissions: saved({ Save_Issue: "disabled", old_tool: "disabled" }),
  tools: [
    { name: "list_issues", permission: "enabled" },
    { name: "save_issue", permission: "disabled" },
    { name: "get_team", permission: "enabled" },
  ],
};

const allowList = {
  name: "linear",
  permissions: saved({ list_issues: "enabled", get_team: "enabled", old_enabled: "enabled" }, "disabled"),
  tools: server.tools,
};

const enabledNames = (on, edits) =>
  serverTools(on)
    .filter((t) => enabledAfter(t, edits))
    .map((t) => t.name);

test("Apply sends only the staged tools, with the permissions the page loaded", () => {
  const edits = flipTool(flipTool(NO_EDITS, tool("list_issues")), tool("save_issue"));
  assert.deepEqual(applyRequestAfter(server, edits), {
    tools: { list_issues: "disabled", save_issue: "enabled" },
    remove: [],
    loaded: server.permissions,
  });
});

test("Switching new tools sends just the switch, either way, and no tool changes state", () => {
  for (const [on, switched] of [
    [server, "disabled"],
    [allowList, "enabled"],
  ]) {
    const edits = flipNewTools(NO_EDITS, on);
    assert.equal(newToolsAfter(on, edits), switched);
    assert.deepEqual(applyRequestAfter(on, edits), {
      new_tools: switched,
      tools: {},
      remove: [],
      loaded: on.permissions,
    });
    assert.deepEqual(enabledNames(on, edits), enabledNames(on, NO_EDITS));
  }
});

test("A new-tools switch keeps the tool changes staged with it", () => {
  const edits = flipNewTools(flipTool(NO_EDITS, tool("get_team")), server);
  assert.deepEqual(applyRequestAfter(server, edits).tools, { get_team: "disabled" });
});

test("Flipping the new-tools switch twice stages nothing", () => {
  const edits = flipNewTools(flipNewTools(NO_EDITS, server), server);
  assert.equal(edits.newTools, null);
  assert.equal(hasEdits(server, edits), false);
});

test("Apply names the absent tools to remove only when they were removed", () => {
  assert.deepEqual(applyRequestAfter(server, flipTool(NO_EDITS, tool("get_team"))).remove, []);
  assert.deepEqual(applyRequestAfter(server, flipRemoval(NO_EDITS, ["old_tool"])).remove, ["old_tool"]);
});

test("Flipping a tool or the removal twice stages nothing", () => {
  const edits = flipRemoval(
    flipRemoval(flipTool(flipTool(NO_EDITS, tool("get_team")), tool("get_team")), ["old_tool"]),
    ["old_tool"],
  );
  assert.equal(hasEdits(server, edits), false);
  assert.deepEqual(editCounts(server, edits), { disable: 0, enable: 0, remove: 0, newTools: null });
});

test("A removal no longer applies once the server offers that tool again", () => {
  const edits = flipRemoval(NO_EDITS, ["old_tool"]);
  const back = { ...server, tools: [...server.tools, { name: "old_tool", permission: "disabled" }] };
  assert.deepEqual(applyRequestAfter(back, edits).remove, []);
  assert.equal(editCounts(back, edits).remove, 0);
});

test("A new-tools switch keeps the removal staged with it", () => {
  const edits = flipNewTools(flipRemoval(NO_EDITS, ["old_tool"]), server);
  assert.deepEqual(applyRequestAfter(server, edits).remove, ["old_tool"]);
  assert.deepEqual(editCounts(server, edits), { disable: 0, enable: 0, remove: 1, newTools: "disabled" });
});

test("absentNames lists the tools the server doesn't offer whose saved line differs from new tools", () => {
  assert.deepEqual(absentNames(server), ["old_tool"]);
  assert.deepEqual(absentNames(allowList), ["old_enabled"]);
  assert.deepEqual(absentNames({ tools: [], permissions: saved({ old_tool: "enabled" }) }), []);
});

test("a tool named like an object's own property has new tools' permission until it has a line", () => {
  assert.equal(permissionFor(saved({}), "constructor"), "enabled");
  assert.equal(permissionFor(saved({ constructor: "disabled" }), "constructor"), "disabled");
});

test("enabledAfter reads the saved state, flipped when staged", () => {
  const [list, save] = serverTools(server);
  assert.equal(enabledAfter(list, NO_EDITS), true);
  assert.equal(enabledAfter(list, flipTool(NO_EDITS, tool("list_issues"))), false);
  assert.equal(enabledAfter(save, flipTool(NO_EDITS, tool("save_issue"))), true);
});

test("editCounts and editSummary describe the staged changes", () => {
  const edits = flipRemoval(flipTool(flipTool(NO_EDITS, tool("list_issues")), tool("get_team")), ["old_tool"]);
  const counts = editCounts(server, flipTool(edits, tool("save_issue")));
  assert.deepEqual(counts, { disable: 2, enable: 1, remove: 1, newTools: null });
  assert.equal(
    editSummary(counts, "linear"),
    "Disable 2 tools, enable 1 tool, remove 1 tool linear no longer offers from your configuration",
  );
  assert.equal(
    editSummary({ disable: 0, enable: 0, remove: 3, newTools: null }, "linear"),
    "Remove 3 tools linear no longer offers from your configuration",
  );
  assert.equal(editSummary({ disable: 0, enable: 3, remove: 0, newTools: null }, "linear"), "Enable 3 tools");
});

test("editSummary puts the new-tools switch first, in either direction", () => {
  assert.equal(
    editSummary({ disable: 1, enable: 0, remove: 0, newTools: "disabled" }, "linear"),
    "Turn off automatic enabling of new tools (tools enabled now stay enabled), disable 1 tool",
  );
  assert.equal(
    editSummary({ disable: 0, enable: 0, remove: 0, newTools: "enabled" }, "linear"),
    "Turn on automatic enabling of new tools (tools you've disabled stay disabled)",
  );
});

test("A change staged for a tool the server stops offering is dropped and named", () => {
  for (const name of ["save_issue", "get_team"]) {
    const edits = flipTool(NO_EDITS, tool(name));
    const gone = { ...server, state: "ready", tools: server.tools.filter((t) => t.name !== name) };
    const state = editor({ ...EDITOR_START, edits }, { type: "offered", server: gone });
    assert.deepEqual(state.dropped, [name]);
    assert.equal(state.edits.enabled.size, 0);
    assert.equal(hasEdits(gone, state.edits), false);
  }
});

test("A staged change survives a server that is reconnecting and lists no tools", () => {
  const edits = flipTool(NO_EDITS, tool("save_issue"));
  const state = editor(
    { ...EDITOR_START, edits },
    { type: "offered", server: { ...server, state: "connecting", tools: [] } },
  );
  assert.equal(state.edits, edits);
  assert.deepEqual(state.dropped, []);
});

test("A staged edit keeps its meaning when the saved permissions change underneath it", () => {
  const edits = flipTool(NO_EDITS, tool("get_team"));
  const moved = {
    ...server,
    permissions: saved({ ...server.permissions.tools, get_team: "disabled" }),
    tools: server.tools.map((t) => (t.name === "get_team" ? { ...t, permission: "disabled" } : t)),
  };
  assert.equal(enabledAfter(tool("get_team", moved), edits), false);
  assert.deepEqual(editCounts(moved, edits), { disable: 0, enable: 0, remove: 0, newTools: null });
  assert.deepEqual(
    flipTool(edits, tool("get_team", moved)).enabled.get("get_team"),
    true,
    "flipping it now stages an enable",
  );
});

test("savedChange says what changed between two saved permissions", () => {
  const before = saved({ a: "disabled", B: "disabled" });
  const cases = [
    [
      "a tool disabled",
      saved({ a: "disabled", B: "disabled", c: "disabled" }),
      [{ name: "c", permission: "disabled" }],
    ],
    ["a line gone", saved({ B: "disabled" }), [{ name: "a", permission: "enabled" }]],
    ["a tool enabled", saved({ a: "enabled", B: "disabled" }), [{ name: "a", permission: "enabled" }]],
    ["only case and order", saved({ b: "disabled", A: "disabled" }), []],
    ["a line that repeats new tools", saved({ a: "disabled", B: "disabled", c: "enabled" }), []],
  ];
  for (const [what, after, tools] of cases) {
    assert.deepEqual(savedChange(before, after), { newTools: null, tools }, what);
    assert.equal(changedUnderneath(before, after), tools.length > 0, what);
  }
});

test("savedChange reports only the switch when it kept every tool as it was", () => {
  const before = saved({ a: "disabled" });
  const after = saved({ a: "disabled", b: "enabled" }, "disabled");
  assert.deepEqual(savedChange(before, after), { newTools: "disabled", tools: [] });
  assert.equal(changedUnderneath(before, after), true);
});

const run = (...actions) => actions.reduce(editor, EDITOR_START);
const flip = (name, on = server) => ({ type: "flip", tool: tool(name, on), server: on });

test("editor keeps both of two toggles dispatched back to back", () => {
  const state = run(flip("list_issues"), flip("get_team"));
  assert.deepEqual(editCounts(server, state.edits), { disable: 2, enable: 0, remove: 0, newTools: null });
});

test("editor stages the new-tools switch and the removal of every absent name", () => {
  const state = run({ type: "new_tools", server }, { type: "new_tools", server }, { type: "remove", server });
  assert.deepEqual(editCounts(server, state.edits), { disable: 0, enable: 0, remove: 1, newTools: null });
  assert.equal(
    editCounts(server, editor(state, { type: "remove", server }).edits).remove,
    0,
    "a second press undoes it",
  );
});

test("editor ignores toggles and Discard while Apply is in flight", () => {
  const applying = run(flip("list_issues"), { type: "applying" });
  assert.equal(editor(applying, flip("get_team")), applying);
  assert.equal(editor(applying, { type: "new_tools", server }), applying);
  assert.equal(editor(applying, { type: "discard" }), applying);
});

test("editor clears the edits once applied, and keeps them when Apply fails", () => {
  const applying = run(flip("list_issues"), { type: "applying" });
  assert.deepEqual(editor(applying, { type: "applied" }), { ...applying, edits: NO_EDITS, phase: { kind: "saved" } });
  const failed = editor(applying, { type: "failed", message: "no" });
  assert.equal(failed.edits, applying.edits);
  assert.deepEqual(failed.phase, { kind: "failed", message: "no" });
});

test("driftOf flags saved permissions changed under staged edits until they are reviewed", () => {
  const state = run(flip("list_issues"));
  assert.equal(driftOf(server, state), null);
  const moved = { ...server, permissions: saved({ ...server.permissions.tools, get_team: "disabled" }) };
  assert.deepEqual(driftOf(moved, state), {
    change: { newTools: null, tools: [{ name: "get_team", permission: "disabled" }] },
    reviewed: false,
  });
  const reviewed = editor(state, { type: "review", server: moved });
  assert.equal(driftOf(moved, reviewed).reviewed, true);
  assert.equal(driftOf(moved, editor(reviewed, { type: "discard" })), null);
});

test("editor takes the saved permissions as its base when the first edit is staged", () => {
  const moved = { ...server, permissions: saved({ save_issue: "disabled" }) };
  const state = run(flip("list_issues", moved));
  assert.deepEqual([state.base, state.seen], [moved.permissions, moved.permissions]);
});

test("setTools stages every given tool to one state, unstaging those already in it", () => {
  const edits = setTools(flipTool(NO_EDITS, tool("save_issue")), serverTools(server), false);
  assert.deepEqual(
    [...edits.enabled],
    [
      ["list_issues", false],
      ["get_team", false],
    ],
  );
  assert.deepEqual(setTools(edits, serverTools(server), true).enabled, new Map([["save_issue", true]]));
});

test("editor stages a bulk set, and ignores it while Apply is in flight", () => {
  const set = { type: "set", tools: serverTools(server), enable: false, server };
  assert.deepEqual(editCounts(server, editor(EDITOR_START, set).edits), {
    disable: 2,
    enable: 0,
    remove: 0,
    newTools: null,
  });
  const applying = editor(EDITOR_START, { type: "applying" });
  assert.equal(editor(applying, set), applying);
});

test("editor lets the saved notice go once it has been seen, and only then", () => {
  const saved = editor(EDITOR_START, { type: "applied" });
  assert.equal(editor(saved, { type: "settled" }).phase.kind, "idle");
  const applying = editor(EDITOR_START, { type: "applying" });
  assert.equal(editor(applying, { type: "settled" }), applying);
});
