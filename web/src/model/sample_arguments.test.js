import { test } from "vitest";
import assert from "node:assert/strict";
import { sampleArguments } from "./sample_arguments.ts";

const required = (properties) => ({ type: "object", properties, required: Object.keys(properties) });

test("sampleArguments prefers the schema's default, then const, then its first example or allowed value", () => {
  const args = sampleArguments(
    required({
      state: { type: "string", enum: ["open", "closed"], default: "closed" },
      kind: { const: "issue" },
      repo: { type: "string", examples: ["golang/go"], enum: ["x"] },
      sort: { type: "string", enum: ["created", "updated"] },
    }),
  );
  assert.deepEqual(args, { state: "closed", kind: "issue", repo: "golang/go", sort: "created" });
});

test("sampleArguments gives each type a placeholder, and a nested object its required properties", () => {
  const args = sampleArguments(
    required({
      q: { type: "string" },
      since: { type: "string", format: "date-time" },
      limit: { type: "integer", minimum: 1.5 },
      ratio: { type: "number", exclusiveMinimum: 0 },
      draft: { type: ["boolean", "null"] },
      ids: { type: "array", items: { type: "string" } },
      filter: {
        type: "object",
        properties: { team: { type: "string" }, open: { type: "boolean" } },
        required: ["team"],
      },
    }),
  );
  assert.deepEqual(args, {
    q: "",
    since: "2026-01-01T00:00:00Z",
    limit: 2,
    ratio: 1,
    draft: false,
    ids: [],
    filter: { team: "" },
  });
});

test("sampleArguments leaves out optional arguments, mini's own __mini, and ones it can't type", () => {
  const schema = {
    properties: { q: { type: "string" }, page: { type: "integer" }, __mini: { type: "object" }, any: {}, odd: 7 },
    required: ["q", "__mini", "any", "odd", "missing"],
  };
  assert.deepEqual(sampleArguments(schema), { q: "" });
});

test("sampleArguments follows local $refs and the first oneOf or anyOf branch, and stops on a cycle", () => {
  const schema = {
    $defs: { Owner: required({ login: { type: "string" } }), Node: required({ next: { $ref: "#/$defs/Node" } }) },
    ...required({
      owner: { $ref: "#/$defs/Owner" },
      remote: { $ref: "https://example.com/schema.json" },
      broken: { $ref: "#/$defs/Gone" },
      id: { oneOf: [{ type: "integer" }, { type: "string" }] },
      label: { anyOf: [{ type: "string", format: "email" }, { type: "null" }] },
      node: { $ref: "#/$defs/Node" },
    }),
  };
  const args = sampleArguments(schema);
  assert.deepEqual(Object.keys(args), ["owner", "id", "label", "node"]);
  assert.deepEqual(args.owner, { login: "" });
  assert.equal(args.id, 0);
  assert.equal(args.label, "name@example.com");
});

test("sampleArguments of a missing, empty or non-object schema is no arguments", () => {
  for (const schema of [undefined, null, {}, { type: "object" }, "schema", { properties: [], required: "q" }]) {
    assert.deepEqual(sampleArguments(schema), {});
  }
});

test("sampleArguments keeps an argument named __proto__ as an argument", () => {
  const args = sampleArguments({ properties: { ["__proto__"]: { type: "string" } }, required: ["__proto__"] });
  assert.equal(Object.hasOwn(args, "__proto__"), true);
  assert.equal(Object.getPrototypeOf(args), Object.prototype);
});
