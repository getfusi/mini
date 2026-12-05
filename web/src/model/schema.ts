import { isArray, isObject, text } from "./util.ts";

export interface JSONSchema {
  type?: unknown;
  enum?: unknown;
  const?: unknown;
  default?: unknown;
  examples?: unknown;
  format?: unknown;
  minimum?: unknown;
  description?: unknown;
  items?: unknown;
  properties?: unknown;
  required?: unknown;
  additionalProperties?: unknown;
  anyOf?: unknown;
  oneOf?: unknown;
  allOf?: unknown;
  $ref?: unknown;
  [keyword: string]: unknown;
}

export const isSchema: (value: unknown) => value is JSONSchema = isObject;

const MAX_TYPE_DEPTH = 4;
const MAX_REF_DEPTH = 8;
const UNLISTED = ["allOf", "anyOf", "oneOf", "$ref", "patternProperties"];

// schemaFields reads only direct properties, so these schemas can still take arguments it doesn't list.
export function hasUnlistedFields(schema: unknown): boolean {
  if (!isSchema(schema)) return false;
  const open = schema.additionalProperties !== undefined && schema.additionalProperties !== false;
  return open || UNLISTED.some((key) => key in schema);
}

export interface SchemaField {
  name: string;
  type: string;
  required: boolean;
  description: string;
  values: string[];
  defaultValue: string | null;
}

export function schemaFields(schema: unknown): SchemaField[] {
  const required = requiredNames(schema);
  return orderedProperties(schema).map(([name, prop]) => schemaField({ name, prop, root: schema }, required.has(name)));
}

// resolveRef follows a property's $ref into the tool's own schema, like Pydantic's "#/$defs/Repo", so the
// field reads as the schema it names, with keywords beside the $ref, such as its own description, winning.
// A $ref it can't follow is left as it is.
export function resolveRef(root: unknown, prop: unknown): unknown {
  let schema = prop;
  for (let depth = 0; depth < MAX_REF_DEPTH && isSchema(schema) && typeof schema.$ref === "string"; depth++) {
    const { $ref, ...beside } = schema;
    const target = localRef(root, $ref);
    if (!isSchema(target)) return schema;
    schema = { ...target, ...beside };
  }
  return schema;
}

// Only a reference into the tool's own schema can be followed offline.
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

// orderedProperties lists required properties first, each group in the schema's order, so the fields,
// the JSON view and the sample arguments all list a tool's arguments alike.
export function orderedProperties(schema: unknown): [string, unknown][] {
  if (!isSchema(schema) || !isSchema(schema.properties)) return [];
  const required = requiredNames(schema);
  const entries = Object.entries(schema.properties);
  return [...entries.filter(([n]) => required.has(n)), ...entries.filter(([n]) => !required.has(n))];
}

function requiredNames(schema: unknown): ReadonlySet<unknown> {
  return new Set(isSchema(schema) && isArray(schema.required) ? schema.required : []);
}

interface FieldSource {
  readonly name: string;
  readonly prop: unknown;
  readonly root: unknown;
}

function schemaField({ name, prop, root }: FieldSource, required: boolean): SchemaField {
  const resolved = resolveRef(root, prop);
  const p = isSchema(resolved) ? resolved : {};
  return {
    name,
    type: fieldType(prop, p),
    required,
    description: text(p.description),
    values: allowedValues(p),
    defaultValue: "default" in p ? formatValue(p.default) : null,
  };
}

// A model's name, like Repo, says more than "object" does.
function fieldType(prop: unknown, resolved: JSONSchema): string {
  const label = typeLabel(resolved, 0);
  return label === "object" && isSchema(prop) && typeof prop.$ref === "string" ? typeLabel(prop, 0) : label;
}

// An array of enum values lists them on its items.
function allowedValues(p: JSONSchema): string[] {
  const values = isArray(p.enum) ? p.enum : isSchema(p.items) && isArray(p.items.enum) ? p.items.enum : [];
  return values.map(formatValue);
}

function typeLabel(prop: unknown, depth: number): string {
  if (!isSchema(prop)) return "any";
  if (depth > MAX_TYPE_DEPTH) return "…";
  if ("const" in prop) return formatValue(prop.const);
  if (isArray(prop.type)) return prop.type.map((t) => primitiveLabel(prop, t, depth)).join(" | ");
  if (typeof prop.type === "string") return primitiveLabel(prop, prop.type, depth);
  const union = prop.anyOf ?? prop.oneOf;
  if (isArray(union)) return union.map((p) => typeLabel(p, depth + 1)).join(" | ");
  if (isArray(prop.enum)) return "enum";
  // Pydantic types a model-valued field as a $ref, wrapped in a one-element allOf when it adds a description.
  if (typeof prop.$ref === "string") return prop.$ref.split("/").pop() || "object";
  if (isArray(prop.allOf) && prop.allOf.length === 1) return typeLabel(prop.allOf[0], depth + 1);
  return "any";
}

function primitiveLabel(prop: JSONSchema, type: unknown, depth: number): string {
  if (type !== "array") return String(type);
  const item = typeLabel(prop.items, depth + 1);
  return item.includes(" | ") ? `(${item})[]` : `${item}[]`;
}

function formatValue(value: unknown): string {
  return JSON.stringify(value) ?? String(value);
}

export function formatSchema(schema: unknown): string {
  return JSON.stringify(schema, null, 2);
}
