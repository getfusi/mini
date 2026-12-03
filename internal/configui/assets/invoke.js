import { errorMessage, message } from "./model.js";

// Only a declared readOnlyHint skips the confirmation and only a declared destructiveHint earns the
// strong warning, which wins when a tool claims both, as the page's Destructive section does.
export function confirmLevel(annotations) {
  const a = isObject(annotations) ? annotations : {};
  if (a.destructiveHint === true) return "strong";
  if (a.readOnlyHint === true) return "none";
  return "confirm";
}

export function runNote(annotations) {
  const level = confirmLevel(annotations);
  if (level === "none") return null;
  if (level === "strong") return "This tool says it can delete or overwrite things, so Run asks before calling it.";
  return "This tool may change things, so Run asks before calling it.";
}

export function inputKind(prop) {
  if (!isObject(prop)) return "json";
  if (Array.isArray(prop.enum) && prop.enum.length > 0) return "enum";
  const type = nonNullType(prop.type);
  if (["string", "number", "integer", "boolean"].includes(type)) return type;
  if (type === "array" && nonNullType(prop.items?.type) === "string" && !prop.items?.enum) return "lines";
  return "json";
}

export function nullable(prop) {
  return isObject(prop) && Array.isArray(prop.type) && prop.type.includes("null");
}

function nonNullType(type) {
  return Array.isArray(type) ? type.find((t) => t !== "null") : type;
}

// Each input is unset (no key sent), null, or set to its text: an empty string is a value an
// upstream can tell from a missing argument.
export const UNSET = { state: "unset", text: "" };
export const NULL = { state: "null", text: "" };
export const setTo = (text) => ({ state: "set", text });

export function formProps(schema) {
  return isObject(schema) && isObject(schema.properties) ? schema.properties : {};
}

// argumentsFrom builds the call's arguments, with one plain-words error per field that won't parse.
// extra holds keys the form has no field for, kept from the JSON view.
export function argumentsFrom(schema, inputs, extra = {}) {
  const args = { ...extra };
  const errors = {};
  for (const [name, prop] of Object.entries(formProps(schema))) {
    const input = Object.hasOwn(inputs, name) ? inputs[name] : UNSET;
    if (input.state === "null") args[name] = null;
    if (input.state !== "set") continue;
    const parsed = parseInput(inputKind(prop), input.text, prop);
    if ("error" in parsed) errors[name] = parsed.error;
    else args[name] = parsed.value;
  }
  return { args, errors };
}

function parseInput(kind, text, prop) {
  switch (kind) {
    case "string":
      return { value: text };
    case "number":
    case "integer": {
      const n = Number(text);
      if (text.trim() === "" || !Number.isFinite(n)) return { error: "Enter a number." };
      if (kind === "integer" && !Number.isInteger(n)) return { error: "Enter a whole number." };
      return { value: n };
    }
    case "boolean":
      return { value: text === "true" };
    case "enum":
      return { value: prop.enum[Number(text)] };
    case "lines":
      return { value: text.split("\n").filter((line) => line !== "") };
  }
  try {
    return { value: JSON.parse(text) };
  } catch {
    return { error: "This isn't valid JSON." };
  }
}

// inputsFrom reads arguments back into the form, so the form and the JSON view stay in sync. A value
// its field can't hold, like an enum value off the list, stays in extra and is sent unchanged.
export function inputsFrom(schema, args) {
  const props = formProps(schema);
  const inputs = {};
  const extra = {};
  for (const [name, value] of Object.entries(isObject(args) ? args : {})) {
    const field = Object.hasOwn(props, name);
    const text = field && value !== null ? textFor(inputKind(props[name]), value, props[name]) : null;
    if (field && value === null) inputs[name] = NULL;
    else if (text !== null) inputs[name] = setTo(text);
    else extra[name] = value;
  }
  return { inputs, extra };
}

// textFor is the field's text for value, or null when the field can't hold it.
function textFor(kind, value, prop) {
  const lines = Array.isArray(value) && value.every((v) => typeof v === "string" && v !== "" && !v.includes("\n"));
  const fits = {
    string: typeof value === "string",
    number: typeof value === "number",
    integer: Number.isInteger(value),
    boolean: typeof value === "boolean",
    enum: kind === "enum" && enumIndex(prop, value) >= 0,
    lines,
    json: true,
  }[kind];
  if (!fits) return null;
  if (kind === "enum") return String(enumIndex(prop, value));
  if (kind === "lines") return value.join("\n");
  if (kind === "json") return JSON.stringify(value, null, 2);
  return String(value);
}

function enumIndex(prop, value) {
  return prop.enum.findIndex((v) => JSON.stringify(v) === JSON.stringify(value));
}

// withRequired adds an error for each required argument that won't be sent: on its field in the form,
// or as one line in the JSON view or for a name the form has no field for.
export function withRequired(schema, collected, { byField }) {
  const names = isObject(schema) && Array.isArray(schema.required) ? schema.required : [];
  const missing = names.filter((n) => typeof n === "string" && !Object.hasOwn(collected.args, n) && !Object.hasOwn(collected.errors, n));
  if (missing.length === 0) return collected;
  const errors = { ...collected.errors };
  const fields = formProps(schema);
  const unplaced = missing.filter((n) => !(byField && Object.hasOwn(fields, n)));
  for (const n of missing) if (!unplaced.includes(n)) errors[n] = `${n} is required.`;
  if (unplaced.length > 0) errors[""] = `Add ${unplaced.join(", ")}: required.`;
  return { ...collected, errors };
}

// planCall decides what Run does: a field that won't parse stops it, a tool not declared read-only
// waits for a confirmation, and a read-only one runs.
export function planCall(annotations, collected) {
  if (Object.keys(collected.errors).length > 0) return { phase: "invalid" };
  return { phase: confirmLevel(annotations) === "none" ? "running" : "confirming", args: collected.args };
}

// parseArgumentsJSON reads the JSON view: the call takes an object, so anything else is an error.
export function parseArgumentsJSON(text) {
  if (text.trim() === "") return { args: {} };
  try {
    const args = JSON.parse(text);
    if (isObject(args)) return { args };
  } catch {
    return { error: "This isn't valid JSON." };
  }
  return { error: "Arguments are a JSON object, like {\"owner\": \"golang\"}." };
}

// trimNotice finds the __mini notice where mini puts it: a key on the result object, the last
// element of a result list, or a JSON text block, which other blocks such as an image may follow.
export function trimNotice(result) {
  if (!isObject(result)) return null;
  const sc = result.structuredContent;
  if (isObject(sc) && isObject(sc.__mini)) return sc.__mini;
  if (Array.isArray(sc) && isObject(sc.at(-1)?.__mini)) return sc.at(-1).__mini;
  const blocks = Array.isArray(result.content) ? result.content : [];
  return blocks.map((b) => (b?.type === "text" ? noticeIn(b.text) : null)).findLast(Boolean) ?? null;
}

function noticeIn(text) {
  const parsed = parseJSON(text);
  return isObject(parsed?.__mini) ? parsed.__mini : null;
}

export function tokenLine({ raw_tokens: raw, agent_tokens: agent }, { trimmed }) {
  const sent = `The server sent ≈ ${raw} tokens`;
  if (!trimmed && agent === raw) return `${sent}; an agent gets the same, nothing was trimmed.`;
  if (!(raw > 0) || agent >= raw) return `${sent}; an agent gets ≈ ${agent}.`;
  const saved = Math.round((1 - agent / raw) * 100);
  return `${sent}; an agent gets ≈ ${agent} (${saved}% less).`;
}

// resultParts lays a result out to read: a JSON text block, which an agent gets as one escaped
// string, is shown parsed.
export function resultParts(result) {
  if (!isObject(result)) return [{ label: "result", text: JSON.stringify(result, null, 2) }];
  const parts = [];
  const sc = result.structuredContent;
  if (sc !== undefined) parts.push({ label: "structured content", text: JSON.stringify(sc, null, 2) });
  for (const block of Array.isArray(result.content) ? result.content : []) parts.push(blockPart(block));
  return parts;
}

function blockPart(block) {
  if (block?.type !== "text" || typeof block.text !== "string") {
    return { label: `${block?.type ?? "unknown"} block`, text: JSON.stringify(block, null, 2) };
  }
  const parsed = parseJSON(block.text);
  if (isObject(parsed) || Array.isArray(parsed)) {
    return { label: "text block, shown parsed", text: JSON.stringify(parsed, null, 2) };
  }
  return { label: "text block", text: block.text };
}

function parseJSON(text) {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

export function callErrorMessage(err, { tool, server }) {
  if (err?.name === "AbortError") {
    return message(`Cancelled. ${tool} may already have run on the server; check before running it again.`);
  }
  if (err?.code === "session_expired" || err instanceof TypeError || err?.command) return errorMessage(err, server);
  if (err?.code === "not_found") return message(`${err.message || `${tool} is gone`}. Reload the page to see what's offered now.`);
  return message(`The call didn't complete: ${err?.message || "no reason given"}.`);
}

function isObject(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
