import { isSchema, type JSONSchema } from "./schema.ts";
import { isArray, isObject } from "./util.ts";

export type OtherType = "array" | "object" | "number" | "integer" | "boolean";

const OTHER_TYPES: ReadonlySet<unknown> = new Set(["array", "object", "number", "integer", "boolean"]);

const OTHER_HINTS: Record<OtherType, string> = {
  array: "a JSON list",
  object: "a JSON object",
  number: "a number",
  integer: "a whole number",
  boolean: "true or false",
};

// textUnionTypes reads a union with a plain-text branch, like DeepWiki's `string | string[]`, and returns its
// other types, null left out. It returns null for any other schema, and for a union with a branch whose type
// can't be told, since then it can't say which typed values aren't text.
export function textUnionTypes(prop: JSONSchema): OtherType[] | null {
  const types = unionTypes(prop);
  if (types === null || !types.includes("string")) return null;
  const others = types.filter((t) => t !== "string" && t !== "null");
  return others.every(isOtherType) ? [...new Set(others)] : null;
}

function isOtherType(type: unknown): type is OtherType {
  return OTHER_TYPES.has(type);
}

function unionTypes(prop: JSONSchema): readonly unknown[] | null {
  if (isArray(prop.type)) return prop.type;
  const union = prop.anyOf ?? prop.oneOf;
  if (prop.type !== undefined || !isArray(union)) return null;
  const types = union.map(branchType);
  return types.includes(undefined) ? null : types;
}

// A branch limited to some values, like an enum of strings, isn't plain text.
function branchType(branch: unknown): unknown {
  if (!isSchema(branch) || "const" in branch || "enum" in branch) return undefined;
  return typeof branch.type === "string" ? branch.type : undefined;
}

export function textUnionHint(others: readonly OtherType[]): string {
  return ["text", ...others.map((t) => OTHER_HINTS[t])].join(", or ");
}

// Typed text that reads as JSON of one of the union's other types is sent as that value; anything else,
// invalid JSON included, is sent as the text itself. A number counts only when it reads back as the same
// text, so an ID too long for a float, or 1e3, stays text instead of turning into a different number.
export function textUnionValue(text: string, others: readonly OtherType[]): unknown {
  const value = jsonValue(text);
  if (value === undefined || !others.some((t) => hasType(value, t))) return text;
  return typeof value === "number" && String(value) !== text.trim() ? text : value;
}

// textUnionText is what the field shows for a value, or null when typing that text back wouldn't send the
// same value, like the string "[1]" in a text-or-list field.
export function textUnionText(value: unknown, others: readonly OtherType[]): string | null {
  if (typeof value === "string") return textUnionValue(value, others) === value ? value : null;
  return others.some((t) => hasType(value, t)) ? JSON.stringify(value, null, 2) : null;
}

function jsonValue(text: string): unknown {
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return undefined;
  }
}

function hasType(value: unknown, type: OtherType): boolean {
  if (type === "array") return isArray(value);
  if (type === "object") return isObject(value);
  if (type === "integer") return Number.isInteger(value);
  return typeof value === type;
}
