import { test } from "vitest";
import assert from "node:assert/strict";
import { serverTools } from "./tools.ts";
import {
  matchParts,
  bulkLabel,
  countLine,
  currentTool,
  enabledLine,
  matchingTools,
  rovingIndex,
  toolSections,
} from "./listing.ts";

test("matchingTools matches name, title or description, ignoring case and outer spaces", () => {
  const tools = [
    { name: "list_issues", title: "", description: "" },
    { name: "a", title: "Find Issues", description: "" },
    { name: "b", title: "", description: "Returns ISSUES" },
    { name: "get_team", title: "Team", description: "One team" },
  ];
  const names = (q) => matchingTools(tools, q).map((t) => t.name);
  assert.deepEqual(names("  issue "), ["list_issues", "a", "b"]);
  assert.deepEqual(names(""), ["list_issues", "a", "b", "get_team"]);
  assert.deepEqual(names("nothing"), []);
});

test("countLine counts all tools, or the shown ones and their disabled ones when filtered", () => {
  const tools = [{ enabled: false }, { enabled: true }, { enabled: false }];
  assert.equal(countLine(tools, tools), "3 tools · 2 disabled");
  assert.equal(countLine(tools, [tools[1]]), "1 of 3 tools");
  assert.equal(countLine(tools, [tools[0], tools[1]]), "2 of 3 tools · 1 disabled");
  assert.equal(countLine([{ enabled: true }], [{ enabled: true }]), "1 tool");
});

test("rovingIndex moves one row per arrow, jumps with Home and End, and stops at the ends", () => {
  assert.equal(rovingIndex("ArrowDown", 0, 3), 1);
  assert.equal(rovingIndex("ArrowUp", 0, 3), 0);
  assert.equal(rovingIndex("ArrowDown", 2, 3), 2);
  assert.equal(rovingIndex("Home", 2, 3), 0);
  assert.equal(rovingIndex("End", 0, 3), 2);
  assert.equal(rovingIndex("Enter", 1, 3), null);
});

test("currentTool keeps the last focused row, or takes the one now in its place", () => {
  const shown = [{ name: "a" }, { name: "b" }, { name: "c" }];
  assert.equal(currentTool(shown, { name: "b", index: 1 }), "b");
  assert.equal(currentTool([{ name: "a" }, { name: "c" }], { name: "b", index: 1 }), "c");
  assert.equal(currentTool([{ name: "a" }], { name: "c", index: 2 }), "a");
  assert.equal(currentTool([], { name: "a", index: 0 }), null);
});

test("toolSections orders the kinds and leaves out any without a shown tool", () => {
  const shown = [
    { name: "drop", kind: "destructive" },
    { name: "get", kind: "read" },
    { name: "x", kind: "unlabelled" },
  ];
  assert.deepEqual(
    toolSections(shown).map((s) => [s.heading, s.tools.map((t) => t.name)]),
    [
      ["Read only", ["get"]],
      ["Destructive", ["drop"]],
      ["Not labelled", ["x"]],
    ],
  );
});

test("Section counts and bulk labels say when they cover only the tools the filter shows", () => {
  const tools = [{}, {}, {}];
  assert.equal(enabledLine({ tools, enabled: 2, filtered: false }), "2 of 3 enabled");
  assert.equal(enabledLine({ tools, enabled: 2, filtered: true }), "2 of 3 shown enabled");
  assert.equal(bulkLabel({ verb: "Disable", count: 2, filtered: false }), "Disable all");
  assert.equal(bulkLabel({ verb: "Disable", count: 2, filtered: true }), "Disable 2 shown");
});

test("matchParts marks every match of the query, ignoring case, and keeps the rest", () => {
  assert.deepEqual(matchParts("Issue issues", " ISSUE "), [
    { text: "Issue", match: true },
    { text: " ", match: false },
    { text: "issue", match: true },
    { text: "s", match: false },
  ]);
  assert.deepEqual(matchParts("abc", ""), [{ text: "abc", match: false }]);
});

test("matchingTools puts name and title matches before description-only ones", () => {
  const tools = [
    { name: "a", title: "", description: "about issues" },
    { name: "list_issues", title: "", description: "" },
    { name: "b", title: "Issue", description: "" },
  ];
  assert.deepEqual(
    matchingTools(tools, "issue").map((t) => t.name),
    ["list_issues", "b", "a"],
  );
});

test("matchingTools matches the title a row shows, not the server's name in front of it", () => {
  const tools = serverTools({
    name: "linear",
    tools: [
      { name: "get_issue", title: "Linear: Get issue", description: "" },
      { name: "list_linear_teams", title: "Teams", description: "" },
      { name: "whoami", title: "Me", description: "Your Linear user" },
    ],
  });
  const names = (q) => matchingTools(tools, q).map((t) => t.name);
  assert.deepEqual(names("linear"), ["list_linear_teams", "whoami"]);
  assert.deepEqual(names("get issue"), ["get_issue"]);
});
