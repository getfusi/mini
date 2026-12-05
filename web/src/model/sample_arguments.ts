import type { Args } from "./invoke.ts";
import { isSchema, type JSONSchema } from "./schema.ts";
import { isArray, isObject } from "./util.ts";

// Deep enough for the nested objects tools take, shallow enough to end a $ref that refers to itself.
const MAX_DEPTH = 6;

// A sample in the format a string declares shows the user what to type, where "" would only fail.
const FORMAT_SAMPLES: Readonly<Record<string, string>> = {
  date: "2026-01-01",
  "date-time": "2026-01-01T00:00:00Z",
  email: "name@example.com",
  uri: "https://example.com",
  url: "https://example.com",
  uuid: "00000000-0000-0000-0000-000000000000",
};

// sampleArguments gives each required argument a value to edit: the schema's own default, example or first
// allowed value, else a placeholder for its type. Optional arguments are left out, since a placeholder such
// as a limit of 0 or an empty filter would change what the call does. An argument the schema doesn't type
// well enough is left out too, so Run still says it's required.
export function sampleArguments(schema: unknown): Args {
  const sample = sampleObject({ root: schema, depth: 0 }, isSchema(schema) ? schema : {});
  const { __mini: _, ...args } = sample;
  return args;
}

interface Walk {
  readonly root: unknown;
  readonly depth: number;
}

// Names come from the upstream's schema, so they're collected in a Map: assigning "__proto__" to a plain
// object would set its prototype instead of adding the argument.
function sampleObject(walk: Walk, schema: JSONSchema): Args {
  const props = isObject(schema.properties) ? schema.properties : {};
  const required = isArray(schema.required) ? schema.required : [];
  const sample = new Map<string, unknown>();
  for (const name of required) {
    if (typeof name !== "string" || !Object.hasOwn(props, name)) continue;
    const value = sampleValue({ root: walk.root, depth: walk.depth + 1 }, props[name]);
    if (value !== undefined) sample.set(name, value);
  }
  return Object.fromEntries(sample);
}

function sampleValue(walk: Walk, prop: unknown): unknown {
  const schema = resolved(walk, prop);
  if (schema === undefined) return undefined;
  if ("default" in schema) return schema.default;
  if ("const" in schema) return schema.const;
  const listed = isArray(schema.examples) ? schema.examples : isArray(schema.enum) ? schema.enum : [];
  if (listed.length > 0) return listed[0];
  const branches = schema.oneOf ?? schema.anyOf ?? schema.allOf;
  if (isArray(branches)) return sampleValue({ ...walk, depth: walk.depth + 1 }, branches[0]);
  return typePlaceholder(walk, schema);
}

function resolved(walk: Walk, prop: unknown): JSONSchema | undefined {
  if (walk.depth > MAX_DEPTH || !isSchema(prop)) return undefined;
  if (typeof prop.$ref !== "string") return prop;
  return resolved({ ...walk, depth: walk.depth + 1 }, localRef(walk.root, prop.$ref));
}

// Only a reference into the tool's own schema, like Pydantic's "#/$defs/Model", can be followed offline.
function localRef(root: unknown, ref: string): unknown {
  if (!ref.startsWith("#")) return undefined;
  const tokens = ref.slice(1).split("/").slice(1);
  let node = root;
  for (const token of tokens.map((t) => t.replaceAll("~1", "/").replaceAll("~0", "~"))) {
    if (!isObject(node) || !Object.hasOwn(node, token)) return undefined;
    node = node[token];
  }
  return node;
}

function typePlaceholder(walk: Walk, schema: JSONSchema): unknown {
  const type = isArray(schema.type) ? schema.type.find((t) => t !== "null") : schema.type;
  if (type === "string") return typeof schema.format === "string" ? (FORMAT_SAMPLES[schema.format] ?? "") : "";
  if (type === "integer") return Math.ceil(lowest(schema));
  if (type === "number") return lowest(schema);
  if (type === "boolean") return false;
  if (type === "array") return [];
  if (type === "object" || (type === undefined && isObject(schema.properties))) return sampleObject(walk, schema);
  return undefined;
}

function lowest(schema: JSONSchema): number {
  if (typeof schema.minimum === "number") return schema.minimum;
  if (typeof schema.exclusiveMinimum === "number") return schema.exclusiveMinimum + 1;
  return 0;
}
