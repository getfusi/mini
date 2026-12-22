import { errorMessage } from "./error_copy.ts";
import { message, type Message } from "./message.ts";
import { isSchema, orderedProperties, resolveRef } from "./schema.ts";
import type { CallResult } from "../api/types.ts";
import { textUnionHint, textUnionText, textUnionTypes, textUnionValue, type OtherType } from "./text_unions.ts";
import { field, isArray, isNumber, isObject, parseExactJSON, text } from "./util.ts";

export type ConfirmLevel = "none" | "confirm" | "strong";

// Only a declared readOnlyHint skips the confirmation and only a declared destructiveHint earns the
// strong warning, which wins when a tool claims both, as the page's Destructive section does.
export function confirmLevel(annotations: unknown): ConfirmLevel {
  const a = isObject(annotations) ? annotations : {};
  if (a["destructiveHint"] === true) return "strong";
  if (a["readOnlyHint"] === true) return "none";
  return "confirm";
}

export function runNote(annotations: unknown): string | null {
  const level = confirmLevel(annotations);
  if (level === "none") return null;
  if (level === "strong") return "This tool says it can delete or overwrite things, so Run asks before calling it.";
  return "This tool may change things, so Run asks before calling it.";
}

export type InputKind = "string" | "number" | "integer" | "boolean" | "enum" | "lines" | "textOrJSON" | "json";

const SCALAR_KINDS: ReadonlySet<unknown> = new Set(["string", "number", "integer", "boolean"]);

function isScalarKind(type: unknown): type is "string" | "number" | "integer" | "boolean" {
  return SCALAR_KINDS.has(type);
}

export function inputKind(prop: unknown): InputKind {
  if (!isSchema(prop)) return "json";
  if (isArray(prop.enum) && prop.enum.length > 0) return "enum";
  const others = textUnionTypes(prop);
  if (others !== null) return others.length > 0 ? "textOrJSON" : "string";
  const type = nonNullType(prop.type);
  if (isScalarKind(type)) return type;
  const items = isSchema(prop.items) ? prop.items : {};
  if (type === "array" && nonNullType(items.type) === "string" && !items.enum) return "lines";
  return "json";
}

const KIND_HINTS: Record<InputKind, string> = {
  string: "text",
  number: "number",
  integer: "whole number",
  boolean: "",
  enum: "",
  lines: "one per line",
  textOrJSON: "text",
  json: "JSON",
};

// inputHint is the greyed text an empty field shows, saying what to type without filling in a value.
export function inputHint(kind: InputKind, prop: unknown): string {
  const p = isSchema(prop) ? prop : {};
  if (kind === "string" && typeof p.format === "string") return p.format;
  if (kind === "textOrJSON") return textUnionHint(otherTypes(p));
  if ((kind === "number" || kind === "integer") && typeof p.minimum === "number") {
    return `${KIND_HINTS[kind]}, at least ${p.minimum}`;
  }
  return KIND_HINTS[kind];
}

function nonNullType(type: unknown): unknown {
  return isArray(type) ? type.find((t) => t !== "null") : type;
}

// An empty field sends no key; an empty string or null, which an upstream can tell from a missing argument,
// is sent from the JSON view.
export type Input = { state: "unset"; text: "" } | { state: "set"; text: string };
export type Inputs = Record<string, Input>;
export type Args = Record<string, unknown>;

export const UNSET: Input = { state: "unset", text: "" };
export const setTo = (text: string): Input => (text === "" ? UNSET : { state: "set", text });

export function formProps(schema: unknown): Record<string, unknown> {
  return Object.fromEntries(orderedProperties(schema).map(([name, prop]) => [name, resolveRef(schema, prop)]));
}

export const WHOLE_CALL = "";

export interface Collected {
  args: Args;
  // One plain-words error per field that won't parse, keyed by its name, or WHOLE_CALL for the whole call.
  errors: Record<string, string>;
}

// Names come from the upstream's schema, so they're collected in a Map: assigning "__proto__" to a plain
// object would set its prototype instead of adding the argument.
// Arguments only the JSON view holds come after the fields, which win if a name is in both.
export function argumentsFrom(schema: unknown, inputs: Inputs, jsonOnlyArgs: Args = {}): Collected {
  const args = new Map<string, unknown>();
  const errors = new Map<string, string>();
  for (const [name, ref] of orderedProperties(schema)) {
    const input = (Object.hasOwn(inputs, name) ? inputs[name] : undefined) ?? UNSET;
    const prop = resolveRef(schema, ref);
    if (input.state !== "set") continue;
    const parsed = parseInput(inputKind(prop), input.text, prop);
    if ("error" in parsed) errors.set(name, parsed.error);
    else args.set(name, parsed.value);
  }
  for (const [name, value] of Object.entries(jsonOnlyArgs)) if (!args.has(name)) args.set(name, value);
  return { args: Object.fromEntries(args), errors: Object.fromEntries(errors) };
}

type Parsed = { value: unknown } | { error: string };

const PARSERS: Record<InputKind, (text: string, prop: unknown) => Parsed> = {
  string: (text) => ({ value: text }),
  number: (text) => parseNumber("number", text),
  integer: (text) => parseNumber("integer", text),
  boolean: (text) => ({ value: text === "true" }),
  enum: (text, prop) => ({ value: enumValues(prop)[Number(text)] }),
  lines: (text) => ({ value: text.split("\n").filter((line) => line !== "") }),
  textOrJSON: (text, prop) => ({ value: textUnionValue(text, otherTypes(prop)) }),
  json: (text) => parseJSONInput(text),
};

function parseInput(kind: InputKind, text: string, prop: unknown): Parsed {
  return PARSERS[kind](text, prop);
}

function parseNumber(kind: "number" | "integer", text: string): Parsed {
  const n = Number(text);
  if (text.trim() === "" || !Number.isFinite(n)) return { error: "Enter a number." };
  if (kind === "integer" && !Number.isInteger(n)) return { error: "Enter a whole number." };
  return { value: parseJSON(text) ?? n };
}

function parseJSONInput(text: string): Parsed {
  try {
    return { value: parseExactJSON(text) };
  } catch {
    return { error: "This isn't valid JSON." };
  }
}

function otherTypes(prop: unknown): readonly OtherType[] {
  return (isSchema(prop) ? textUnionTypes(prop) : null) ?? [];
}

function enumValues(prop: unknown): readonly unknown[] {
  return isSchema(prop) && isArray(prop.enum) ? prop.enum : [];
}

// inputsFrom reads arguments back into the form, so the form and the JSON view stay in sync. A value
// its field can't hold, like an enum value off the list, or one an empty field would show as not sent,
// like null or "", stays in extra and is sent unchanged.
export function inputsFrom(schema: unknown, args: unknown): { inputs: Inputs; extra: Args } {
  const props = formProps(schema);
  const inputs = new Map<string, Input>();
  const extra = new Map<string, unknown>();
  for (const [name, value] of Object.entries(isObject(args) ? args : {})) {
    const hasField = Object.hasOwn(props, name);
    const fieldText = hasField && value !== null ? textFor(inputKind(props[name]), value, props[name]) : null;
    if (fieldText) inputs.set(name, setTo(fieldText));
    else extra.set(name, value);
  }
  return { inputs: Object.fromEntries(inputs), extra: Object.fromEntries(extra) };
}

// null means the field can't hold it.
const FIELD_TEXT: Record<InputKind, (value: unknown, prop: unknown) => string | null> = {
  string: (value) => (typeof value === "string" ? value : null),
  number: (value) => (isNumber(value) ? JSON.stringify(value) : null),
  integer: (value) =>
    isNumber(value) && Number.isInteger(Number(JSON.stringify(value))) ? JSON.stringify(value) : null,
  boolean: (value) => (typeof value === "boolean" ? String(value) : null),
  enum: (value, prop) => (enumIndex(prop, value) >= 0 ? String(enumIndex(prop, value)) : null),
  lines: (value) => (isLines(value) ? value.join("\n") : null),
  textOrJSON: (value, prop) => textUnionText(value, otherTypes(prop)),
  json: (value) => JSON.stringify(value, null, 2),
};

function textFor(kind: InputKind, value: unknown, prop: unknown): string | null {
  return FIELD_TEXT[kind](value, prop);
}

function isLines(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((v) => typeof v === "string" && v !== "" && !v.includes("\n"));
}

function enumIndex(prop: unknown, value: unknown): number {
  return enumValues(prop).findIndex((v) => JSON.stringify(v) === JSON.stringify(value));
}

// withRequired adds an error for each required argument that won't be sent: on its field in the form,
// or as one line in the JSON view or for a name the form has no field for.
export function withRequired(schema: unknown, collected: Collected, { byField }: { byField: boolean }): Collected {
  const names = isSchema(schema) && isArray(schema.required) ? schema.required : [];
  const missing = names.filter(
    (n): n is string =>
      typeof n === "string" && !Object.hasOwn(collected.args, n) && !Object.hasOwn(collected.errors, n),
  );
  if (missing.length === 0) return collected;
  const errors = new Map(Object.entries(collected.errors));
  const fields = formProps(schema);
  const unplaced = missing.filter((n) => !(byField && Object.hasOwn(fields, n)));
  for (const n of missing) if (!unplaced.includes(n)) errors.set(n, `${n} is required.`);
  if (unplaced.length > 0) errors.set(WHOLE_CALL, `Add ${unplaced.join(", ")}: required.`);
  return { ...collected, errors: Object.fromEntries(errors) };
}

export type CallPlan = { phase: "invalid" } | { phase: "running"; args: Args } | { phase: "confirming"; args: Args };

// planCall decides what Run does: a field that won't parse stops it, a tool not declared read-only
// waits for a confirmation, and a read-only one runs.
export function planCall(annotations: unknown, collected: Collected): CallPlan {
  if (Object.keys(collected.errors).length > 0) return { phase: "invalid" };
  const { args } = collected;
  return confirmLevel(annotations) === "none" ? { phase: "running", args } : { phase: "confirming", args };
}

// parseArgumentsJSON reads the JSON view: the call takes an object, so anything else is an error.
export function parseArgumentsJSON(text: string): { args: Args } | { error: string } {
  if (text.trim() === "") return { args: {} };
  try {
    const args = parseExactJSON(text);
    if (isObject(args)) return { args };
  } catch {
    return { error: "This isn't valid JSON." };
  }
  return { error: 'Arguments are a JSON object, like {"owner": "golang"}.' };
}

// trimNotice finds the __mini notice where mini puts it: a key on the result object, the last
// element of a result list, or a JSON text block, which other blocks such as an image may follow.
export function trimNotice(result: unknown): Record<string, unknown> | null {
  if (!isObject(result)) return null;
  const sc = result["structuredContent"];
  if (isObject(sc) && isObject(sc["__mini"])) return sc["__mini"];
  const last: unknown = isArray(sc) ? sc.at(-1) : undefined;
  if (isObject(last) && isObject(last["__mini"])) return last["__mini"];
  const blocks = isArray(result["content"]) ? result["content"] : [];
  return blocks.map((b) => (field(b, "type") === "text" ? noticeIn(field(b, "text")) : null)).findLast(Boolean) ?? null;
}

function noticeIn(text: unknown): Record<string, unknown> | null {
  const parsed = typeof text === "string" ? parseJSON(text) : undefined;
  const notice = field(parsed, "__mini");
  return isObject(notice) ? notice : null;
}

export function tokenLine(
  { raw_tokens: raw, agent_tokens: agent }: Pick<CallResult, "raw_tokens" | "agent_tokens">,
  { trimmed }: { trimmed: boolean },
): string {
  const sent = `The server sent ≈ ${raw} tokens`;
  if (!trimmed && agent === raw) return `${sent}; an agent gets the same, nothing was trimmed.`;
  if (!(raw > 0) || agent >= raw) return `${sent}; an agent gets ≈ ${agent}.`;
  const saved = Math.round((1 - agent / raw) * 100);
  return `${sent}; an agent gets ≈ ${agent} (${saved}% less).`;
}

export interface ResultPart {
  label: string;
  text: string;
}

// resultParts lays a result out to read: a JSON text block, which an agent gets as one escaped
// string, is shown parsed.
export function resultParts(result: unknown): ResultPart[] {
  if (!isObject(result)) return [{ label: "result", text: JSON.stringify(result, null, 2) }];
  const parts: ResultPart[] = [];
  const sc = result["structuredContent"];
  if (sc !== undefined) parts.push({ label: "structured content", text: JSON.stringify(sc, null, 2) });
  for (const block of isArray(result["content"]) ? result["content"] : []) parts.push(blockPart(block));
  return parts;
}

function blockPart(block: unknown): ResultPart {
  const type = field(block, "type");
  const blockText = field(block, "text");
  if (type !== "text" || typeof blockText !== "string") {
    return { label: `${typeof type === "string" ? type : "unknown"} block`, text: JSON.stringify(block, null, 2) };
  }
  const parsed = parseJSON(blockText);
  if (isObject(parsed) || Array.isArray(parsed)) {
    return { label: "text block, shown parsed", text: JSON.stringify(parsed, null, 2) };
  }
  return { label: "text block", text: blockText };
}

function parseJSON(text: string): unknown {
  try {
    return parseExactJSON(text);
  } catch {
    return undefined;
  }
}

export interface CalledTool {
  tool: string;
  server: string;
}

export function callErrorMessage(err: unknown, { tool, server }: CalledTool): Message {
  if (field(err, "name") === "AbortError") {
    return message(`Cancelled. ${tool} may already have run on the server; check before running it again.`);
  }
  if (field(err, "code") === "session_expired" || err instanceof TypeError || field(err, "command")) {
    return errorMessage(err, server);
  }
  if (field(err, "code") === "not_found") {
    return message(`${text(field(err, "message")) || `${tool} is gone`}. Reload the page to see what's offered now.`);
  }
  return message(`The call didn't complete: ${text(field(err, "message")) || "no reason given"}.`);
}
