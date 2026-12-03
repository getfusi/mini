import { plural } from "./model.js";

export function matchingTools(tools, query) {
  const needle = query.trim().toLowerCase();
  if (needle === "") return tools;
  const has = (text) => text.toLowerCase().includes(needle);
  const named = tools.filter((t) => has(t.name) || has(t.title));
  const described = tools.filter((t) => !named.includes(t) && has(t.description));
  return [...named, ...described];
}

export function matchParts(text, query) {
  const needle = query.trim().toLowerCase();
  if (needle === "") return [{ text, match: false }];
  const parts = [];
  const lower = text.toLowerCase();
  let at = 0;
  for (let found = lower.indexOf(needle); found >= 0; found = lower.indexOf(needle, at)) {
    if (found > at) parts.push({ text: text.slice(at, found), match: false });
    parts.push({ text: text.slice(found, found + needle.length), match: true });
    at = found + needle.length;
  }
  if (at < text.length) parts.push({ text: text.slice(at), match: false });
  return parts;
}

// Filtered, the disabled count is of the shown tools, so the line never mixes two totals.
export function countLine(tools, shown) {
  const all = `${tools.length} ${plural(tools.length, "tool")}`;
  const total = shown.length === tools.length ? all : `${shown.length} of ${all}`;
  const hidden = shown.filter((tool) => tool.hidden).length;
  return hidden === 0 ? total : `${total} · ${hidden} disabled`;
}

const STEPS = { ArrowDown: 1, ArrowUp: -1 };

// The row a list key moves to from index among count rows, or null for a key the list doesn't use.
export function rovingIndex(key, index, count) {
  if (key === "Home") return 0;
  if (key === "End") return count - 1;
  if (!(key in STEPS)) return null;
  return Math.min(count - 1, Math.max(0, index + STEPS[key]));
}

// The row that takes the list's one Tab stop: the last one focused, or the one now in its place.
export function currentTool(shown, current) {
  if (shown.length === 0) return null;
  if (shown.some((t) => t.name === current.name)) return current.name;
  return shown[Math.min(current.index, shown.length - 1)].name;
}

export const SECTIONS = [
  { kind: "read", heading: "Read only", about: "Looks things up; changes nothing." },
  { kind: "write", heading: "Makes changes", about: "Creates or updates things, but doesn't delete." },
  { kind: "destructive", heading: "Destructive", about: "Can delete or overwrite things." },
  { kind: "unlabelled", heading: "Not labelled", about: "The server doesn't say what these do." },
];

export function foldedSections() {
  return new Set(SECTIONS.map((s) => s.kind));
}

export function sectionID(server, kind) {
  return `section-${server.name}-${kind}`;
}

export function filterID(server) {
  return `tool-filter-${server.name}`;
}

// Sections with no shown tool are left out, so a filter that empties one doesn't leave its heading.
export function toolSections(shown) {
  return SECTIONS.map((section) => ({ ...section, tools: shown.filter((t) => t.kind === section.kind) })).filter(
    (section) => section.tools.length > 0,
  );
}

export function enabledLine({ tools, enabled, filtered }) {
  return `${enabled} of ${tools.length} ${filtered ? "shown " : ""}enabled`;
}

// Filtered, a bulk button counts what it changes: tools the filter hides are left as they are.
export function bulkLabel({ verb, count, filtered }) {
  if (!filtered) return `${verb} all`;
  return count > 0 ? `${verb} ${count} shown` : `${verb} shown`;
}
