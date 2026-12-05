import type { Args } from "./invoke.ts";
import { isSchema, type JSONSchema } from "./schema.ts";
import { isArray, isObject } from "./util.ts";

// Deep enough for the nested objects tools take, shallow enough to end a $ref that refers to itself.
const MAX_DEPTH = 6;

// A sample in a declared format is a valid value that shows what to type.
const FORMAT_SAMPLES: ReadonlyMap<unknown, string> = new Map([
  ["date", "2026-01-01"],
  ["date-time", "2026-01-01T00:00:00Z"],
  ["email", "name@example.com"],
  ["uri", "https://example.com"],
  ["url", "https://example.com"],
  ["uuid", "00000000-0000-0000-0000-000000000000"],
]);

// sampleArguments fills in each required argument whose schema supplies a value: its default, const,
// example or first allowed value, or a sample in its declared format. An argument with only a type is left
// out, so Run still says it's required rather than sending a made-up "" or 0, and so are optional ones,
// since even a supplied value would change what the call does.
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
  const listed = listedValue(schema);
  if (listed.found) return listed.value;
  const branch = firstBranch(schema);
  if (branch !== undefined) return sampleValue({ ...walk, depth: walk.depth + 1 }, branch);
  if (FORMAT_SAMPLES.has(schema.format)) return FORMAT_SAMPLES.get(schema.format);
  return nestedObject(walk, schema);
}

// An example off the enum's list wouldn't fit the field, which offers only the enum's values.
function listedValue(schema: JSONSchema): { found: boolean; value?: unknown } {
  const allowed = isArray(schema.enum) ? schema.enum : null;
  const examples = isArray(schema.examples) ? schema.examples : [];
  const fits = (v: unknown): boolean =>
    allowed === null || allowed.some((a) => JSON.stringify(a) === JSON.stringify(v));
  const example = examples.find(fits);
  if (example !== undefined) return { found: true, value: example };
  if (allowed !== null && allowed.length > 0) return { found: true, value: allowed[0] };
  return { found: false };
}

// An allOf of several parts constrains one value from each part, so no single part's sample would do.
function firstBranch(schema: JSONSchema): unknown {
  const union = schema.oneOf ?? schema.anyOf;
  if (isArray(union)) return union[0];
  return isArray(schema.allOf) && schema.allOf.length === 1 ? schema.allOf[0] : undefined;
}

// An object is filled in only when each of its required properties has a supplied value, so no part is made up.
function nestedObject(walk: Walk, schema: JSONSchema): Args | undefined {
  const required = isArray(schema.required) ? schema.required : [];
  if (!isObject(schema.properties) || required.length === 0) return undefined;
  const sample = sampleObject(walk, schema);
  return required.every((n) => typeof n === "string" && Object.hasOwn(sample, n)) ? sample : undefined;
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
