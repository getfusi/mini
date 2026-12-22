import { test } from "vitest";
import assert from "node:assert/strict";
import { deprecationNote, previewText, serverTools, toolKind } from "./tools.ts";

test("serverTools reads annotations only when they're an object, enables a tool its view doesn't hide, and titles a tool from them when it has none", () => {
  const tools = serverTools({
    name: "linear",
    tools: [
      { name: "a", permission: "enabled", annotations: [] },
      { name: "b", annotations: { title: "From annotations" }, permission: "disabled" },
    ],
  });
  assert.deepEqual(
    tools.map((t) => [t.name, t.title, t.description, t.enabled]),
    [
      ["a", "", "", true],
      ["b", "From annotations", "", false],
    ],
  );
  assert.deepEqual(tools[0].annotations, {});
});

test("serverTools prefers the tool title over the annotation title", () => {
  const [tool] = serverTools({
    name: "linear",
    tools: [{ name: "a", title: "Tool", annotations: { title: "Annotation" } }],
  });
  assert.equal(tool.title, "Tool");
});

test("serverTools returns nothing when the view has no tool list", () => {
  assert.deepEqual(serverTools({ name: "linear", state: "connecting" }), []);
});

test("toolKind counts a tool as destructive only when it says so, and leaves one without hints unlabelled", () => {
  const cases = [
    [{}, "unlabelled"],
    [{ title: "Search" }, "unlabelled"],
    [{ title: "Search", openWorldHint: true }, "unlabelled"],
    [{ readOnlyHint: "true" }, "unlabelled"],
    [{ readOnlyHint: true }, "read"],
    [{ readOnlyHint: true, destructiveHint: false }, "read"],
    [{ readOnlyHint: true, destructiveHint: true }, "destructive"],
    [{ readOnlyHint: false }, "write"],
    [{ readOnlyHint: false, destructiveHint: true }, "destructive"],
    [{ destructiveHint: true }, "destructive"],
    [{ readOnlyHint: false, destructiveHint: false }, "write"],
    [{ destructiveHint: false }, "write"],
  ];
  for (const [annotations, want] of cases) assert.equal(toolKind(annotations), want, JSON.stringify(annotations));
});

test("previewText flattens a markdown description into one spaced line, keeping inline code", () => {
  const description =
    "# Delete\n\nRemoves a **branch**; see [the docs](https://x.test).\n\n- Use `list_branch` first.\n1. Then call it.";
  assert.equal(
    previewText(description),
    "Delete Removes a branch; see the docs. Use `list_branch` first. Then call it.",
  );
  assert.equal(previewText(""), "");
});

const DEPRECATED = [
  [
    "Canva create-design-from-candidate",
    "LEGACY-ONLY — DO NOT CALL WHEN create-design IS AVAILABLE. Creates a design from a candidate returned by generate-design.",
  ],
  [
    "Canva generate-design",
    "LEGACY-ONLY — DO NOT CALL WHEN create-design IS AVAILABLE. Generates design candidates from a prompt.",
  ],
  [
    "Canva get-design-candidates",
    "LEGACY-ONLY — DO NOT CALL WHEN create-design IS AVAILABLE. Lists the candidates of a generation job.",
  ],
  ["Linear create_issue_label", "Deprecated: use `save_issue_label` instead. Creates a new issue label."],
  [
    "Linear create_attachment",
    "Deprecated fallback for tiny files only. Prefer prepare_attachment_upload and create_attachment_from_upload.",
  ],
];

const NOT_DEPRECATED = [
  [
    "Sentry get_issue_details",
    "Get details for an issue. Accepts the issue's short ID or its legacy IDs, which are numeric.",
  ],
  [
    "Sentry create_alert_rule",
    "Creates an alert rule. To change a legacy metric alert, use update_metric_monitor instead.",
  ],
  [
    "Supabase get_publishable_keys",
    "Gets the project's publishable API keys, including legacy anon keys, which still work.",
  ],
  ["routing advice", "Lists issues. Use search_issues instead when you have a text query."],
];

test("deprecationNote flags a description that opens by saying it's deprecated or legacy-only, with its own sentence", () => {
  for (const [tool, description] of DEPRECATED) assert.notEqual(deprecationNote(description), "", tool);
  assert.equal(deprecationNote(DEPRECATED[3][1]), "Deprecated: use save_issue_label instead.");
  assert.equal(deprecationNote(DEPRECATED[0][1]), "LEGACY-ONLY — DO NOT CALL WHEN create-design IS AVAILABLE.");
  assert.equal(deprecationNote("Creates a label. Deprecated: use save_label."), "Deprecated: use save_label.");
});

test("deprecationNote ignores legacy words and use-this-instead advice about other things", () => {
  for (const [tool, description] of NOT_DEPRECATED) assert.equal(deprecationNote(description), "", tool);
});
