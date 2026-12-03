import type { ToolKind, ToolView } from "./tools.ts";
import { plural } from "./util.ts";

type Listed = Pick<ToolView, "name" | "title" | "description">;

function needleOf(query: string): string {
  return query.trim().toLowerCase();
}

export function matchingTools<T extends Listed>(tools: T[], query: string): T[] {
  const needle = needleOf(query);
  if (needle === "") return tools;
  const has = (text: string): boolean => text.toLowerCase().includes(needle);
  const named = tools.filter((t) => has(t.name) || has(t.title));
  const described = tools.filter((t) => !named.includes(t) && has(t.description));
  return [...named, ...described];
}

export function anyNameMatches(names: string[], query: string): boolean {
  const needle = needleOf(query);
  return needle === "" || names.some((name) => name.toLowerCase().includes(needle));
}

export interface TextPart {
  text: string;
  match: boolean;
}

export function matchParts(text: string, query: string): TextPart[] {
  const needle = needleOf(query);
  if (needle === "") return [{ text, match: false }];
  const parts: TextPart[] = [];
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
export function countLine(tools: unknown[], shown: Pick<ToolView, "enabled">[]): string {
  const all = `${tools.length} ${plural(tools.length, "tool")}`;
  const total = shown.length === tools.length ? all : `${shown.length} of ${all}`;
  const disabled = shown.filter((tool) => !tool.enabled).length;
  return disabled === 0 ? total : `${total} · ${disabled} disabled`;
}

const STEPS = new Map([
  ["ArrowDown", 1],
  ["ArrowUp", -1],
]);

// The row a list key moves to from index among count rows, or null for a key the list doesn't use.
export function rovingIndex(key: string, index: number, count: number): number | null {
  if (key === "Home") return 0;
  if (key === "End") return count - 1;
  const step = STEPS.get(key);
  if (step === undefined) return null;
  return Math.min(count - 1, Math.max(0, index + step));
}

export interface CurrentRow {
  readonly name: string | null;
  readonly index: number;
}

export const NO_CURRENT_ROW: CurrentRow = { name: null, index: 0 };

// The row that takes the list's one Tab stop: the last one focused, or the one now in its place.
export function currentTool(shown: Pick<ToolView, "name">[], current: CurrentRow): string | null {
  if (shown.length === 0) return null;
  if (shown.some((t) => t.name === current.name)) return current.name;
  return shown[Math.min(current.index, shown.length - 1)]?.name ?? null;
}

export interface Section {
  kind: ToolKind;
  heading: string;
  about: string;
}

export const SECTIONS: readonly Section[] = [
  { kind: "read", heading: "Read only", about: "Looks things up; changes nothing." },
  { kind: "write", heading: "Makes changes", about: "Creates or updates things, but doesn't delete." },
  { kind: "destructive", heading: "Destructive", about: "Can delete or overwrite things." },
  { kind: "unlabelled", heading: "Not labelled", about: "The server doesn't say what these do." },
];

export function foldedSections(): Set<ToolKind> {
  return new Set(SECTIONS.map((s) => s.kind));
}

export function sectionID(server: { name: string }, kind: ToolKind): string {
  return `section-${server.name}-${kind}`;
}

export function filterID(server: { name: string }): string {
  return `tool-filter-${server.name}`;
}

// Sections with no shown tool are left out, so a filter that empties one doesn't leave its heading.
export function toolSections<T extends Pick<ToolView, "kind">>(shown: T[]): (Section & { tools: T[] })[] {
  return SECTIONS.map((section) => ({ ...section, tools: shown.filter((t) => t.kind === section.kind) })).filter(
    (section) => section.tools.length > 0,
  );
}

export interface EnabledCount {
  tools: unknown[];
  enabled: number;
  filtered: boolean;
}

export function enabledLine({ tools, enabled, filtered }: EnabledCount): string {
  return `${enabled} of ${tools.length} ${filtered ? "shown " : ""}enabled`;
}

export interface BulkAction {
  verb: string;
  count: number;
  filtered: boolean;
}

// Filtered, a bulk button counts what it changes: tools the filter hides are left as they are.
export function bulkLabel({ verb, count, filtered }: BulkAction): string {
  if (!filtered) return `${verb} all`;
  return count > 0 ? `${verb} ${count} shown` : `${verb} shown`;
}
