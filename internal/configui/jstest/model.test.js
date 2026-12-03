import { test } from "node:test";
import assert from "node:assert/strict";
import {
  deprecationNote,
  errorMessage,
  pollDelay,
  hasUnlistedFields,
  schemaFields,
  serverStatus,
  serverTools,
  stateLabel,
  toggled,
  toolKind,
  previewText,
  codeSpans,
  isServerName,
} from "../assets/model.js";
import { shown } from "./render.js";

test("serverStatus says what happened and one next step for each state", () => {
  const file = "/home/u/.mini/servers/linear.yaml";
  const oneRemedy = "export LINEAR_KEY and run `mini daemon restart`, or write it into " + file;
  const cases = [
    [{ state: "ready" }, "ready", ""],
    [{ state: "logging_in" }, "logging_in", "Finish logging in to linear in your browser. This page updates when you're done."],
    [{ state: "connecting" }, "connecting", "Connecting to linear…"],
    [{ state: "connecting", retrying: true }, "connecting",
      "linear hasn't connected yet, and mini keeps trying. If it doesn't connect within a minute, this shows why:\n$ mini status"],
    [{ state: "connecting", retrying: true, last_error: "connect: 502 Bad Gateway" }, "connecting",
      "linear hasn't connected yet, and mini keeps trying. Last attempt: connect: 502 Bad Gateway"],
    [{ state: "connecting", command: "/opt/linear-mcp", command_problem: "missing" }, "cant_start",
      `mini couldn't start linear: \`/opt/linear-mcp\`: no such file. Fix \`command\` in ${file}; mini retries within seconds.`],
    [{ state: "connecting", command: "npx", command_problem: "not_on_path" }, "cant_start",
      `mini couldn't find \`npx\` on its PATH, so linear can't start. Install it, or put its full path in \`command\` in ${file}; mini retries within seconds.`],
    [{ state: "connecting", command: "/opt/linear-mcp", command_problem: "not_executable" }, "cant_start",
      `mini couldn't start linear: \`/opt/linear-mcp\`: it isn't executable. Fix \`command\` in ${file}; mini retries within seconds.`],
    [{ state: "needs_auth" }, "needs_auth", "linear needs you to log in. This page updates once it connects. To log in, run:\n$ mini auth linear"],
    [{ state: "failed", missing_env: ["LINEAR_KEY"], unset_env_remedy: oneRemedy }, "failed",
      `linear needs LINEAR_KEY, which mini was started without; ${oneRemedy}.`],
    [{ state: "failed", missing_env: ["LINEAR_KEY"], unset_env_remedy: oneRemedy, shell_profile_error: "/bin/zsh timed out after 10s" }, "failed",
      `linear needs LINEAR_KEY, which mini was started without; ${oneRemedy}. mini couldn't read your shell profile: /bin/zsh timed out after 10s.`],
    [{ state: "failed", missing_env: ["A", "B"], unset_env_remedy: "export A B and run `mini daemon restart`, or write them into " + file }, "failed",
      `linear needs A, B, which mini was started without; export A B and run \`mini daemon restart\`, or write them into ${file}.`],
    [{ state: "failed", untrusted: true }, "failed",
      `An agent added linear, so mini won't start it until you trust it. Delete the \`agent_added\` line from ${file}; mini starts it within seconds.`],
    [{ state: "failed", unreadable: true }, "failed", `mini can't read ${file}. Fix it; mini picks it up within seconds.`],
    [{ state: "failed" }, "failed", "mini couldn't start linear. To see why, run:\n$ mini status"],
    [{ state: "disabled" }, "disabled", `linear is turned off. Delete \`enabled: false\` from ${file}; mini starts it within seconds.`],
    [{ state: "rebooting" }, "failed", "linear is in a state this page doesn't know. To see it, run:\n$ mini status"],
  ];
  for (const [fields, kind, message] of cases) {
    const server = { name: "linear", config_file: file, ...fields };
    const status = serverStatus(server);
    assert.deepEqual([status.kind, shown(status.message)], [kind, message], JSON.stringify(fields));
  }
});

test("No state's prose shows a backtick: commands and names are parts of their own", () => {
  const states = [
    { state: "ready", login_revoked: true },
    { state: "needs_auth" },
    { state: "connecting", command: "npx", command_problem: "not_on_path" },
    { state: "connecting", command: "/opt/linear-mcp", command_problem: "missing" },
    { state: "connecting", retrying: true },
    { state: "failed", missing_env: ["A"], unset_env_remedy: "export A and run `mini daemon restart`, or write it into f" },
    { state: "failed", untrusted: true },
    { state: "failed" },
    { state: "disabled" },
    { state: "rebooting" },
  ];
  for (const fields of states) {
    const { parts } = serverStatus({ name: "linear", ...fields }).message;
    assert.ok(parts.every((p) => typeof p === "string" ? !p.includes("`") : !p.code.includes("`")), JSON.stringify(parts));
  }
});

test("Every message with a command leads into it with a colon, since the page shows the command on its own line", () => {
  const states = [
    { state: "ready", login_revoked: true }, { state: "logging_in" }, { state: "connecting" },
    { state: "connecting", retrying: true }, { state: "connecting", last_error: "boom" },
    { state: "connecting", command: "npx", command_problem: "not_on_path" }, { state: "needs_auth" },
    { state: "failed" }, { state: "failed", untrusted: true }, { state: "failed", unreadable: true },
    { state: "failed", missing_env: ["A"], unset_env_remedy: "export A" }, { state: "disabled" }, { state: "rebooting" },
  ];
  const messages = [
    ...states.map((fields) => serverStatus({ name: "linear", ...fields }).message),
    ...["linear", ""].flatMap((name) => [errorMessage({ code: "session_expired" }, name), errorMessage(new TypeError("x"), name)]),
  ];
  const withCommand = messages.filter((m) => m.command);
  assert.ok(withCommand.length >= 8, `only ${withCommand.length} messages carry a command`);
  for (const m of withCommand) assert.match(shown(m), /:\n\$ /, shown(m));
});

test("serverStatus names the server file in words when the view has no path", () => {
  assert.match(shown(serverStatus({ name: "linear", state: "disabled" }).message), /from linear's server file;/);
});

test("no state's message carries agent-facing wording", () => {
  for (const state of ["logging_in", "connecting", "needs_auth", "failed", "disabled", "rebooting"]) {
    assert.doesNotMatch(shown(serverStatus({ name: "x", state }).message), /ask the user/i, state);
  }
});

test("stateLabel reads as words, and an unknown state as failed", () => {
  assert.equal(stateLabel({ name: "linear", state: "needs_auth" }), "needs login");
  assert.equal(stateLabel({ name: "linear", state: "disabled" }), "turned off");
  assert.equal(stateLabel({ name: "linear", state: "connecting", command: "npx", command_problem: "not_on_path" }), "can't start",
    "a command mini can't run must not read as connecting");
  assert.equal(stateLabel({ name: "linear", state: "rebooting" }), "failed");
});

test("pollDelay polls every state, fast while something is in progress", () => {
  assert.equal(pollDelay({ state: "connecting" }), 1000);
  assert.equal(pollDelay({ state: "logging_in" }), 1000);
  assert.equal(pollDelay({ state: "connecting", retrying: true }), 5000, "past the startup hold");
  for (const state of ["ready", "needs_auth", "failed", "disabled"]) assert.equal(pollDelay({ state }), 5000, state);
});

test("errorMessage gives an ended or unreachable page the mini config command for its server", () => {
  assert.equal(shown(errorMessage({ code: "session_expired" }, "linear")),
    "This page's session has ended. To open this page again, run:\n$ mini config linear");
  assert.equal(shown(errorMessage(new TypeError("Failed to fetch"), "linear")),
    "mini isn't reachable. It may have stopped or restarted. To open this page again, run:\n$ mini config linear");
});

test("errorMessage lists the servers when the page never learned its own", () => {
  for (const name of ["", "x`; rm -rf ~"]) {
    assert.equal(shown(errorMessage({ code: "session_expired" }, name)),
      "This page's session has ended. To open this page again, run `mini config` followed by the server's name. " +
      "To see your servers, run:\n$ mini ls", name);
  }
  assert.match(shown(errorMessage(new TypeError("Failed to fetch"), "")), /^mini isn't reachable\. It may have stopped or restarted\. .*\n\$ mini ls$/);
});

test("errorMessage shows the API's own message, and its command when it gives one", () => {
  assert.equal(shown(errorMessage(new Error("server linear not found"))), "server linear not found");
  const removed = { code: "not_found", message: "linear is no longer in mini. To see your servers, run:", command: "mini ls" };
  assert.equal(shown(errorMessage(removed)), "linear is no longer in mini. To see your servers, run:\n$ mini ls");
});

test("serverTools drops malformed entries and coerces untrusted fields to safe types", () => {
  const tools = serverTools({
    tools: [
      { name: "a", description: { html: "<b>x</b>" }, title: 7, hidden: "yes", annotations: [] },
      { title: "no name" },
      null,
      { name: "b", annotations: { title: "From annotations" }, hidden: true },
    ],
  });
  assert.deepEqual(tools.map((t) => [t.name, t.title, t.description, t.hidden]), [
    ["a", "", "", false],
    ["b", "From annotations", "", true],
  ]);
  assert.deepEqual(tools[0].annotations, {});
});

test("serverTools prefers the tool title over the annotation title", () => {
  const [tool] = serverTools({ tools: [{ name: "a", title: "Tool", annotations: { title: "Annotation" } }] });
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

test("toggled opens a closed name and closes an open one, leaving the others", () => {
  const open = toggled(new Set(["a"]), "b");
  assert.deepEqual([...open], ["a", "b"]);
  assert.deepEqual([...toggled(open, "a")], ["b"]);
});

test("schemaFields lists an enum array's allowed values", () => {
  const [field] = schemaFields({ properties: { tags: { type: "array", items: { enum: ["a", "b"] } } } });
  assert.deepEqual(field.values, ['"a"', '"b"']);
});

test("hasUnlistedFields flags schemas whose fields schemaFields can't list", () => {
  assert.equal(hasUnlistedFields({ allOf: [{ properties: { q: {} } }] }), true);
  assert.equal(hasUnlistedFields({ type: "object", additionalProperties: { type: "string" } }), true);
  assert.equal(hasUnlistedFields({ type: "object", patternProperties: { "^x": {} } }), true);
  assert.equal(hasUnlistedFields({ type: "object", properties: {}, additionalProperties: false }), false);
  assert.equal(hasUnlistedFields({ type: "object", properties: {} }), false);
});

test("schemaFields lists each property with its type, requirement, description, values and default", () => {
  const fields = schemaFields({
    type: "object",
    required: ["query"],
    properties: {
      query: { type: "string", description: "Search text" },
      state: { type: "string", enum: ["open", "closed"], default: "open" },
      limit: { type: ["integer", "null"] },
    },
  });
  assert.deepEqual(fields, [
    { name: "query", type: "string", required: true, description: "Search text", values: [], defaultValue: null },
    { name: "state", type: "string", required: false, description: "", values: ['"open"', '"closed"'], defaultValue: '"open"' },
    { name: "limit", type: "integer | null", required: false, description: "", values: [], defaultValue: null },
  ]);
});

test("schemaFields labels arrays, unions, consts and untyped properties", () => {
  const types = (properties) => schemaFields({ properties }).map((f) => f.type);
  assert.deepEqual(
    types({
      labels: { type: "array", items: { type: "string" } },
      ids: { type: "array", items: { anyOf: [{ type: "string" }, { type: "integer" }] } },
      anything: { type: "array" },
      either: { oneOf: [{ type: "string" }, { type: "null" }] },
      kind: { const: "issue" },
      choice: { enum: [1, 2] },
      ref: { $ref: "#/$defs/Address" },
      described: { allOf: [{ $ref: "#/$defs/Address" }], description: "Where to ship" },
      optional: { anyOf: [{ $ref: "#/$defs/Address" }, { type: "null" }] },
      broken: "not a schema",
    }),
    ["string[]", "(string | integer)[]", "any[]", "string | null", '"issue"', "enum", "Address", "Address", "Address | null", "any"],
  );
});

test("schemaFields stops descending into deeply nested item types", () => {
  let prop = { type: "string" };
  for (let i = 0; i < 10; i++) prop = { type: "array", items: prop };
  const [field] = schemaFields({ properties: { deep: prop } });
  assert.equal(field.type, "…[][][][][]");
});

test("schemaFields returns no fields for a schema without properties", () => {
  assert.deepEqual(schemaFields(undefined), []);
  assert.deepEqual(schemaFields({ type: "object" }), []);
  assert.deepEqual(schemaFields({ properties: ["a"] }), []);
});

test("schemaFields ignores a non-string description", () => {
  const [field] = schemaFields({ properties: { a: { type: "string", description: ["<img>"] } } });
  assert.equal(field.description, "");
});

test("previewText flattens a markdown description into one spaced line, keeping inline code", () => {
  const description = "# Delete\n\nRemoves a **branch**; see [the docs](https://x.test).\n\n- Use `list_branch` first.\n1. Then call it.";
  assert.equal(previewText(description), "Delete Removes a branch; see the docs. Use `list_branch` first. Then call it.");
  assert.equal(previewText(""), "");
});

const DEPRECATED = [
  ["Canva create-design-from-candidate", "LEGACY-ONLY — DO NOT CALL WHEN create-design IS AVAILABLE. Creates a design from a candidate returned by generate-design."],
  ["Canva generate-design", "LEGACY-ONLY — DO NOT CALL WHEN create-design IS AVAILABLE. Generates design candidates from a prompt."],
  ["Canva get-design-candidates", "LEGACY-ONLY — DO NOT CALL WHEN create-design IS AVAILABLE. Lists the candidates of a generation job."],
  ["Linear create_issue_label", "Deprecated: use `save_issue_label` instead. Creates a new issue label."],
  ["Linear create_attachment", "Deprecated fallback for tiny files only. Prefer prepare_attachment_upload and create_attachment_from_upload."],
];

const NOT_DEPRECATED = [
  ["Sentry get_issue_details", "Get details for an issue. Accepts the issue's short ID or its legacy IDs, which are numeric."],
  ["Sentry create_alert_rule", "Creates an alert rule. To change a legacy metric alert, use update_metric_monitor instead."],
  ["Supabase get_publishable_keys", "Gets the project's publishable API keys, including legacy anon keys, which still work."],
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

test("codeSpans splits backtick spans out as code and leaves a lone backtick as text", () => {
  assert.deepEqual(codeSpans("Use `save_label` now"), [
    { text: "Use ", code: false },
    { text: "save_label", code: true },
    { text: " now", code: false },
  ]);
  assert.deepEqual(codeSpans("a ` b"), [{ text: "a ` b", code: false }]);
});

test("isServerName accepts only what mini accepts as a server name", () => {
  for (const name of ["linear", "my-server", "a_b", "_private", "Neon2"]) assert.ok(isServerName(name), name);
  for (const name of ["", "a__b", "trailing_", "a b", "x`; rm -rf ~", "../etc", null]) assert.ok(!isServerName(name), String(name));
});

test("A ready server whose login was rejected needs a new login, with the same remedy as mini status", () => {
  const server = { name: "linear", state: "ready", login_revoked: true, tools: [] };
  assert.equal(serverStatus(server).kind, "needs_auth");
  assert.equal(shown(serverStatus(server).message),
    "linear needs a new login: its sign-in was rejected, so agents' calls to it fail. To log in again, run:\n$ mini auth linear");
  assert.equal(stateLabel(server), "needs login");
  assert.equal(serverStatus({ ...server, login_revoked: false }).kind, "ready");
});
