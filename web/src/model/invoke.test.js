import { onTestFinished, test, vi } from "vitest";
import assert from "node:assert/strict";
import {
  argumentsFrom,
  resultParts,
  runNote,
  withRequired,
  callErrorMessage,
  confirmLevel,
  inputHint,
  inputKind,
  inputsFrom,
  parseArgumentsJSON,
  planCall,
  setTo,
  tokenLine,
  trimNotice,
} from "./invoke.ts";
import { messageText } from "../testing/message_text.ts";
import { parseExactJSON } from "./util.ts";

const schema = {
  properties: {
    q: { type: "string" },
    note: { type: ["string", "null"] },
    limit: { type: "integer" },
    ratio: { type: "number" },
    open: { type: "boolean" },
    state: { enum: ["open", "closed"] },
    labels: { type: "array", items: { type: "string" } },
    filter: { type: "object" },
  },
};

test("confirmLevel runs read-only tools at once and warns strongly only for a declared destructive tool", () => {
  assert.equal(confirmLevel({ readOnlyHint: true }), "none");
  assert.equal(
    confirmLevel({ readOnlyHint: true, destructiveHint: true }),
    "strong",
    "a destructive claim wins, as in the sections",
  );
  assert.equal(confirmLevel({ destructiveHint: true }), "strong");
  assert.equal(confirmLevel({}), "confirm", "undeclared, MCP's default may modify");
  assert.equal(confirmLevel(undefined), "confirm");
  assert.equal(confirmLevel({ readOnlyHint: "true" }), "confirm", "only a real true counts");
});

test("argumentsFrom parses each kind of field, and an emptied field sends no key", () => {
  const inputs = {
    q: setTo(""),
    limit: setTo("20"),
    open: setTo("false"),
    state: setTo("1"),
    labels: setTo("bug\n\nui"),
    filter: setTo('{"a": 1}'),
  };
  const { args, errors } = argumentsFrom(schema, inputs);
  assert.deepEqual(errors, {});
  assert.deepEqual(
    args,
    {
      limit: 20,
      open: false,
      state: "closed",
      labels: ["bug", "ui"],
      filter: { a: 1 },
    },
    "an unset field sends no key",
  );
});

test("argumentsFrom names what's wrong with a field in plain words", () => {
  const { errors } = argumentsFrom(schema, { limit: setTo("2.5"), filter: setTo("{nope") });
  assert.deepEqual(errors, { limit: "Enter a whole number.", filter: "This isn't valid JSON." });
});

test("the form and the JSON view round-trip, keeping what no field holds, empty text and null included", () => {
  const ratio = parseExactJSON("12345678901234567890.5");
  const args = { q: "", note: null, limit: 3, ratio, state: "open", labels: ["a"], filter: { b: [1] }, extra: true };
  const { inputs, extra } = inputsFrom(schema, args);
  assert.deepEqual(extra, { q: "", note: null, extra: true });
  assert.deepEqual(argumentsFrom(schema, inputs, extra).args, args);
});

test("a browser without JSON.rawJSON reads numbers as JSON.parse does", () => {
  const { parse, stringify } = JSON;
  onTestFinished(() => vi.unstubAllGlobals());
  vi.stubGlobal("JSON", { parse: (text, reviver) => parse(text, (key, value) => reviver(key, value)), stringify });
  const { args } = parseArgumentsJSON('{"limit": 9007199254740993, "ratio": 2.5, "filter": {"b": [1]}}');
  const { inputs, extra } = inputsFrom(schema, args);
  assert.deepEqual(extra, {});
  assert.deepEqual(argumentsFrom(schema, inputs).args, { limit: 9007199254740992, ratio: 2.5, filter: { b: [1] } });
});

test("parseArgumentsJSON takes an object and says what it wants otherwise", () => {
  assert.deepEqual(parseArgumentsJSON("  "), { args: {} });
  assert.deepEqual(parseArgumentsJSON('{"a":1}'), { args: { a: 1 } });
  assert.match(parseArgumentsJSON("[1]").error, /JSON object/);
  assert.equal(parseArgumentsJSON("{").error, "This isn't valid JSON.");
});

test("trimNotice finds mini's notice wherever it puts it", () => {
  const notice = { msg: "Response filtered.", file: "preview" };
  assert.deepEqual(trimNotice({ structuredContent: { items: [], __mini: notice } }), notice);
  assert.deepEqual(trimNotice({ structuredContent: [{ a: 1 }, { __mini: notice }] }), notice);
  assert.deepEqual(
    trimNotice({
      content: [
        { type: "text", text: "hi" },
        { type: "text", text: JSON.stringify({ __mini: notice }) },
      ],
    }),
    notice,
  );
  const notJSON = { type: "text", text: "not json" };
  assert.deepEqual(
    trimNotice({ content: [{ type: "text", text: JSON.stringify({ __mini: notice }) }, { type: "image" }] }),
    notice,
  );
  assert.equal(trimNotice({ content: [notJSON] }), null);
});

test("tokenLine compares what the server sent with what an agent gets", () => {
  const cut = { trimmed: true };
  assert.equal(
    tokenLine({ raw_tokens: 1000, agent_tokens: 250 }, cut),
    "The server sent ≈ 1000 tokens; an agent gets ≈ 250 (75% less).",
  );
  assert.equal(
    tokenLine({ raw_tokens: 40, agent_tokens: 40 }, { trimmed: false }),
    "The server sent ≈ 40 tokens; an agent gets the same, nothing was trimmed.",
  );
  assert.equal(
    tokenLine({ raw_tokens: 40, agent_tokens: 40 }, cut),
    "The server sent ≈ 40 tokens; an agent gets ≈ 40.",
    "a cut that saves no tokens still isn't 'nothing'",
  );
  assert.equal(
    tokenLine({ raw_tokens: 40, agent_tokens: 44 }, { trimmed: false }),
    "The server sent ≈ 40 tokens; an agent gets ≈ 44.",
  );
});

test("withRequired stops a call that would leave out a required argument, on its field or in one line", () => {
  const s = { properties: { id: { type: "string" }, n: { type: "integer" } }, required: ["id", "n", "scope"] };
  const sent = { args: { n: null }, errors: {} };
  assert.deepEqual(
    withRequired(s, sent, { byField: true }).errors,
    { id: "id is required.", "": "Add scope: required." },
    "null counts as sent",
  );
  assert.deepEqual(withRequired(s, sent, { byField: false }).errors, { "": "Add id, scope: required." });
  const typo = { args: {}, errors: { n: "Enter a number." } };
  assert.equal(withRequired(s, typo, { byField: true }).errors.n, "Enter a number.", "a field's own error stays");
  assert.deepEqual(withRequired({ properties: {} }, { args: {}, errors: {} }, { byField: true }).errors, {});
  assert.deepEqual(withRequired({ required: ["toString"] }, { args: {}, errors: {} }, { byField: false }).errors, {
    "": "Add toString: required.",
  });
});

test("resultParts shows a JSON text block parsed and leaves other blocks as they are", () => {
  const result = {
    structuredContent: { a: 1 },
    content: [
      { type: "text", text: '{"b":[1]}' },
      { type: "text", text: "plain" },
      { type: "text", text: "5" },
      { type: "image", data: "x" },
    ],
  };
  assert.deepEqual(
    resultParts(result).map((p) => p.label),
    ["structured content", "text block, shown parsed", "text block", "text block", "image block"],
  );
  assert.equal(resultParts(result)[1].text, '{\n  "b": [\n    1\n  ]\n}');
});

test("runNote says in plain words why Run asks first, unless the tool is read-only", () => {
  assert.equal(runNote({ readOnlyHint: true }), null);
  assert.equal(runNote({}), "This tool may change things, so Run asks before calling it.");
  assert.equal(runNote({ destructiveHint: false }), "This tool may change things, so Run asks before calling it.");
  assert.equal(
    runNote({ destructiveHint: true }),
    "This tool says it can delete or overwrite things, so Run asks before calling it.",
  );
});

test("callErrorMessage turns each failure into words", () => {
  const at = { tool: "drop", server: "linear" };
  const said = (err) => messageText(callErrorMessage(err, at));
  assert.match(said({ name: "AbortError" }), /Cancelled\. drop may already have run/);
  assert.match(said({ code: "not_found", message: 'linear offers no tool "drop"' }), /Reload the page/);
  assert.match(said(new TypeError("fetch failed")), /\$ mini config linear$/, "the page's own unreachable text");
  assert.match(said({ code: "session_expired" }), /session has ended.*\$ mini config linear$/s);
  assert.equal(
    said({ code: "not_found", message: "linear is no longer in mini. To see your servers, run:", command: "mini ls" }),
    "linear is no longer in mini. To see your servers, run:\n$ mini ls",
  );
  assert.equal(said({ code: "call_failed", message: "timed out" }), "The call didn't complete: timed out.");
});

test("planCall runs a read-only tool, waits for a confirmation otherwise, and stops on a bad field", () => {
  const ok = { args: { q: "x" }, errors: {} };
  assert.deepEqual(planCall({ readOnlyHint: true }, ok), { phase: "running", args: { q: "x" } });
  assert.deepEqual(
    planCall({}, ok),
    { phase: "confirming", args: { q: "x" } },
    "the confirmation shows the args it will run",
  );
  assert.deepEqual(planCall({ destructiveHint: true }, ok), { phase: "confirming", args: { q: "x" } });
  assert.deepEqual(planCall({ readOnlyHint: true }, { args: {}, errors: { limit: "Enter a number." } }), {
    phase: "invalid",
  });
});

test("inputsFrom keeps a value its field can't hold, so the call sends it unchanged", () => {
  const args = { state: "OPEN", open: "yes", q: 5, labels: [1, 2], limit: 1.5 };
  const { inputs, extra } = inputsFrom(schema, args);
  assert.deepEqual(inputs, {});
  assert.deepEqual(extra, args);
  assert.deepEqual(argumentsFrom(schema, inputs, extra).args, args);
});

test("an argument named like an Object property is sent, not mistaken for a field", () => {
  const { inputs, extra } = inputsFrom(schema, { constructor: 1, toString: "x" });
  assert.deepEqual(inputs, {});
  assert.deepEqual(argumentsFrom(schema, inputs, extra).args, { constructor: 1, toString: "x" });
});

test("an argument named __proto__ is sent as an argument, not taken as the object's prototype", () => {
  const schema = JSON.parse('{"properties": {"__proto__": {"type": "string"}}, "required": ["__proto__"]}');
  const { args } = argumentsFrom(schema, JSON.parse('{"__proto__": {"state": "set", "text": "x"}}'));
  assert.equal(JSON.stringify(args), '{"__proto__":"x"}');
  assert.equal(Object.getPrototypeOf(args), Object.prototype);
  const missing = withRequired(schema, argumentsFrom(schema, {}), { byField: true });
  assert.equal(JSON.stringify(missing.errors), '{"__proto__":"__proto__ is required."}');
  const { inputs } = inputsFrom(schema, JSON.parse('{"__proto__": "y"}'));
  assert.deepEqual(Object.entries(inputs), [["__proto__", { state: "set", text: "y" }]]);
});

test("argumentsFrom puts required arguments first, then optional ones, then what only the JSON view holds", () => {
  const ordered = { properties: { opt: { type: "string" }, req: { type: "string" } }, required: ["req"] };
  const { args } = argumentsFrom(ordered, { opt: setTo("o"), req: setTo("r") }, { extra: 1, req: "old" });
  assert.deepEqual(Object.entries(args), [
    ["req", "r"],
    ["opt", "o"],
    ["extra", 1],
  ]);
});

test("a field that takes text or a list sends typed text as text and a JSON list as the list", () => {
  const repoName = { anyOf: [{ type: "string" }, { type: "array", items: { type: "string" } }] };
  const wiki = { properties: { repoName } };
  assert.equal(inputKind(repoName), "textOrJSON");
  assert.equal(inputHint("textOrJSON", repoName), "text, or a JSON list");
  const send = (text) => argumentsFrom(wiki, { repoName: setTo(text) });
  assert.deepEqual(send("getfusi/mini"), { args: { repoName: "getfusi/mini" }, errors: {} });
  assert.deepEqual(send('["getfusi/mini", "golang/go"]').args, { repoName: ["getfusi/mini", "golang/go"] });
  assert.deepEqual(send('{"a": 1}').args, { repoName: '{"a": 1}' }, "JSON of a type the union lacks is text");
  assert.deepEqual(send("[getfusi").args, { repoName: "[getfusi" }, "text that isn't JSON is sent as typed");
});

test("the form and the JSON view round-trip a text-or-list field, keeping text that would read as a list", () => {
  const wiki = { properties: { repoName: { oneOf: [{ type: "string" }, { type: "array" }] } } };
  for (const args of [{ repoName: "getfusi/mini" }, { repoName: ["a", "b"] }]) {
    const { inputs, extra } = inputsFrom(wiki, args);
    assert.deepEqual(extra, {});
    assert.deepEqual(argumentsFrom(wiki, inputs, extra).args, args);
  }
  const held = inputsFrom(wiki, { repoName: '["a"]' });
  assert.deepEqual(held, { inputs: {}, extra: { repoName: '["a"]' } }, "typing it back would send a list");
});

test("a text-or-number field sends a number only when it reads back as the typed text", () => {
  const send = (type, text) => argumentsFrom({ properties: { id: { type: ["string", type] } } }, { id: setTo(text) });
  for (const type of ["number", "integer"]) {
    assert.deepEqual(send(type, "42").args, { id: 42 });
    assert.deepEqual(send(type, " 42 ").args, { id: 42 }, "surrounding spaces don't make it text");
    const snowflake = "1234567890123456789012";
    assert.deepEqual(send(type, snowflake).args, { id: snowflake }, "an ID a float would round stays text");
    assert.deepEqual(send(type, "1e3").args, { id: "1e3" }, "exponent notation stays text");
  }
  assert.deepEqual(send("number", "2.5").args, { id: 2.5 });
  assert.deepEqual(send("number", "2.50").args, { id: "2.50" });
});

test("a union without a plain-text branch still takes JSON, and text-or-null is a text field", () => {
  const limit = { anyOf: [{ type: "integer" }, { type: "array" }] };
  assert.equal(inputKind(limit), "json");
  assert.deepEqual(argumentsFrom({ properties: { limit } }, { limit: setTo("ten") }).errors, {
    limit: "This isn't valid JSON.",
  });
  assert.equal(inputKind({ anyOf: [{ type: "string", enum: ["a"] }, { type: "array" }] }), "json");
  assert.equal(inputKind({ anyOf: [{ type: "string" }, { $ref: "#/$defs/Repo" }] }), "json");
  assert.equal(inputKind({ anyOf: [{ type: "string" }, { type: "null" }] }), "string");
  assert.equal(inputKind({ type: ["string", "number"] }), "textOrJSON");
});
