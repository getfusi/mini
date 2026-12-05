import { test } from "vitest";
import assert from "node:assert/strict";
import { sampleArguments } from "./sample_arguments.ts";

const required = (properties) => ({ type: "object", properties, required: Object.keys(properties) });

test("sampleArguments prefers the schema's default, then const, then an example, then the first allowed value", () => {
  const args = sampleArguments(
    required({
      state: { type: "string", enum: ["open", "closed"], default: "closed" },
      kind: { const: "issue" },
      repo: { type: "string", examples: ["golang/go"] },
      sort: { type: "string", enum: ["created", "updated"] },
      limit: { type: "integer", examples: [30] },
    }),
  );
  assert.deepEqual(args, { state: "closed", kind: "issue", repo: "golang/go", sort: "created", limit: 30 });
});

test("sampleArguments takes an example only when it's one of the enum's values", () => {
  const args = sampleArguments(
    required({
      off: { type: "string", enum: ["x"], examples: ["y"] },
      on: { type: "string", enum: ["a", "b"], examples: ["z", "b"] },
    }),
  );
  assert.deepEqual(args, { off: "x", on: "b" });
});

test("sampleArguments makes up no value for an argument with only a type", () => {
  const args = sampleArguments(
    required({
      q: { type: "string" },
      n: { type: "integer", minimum: 1 },
      draft: { type: "boolean" },
      ids: { type: "array", items: { type: "string" } },
      empty: { type: "object" },
      half: { type: "object", properties: { a: { const: 1 }, b: { type: "string" } }, required: ["a", "b"] },
    }),
  );
  assert.deepEqual(args, {});
});

test("sampleArguments samples a declared format, but not one named after an object's own keys", () => {
  const args = sampleArguments(
    required({
      since: { type: "string", format: "date-time" },
      mail: { type: ["string", "null"], format: "email" },
      odd: { type: "string", format: "toString" },
      proto: { type: "string", format: "__proto__" },
    }),
  );
  assert.deepEqual(args, { since: "2026-01-01T00:00:00Z", mail: "name@example.com" });
});

test("sampleArguments fills a nested object only when each of its required properties has a value", () => {
  const args = sampleArguments(
    required({
      filter: {
        type: "object",
        properties: { team: { enum: ["eng"] }, open: { type: "boolean" } },
        required: ["team"],
      },
    }),
  );
  assert.deepEqual(args, { filter: { team: "eng" } });
});

test("sampleArguments leaves out optional arguments, mini's own __mini, and ones without a schema", () => {
  const schema = {
    properties: { q: { default: "go" }, page: { default: 1 }, __mini: { default: {} }, any: {}, odd: 7 },
    required: ["q", "__mini", "any", "odd", "missing"],
  };
  assert.deepEqual(sampleArguments(schema), { q: "go" });
});

test("sampleArguments follows local $refs and the first oneOf or anyOf branch, and stops on a cycle", () => {
  const schema = {
    $defs: {
      Owner: required({ login: { examples: ["octocat"] } }),
      Node: required({ next: { $ref: "#/$defs/Node" } }),
    },
    ...required({
      owner: { $ref: "#/$defs/Owner" },
      remote: { $ref: "https://example.com/schema.json" },
      broken: { $ref: "#/$defs/Gone" },
      id: { oneOf: [{ type: "integer", default: 7 }, { type: "string" }] },
      label: { anyOf: [{ type: "string", format: "email" }, { type: "null" }] },
      node: { $ref: "#/$defs/Node" },
    }),
  };
  assert.deepEqual(sampleArguments(schema), { owner: { login: "octocat" }, id: 7, label: "name@example.com" });
});

test("sampleArguments follows a one-part allOf, and skips one of several parts", () => {
  const args = sampleArguments(
    required({
      one: { allOf: [{ enum: ["a"] }] },
      many: { allOf: [{ enum: ["a"] }, { enum: ["b"] }] },
    }),
  );
  assert.deepEqual(args, { one: "a" });
});

test("sampleArguments of a missing, empty or non-object schema is no arguments", () => {
  for (const schema of [undefined, null, {}, { type: "object" }, "schema", { properties: [], required: "q" }]) {
    assert.deepEqual(sampleArguments(schema), {});
  }
});

test("sampleArguments keeps an argument named __proto__ as an argument", () => {
  const args = sampleArguments({ properties: { ["__proto__"]: { default: "x" } }, required: ["__proto__"] });
  assert.equal(Object.hasOwn(args, "__proto__"), true);
  assert.equal(Object.getPrototypeOf(args), Object.prototype);
});

test("sampleArguments lists arguments in the schema's order, not the required list's", () => {
  const args = sampleArguments({ properties: { a: { default: 1 }, b: { default: 2 } }, required: ["b", "a"] });
  assert.deepEqual(Object.keys(args), ["a", "b"]);
});
