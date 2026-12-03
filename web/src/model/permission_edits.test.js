import { test } from "vitest";
import assert from "node:assert/strict";
import {
  absentNames,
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
  permissionsAfter,
  savedChange,
  setTools,
  enabledAfter,
} from "./permission_edits.ts";
import { serverTools } from "./tools.ts";

const tool = (name, on = server) => serverTools(on).find((t) => t.name === name);

const server = {
  name: "linear",
  new_tools: "visible",
  listed: ["Save_Issue", "old_tool"],
  tools: [
    { name: "list_issues", hidden: false },
    { name: "save_issue", hidden: true },
    { name: "get_team", hidden: false },
  ],
};

const allowList = {
  name: "linear",
  new_tools: "hidden",
  listed: ["list_issues", "get_team", "old_enabled"],
  tools: server.tools,
};

const enabledNames = (on, edits) =>
  serverTools(on)
    .filter((t) => enabledAfter(t, edits))
    .map((t) => t.name);

test("permissionsAfter with no edits sends the saved permissions unchanged", () => {
  assert.deepEqual(permissionsAfter(server, NO_EDITS), { new_tools: "visible", listed: ["Save_Issue", "old_tool"] });
  assert.deepEqual(permissionsAfter(allowList, NO_EDITS), { new_tools: "hidden", listed: allowList.listed });
});

test("permissionsAfter lists staged disables and drops staged enables, matching saved names case-insensitively", () => {
  const edits = flipTool(flipTool(NO_EDITS, tool("list_issues")), tool("save_issue"));
  assert.deepEqual(permissionsAfter(server, edits).listed, ["old_tool", "list_issues"]);
});

test("Under an allow-list, permissionsAfter lists staged enables and drops staged disables", () => {
  const edits = flipTool(flipTool(NO_EDITS, tool("list_issues", allowList)), tool("save_issue", allowList));
  assert.deepEqual(permissionsAfter(allowList, edits).listed, ["get_team", "old_enabled", "save_issue"]);
});

test("Turning new tools off lists the enabled tools, so no tool changes state", () => {
  const edits = flipNewTools(NO_EDITS, server);
  assert.equal(newToolsAfter(server, edits), "hidden");
  assert.deepEqual(permissionsAfter(server, edits), { new_tools: "hidden", listed: ["list_issues", "get_team"] });
  assert.deepEqual(enabledNames(server, edits), enabledNames(server, NO_EDITS));
});

test("Turning new tools back on lists the offered tools that are off, so no tool changes state", () => {
  const edits = flipNewTools(NO_EDITS, allowList);
  assert.deepEqual(permissionsAfter(allowList, edits), { new_tools: "visible", listed: ["save_issue"] });
  assert.deepEqual(enabledNames(allowList, edits), enabledNames(allowList, NO_EDITS));
});

test("A mode switch keeps the tool changes staged with it", () => {
  const edits = flipNewTools(flipTool(NO_EDITS, tool("get_team")), server);
  assert.deepEqual(permissionsAfter(server, edits).listed, ["list_issues"]);
});

test("Flipping the new-tools switch twice stages nothing", () => {
  const edits = flipNewTools(flipNewTools(NO_EDITS, server), server);
  assert.equal(edits.newTools, null);
  assert.equal(hasEdits(server, edits), false);
});

test("permissionsAfter keeps absent saved names unless they were removed", () => {
  assert.ok(permissionsAfter(server, flipTool(NO_EDITS, tool("get_team"))).listed.includes("old_tool"));
  assert.deepEqual(permissionsAfter(server, flipRemoval(NO_EDITS, ["old_tool"])).listed, ["Save_Issue"]);
  assert.deepEqual(permissionsAfter(allowList, flipRemoval(NO_EDITS, ["old_enabled"])).listed, [
    "list_issues",
    "get_team",
  ]);
});

test("Flipping a tool or the removal twice stages nothing", () => {
  const edits = flipRemoval(
    flipRemoval(flipTool(flipTool(NO_EDITS, tool("get_team")), tool("get_team")), ["old_tool"]),
    ["old_tool"],
  );
  assert.deepEqual(permissionsAfter(server, edits).listed, ["Save_Issue", "old_tool"]);
  assert.deepEqual(editCounts(server, edits), { disable: 0, enable: 0, remove: 0, newTools: null });
});

test("A removal no longer applies once the server offers that tool again", () => {
  const edits = flipRemoval(NO_EDITS, ["old_tool"]);
  const back = { ...server, tools: [...server.tools, { name: "old_tool", hidden: true }] };
  assert.deepEqual(permissionsAfter(back, edits).listed, ["Save_Issue", "old_tool"]);
  assert.equal(editCounts(back, edits).remove, 0);
});

test("A mode switch makes a staged removal moot, so it isn't counted", () => {
  const edits = flipNewTools(flipRemoval(NO_EDITS, ["old_tool"]), server);
  assert.deepEqual(editCounts(server, edits), { disable: 0, enable: 0, remove: 0, newTools: "hidden" });
});

test("absentNames lists saved names no current tool matches, ignoring case", () => {
  assert.deepEqual(absentNames(server), ["old_tool"]);
  assert.deepEqual(absentNames(allowList), ["old_enabled"]);
  assert.deepEqual(absentNames({ tools: [] }), []);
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
    editSummary({ disable: 1, enable: 0, remove: 0, newTools: "hidden" }, "linear"),
    "Turn off automatic enabling of new tools (tools enabled now stay enabled), disable 1 tool",
  );
  assert.equal(
    editSummary({ disable: 0, enable: 0, remove: 0, newTools: "visible" }, "linear"),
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

test("A staged edit keeps its meaning when the saved list changes underneath it", () => {
  const edits = flipTool(NO_EDITS, tool("get_team"));
  const moved = {
    ...server,
    listed: [...server.listed, "get_team"],
    tools: server.tools.map((t) => (t.name === "get_team" ? { ...t, hidden: true } : t)),
  };
  assert.equal(enabledAfter(tool("get_team", moved), edits), false);
  assert.deepEqual(editCounts(moved, edits), { disable: 0, enable: 0, remove: 0, newTools: null });
  assert.deepEqual(
    flipTool(edits, tool("get_team", moved)).enabled.get("get_team"),
    true,
    "flipping it now stages an enable",
  );
});

test("changedUnderneath compares saved lists ignoring case and order, and notices a mode change", () => {
  const saved = (names, newTools = "visible") => ({ newTools, names });
  assert.equal(changedUnderneath(saved(["a", "B"]), saved(["b", "A"])), false);
  assert.equal(changedUnderneath(saved(["a"]), saved(["a", "c"])), true);
  assert.equal(changedUnderneath(saved(["a"]), saved(["a"], "hidden")), true);
  assert.deepEqual(savedChange(saved(["a", "b"]), saved(["B", "c"])), {
    newTools: null,
    listing: "visible",
    added: ["c"],
    removed: ["a"],
  });
  assert.deepEqual(savedChange(saved(["a"]), saved(["b"], "hidden")), {
    newTools: "hidden",
    listing: "hidden",
    added: [],
    removed: [],
  });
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
  const moved = { ...server, listed: [...server.listed, "get_team"] };
  assert.deepEqual(driftOf(moved, state), {
    change: { newTools: null, listing: "visible", added: ["get_team"], removed: [] },
    reviewed: false,
  });
  const reviewed = editor(state, { type: "review", server: moved });
  assert.equal(driftOf(moved, reviewed).reviewed, true);
  assert.equal(driftOf(moved, editor(reviewed, { type: "discard" })), null);
});

test("editor takes the saved permissions as its base when the first edit is staged", () => {
  const moved = { ...server, listed: ["save_issue"] };
  const state = run(flip("list_issues", moved));
  assert.deepEqual(
    [state.base, state.seen],
    [
      { newTools: "visible", names: ["save_issue"] },
      { newTools: "visible", names: ["save_issue"] },
    ],
  );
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
  assert.deepEqual(permissionsAfter(server, edits).listed, ["Save_Issue", "old_tool", "list_issues", "get_team"]);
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
