import type { ServerView, Tool } from "../api/types.ts";
import { isObject, text } from "./util.ts";

export interface Annotations {
  title?: unknown;
  readOnlyHint?: unknown;
  destructiveHint?: unknown;
  [hint: string]: unknown;
}

export type ToolKind = "read" | "write" | "destructive" | "unlabelled";

export interface ToolView {
  name: string;
  title: string;
  description: string;
  annotations: Annotations;
  kind: ToolKind;
  inputSchema: unknown;
  outputSchema: unknown;
  enabled: boolean;
}

export function serverTools(server: ServerView): ToolView[] {
  if (!Array.isArray(server.tools)) return [];
  return server.tools.map((t) => toolView(t, server.name));
}

// The title is the one a row shows, so the filter matches and ranks what the user reads.
function toolView(tool: Tool, server: string): ToolView {
  const annotations: Annotations = isObject(tool.annotations) ? tool.annotations : {};
  return {
    name: tool.name,
    title: displayTitle(tool.title || text(annotations.title), server),
    description: tool.description ?? "",
    annotations,
    kind: toolKind(annotations),
    inputSchema: tool.inputSchema,
    outputSchema: tool.outputSchema,
    enabled: tool.permission === "enabled",
  };
}

// MCP (2026-07-28) defaults destructiveHint to true for a tool that isn't read-only, but many servers
// mark ordinary writes readOnlyHint false and say nothing more, so only an explicit destructiveHint
// counts, and a tool that gives neither hint is left unlabelled.
export function toolKind(a: Annotations): ToolKind {
  if (typeof a.readOnlyHint !== "boolean" && typeof a.destructiveHint !== "boolean") return "unlabelled";
  if (a.destructiveHint === true) return "destructive";
  return a.readOnlyHint === true ? "read" : "write";
}

export interface Badge {
  label: string;
  tip: string;
}

// The tool's section already says what kind it is, so a row adds only what the server says is deprecated.
export function toolBadges(tool: Pick<ToolView, "title" | "description">): Badge[] {
  const deprecation = deprecationNote(tool.description);
  if (!deprecation || tool.title.toLowerCase().includes("deprecated")) return [];
  return [{ label: "Deprecated", tip: `From the tool's description: ${deprecation}` }];
}

const DEPRECATED_OPENING = /^(deprecated|legacy[- ]only)\b/i;
const DEPRECATED_LABEL = /^(deprecated|legacy[- ]only)\s*[:—–-]/i;

// Only a description that opens by saying so, or a sentence labelled "Deprecated:", counts: words like
// "legacy IDs" or advice to use another tool say nothing about this one.
export function deprecationNote(description: string): string {
  const sentences = previewText(description)
    .replaceAll("`", "")
    .split(/(?<=[.!?])\s+/);
  const [opening = ""] = sentences;
  if (DEPRECATED_OPENING.test(opening)) return opening;
  return sentences.find((sentence) => DEPRECATED_LABEL.test(sentence)) ?? "";
}

// Markdown marks and line breaks read as noise squeezed into two lines, so they become plain spaced text.
export function previewText(description: string): string {
  return description
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/^\s*(#+|>|[-*+]|\d+\.)\s+/gm, "")
    .replace(/\*\*|__/g, "")
    .replace(/\s+/g, " ")
    .trim();
}

// Servers often prefix every title with their own name, which the page's heading already shows.
export function displayTitle(title: string, server: string): string {
  if (server === "") return title;
  const prefix = `${server.toLowerCase()}:`;
  return title.toLowerCase().startsWith(prefix) ? title.slice(prefix.length).trim() : title;
}
