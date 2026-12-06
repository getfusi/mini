import { test } from "vitest";
import assert from "node:assert/strict";
import { hasUnlistedFields, resolveRef, schemaFields } from "./schema.ts";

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
    {
      name: "state",
      type: "string",
      required: false,
      description: "",
      values: ['"open"', '"closed"'],
      defaultValue: '"open"',
    },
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
    [
      "string[]",
      "(string | integer)[]",
      "any[]",
      "string | null",
      '"issue"',
      "enum",
      "Address",
      "Address",
      "Address | null",
      "any",
    ],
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

test("schemaFields lists required fields first, each group in the schema's order", () => {
  const fields = schemaFields({
    properties: { a: {}, b: {}, c: {}, d: {} },
    required: ["d", "b"],
  });
  assert.deepEqual(
    fields.map((f) => f.name),
    ["b", "d", "a", "c"],
  );
});

test("resolveRef reads a local $ref as its definition, with keywords beside the $ref winning, and leaves another as it is", () => {
  const remote = { $ref: "https://example.com/repo.json" };
  const root = {
    properties: { repo: { $ref: "#/$defs/Repo", description: "Where to look." }, remote },
    $defs: { Repo: { type: "string", description: "A GitHub repository." } },
  };
  assert.deepEqual(resolveRef(root, root.properties.repo), { type: "string", description: "Where to look." });
  assert.deepEqual(resolveRef(root, remote), remote);
});
