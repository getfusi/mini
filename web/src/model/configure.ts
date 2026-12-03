import type { ServerView } from "../api/types.ts";
import { SECTIONS } from "./listing.ts";
import { absentNames, savedNewTools } from "./permission_edits.ts";
import { serverTools, type ToolKind } from "./tools.ts";
import { plural } from "./util.ts";

export interface EnabledCount {
  readonly total: number;
  readonly on: number;
}

export interface ToolCounts extends EnabledCount {
  readonly byKind: Readonly<Record<ToolKind, EnabledCount>>;
}

export function toolCounts(server: ServerView): ToolCounts {
  const tools = serverTools(server);
  const count = (kind: ToolKind | null): EnabledCount => {
    const of = tools.filter((t) => kind === null || t.kind === kind);
    return { total: of.length, on: of.filter((t) => t.enabled).length };
  };
  const byKind = {
    read: count("read"),
    write: count("write"),
    destructive: count("destructive"),
    unlabelled: count("unlabelled"),
  };
  return { ...count(null), byKind };
}

export function toolSummary(server: ServerView, { total, on }: EnabledCount = toolCounts(server)): string {
  if (total === 0) return `${server.name} offers no tools.`;
  if (on === total) return total === 1 ? "The 1 tool is enabled." : `All ${total} tools are enabled.`;
  return `${on} of ${total} ${plural(total, "tool")} ${plural(on, "is", "are")} enabled.`;
}

export function absentSummary(server: ServerView): string {
  const n = absentNames(server).length;
  if (n === 0) return "";
  const state = savedNewTools(server) === "hidden" ? "enabled" : "disabled";
  const outcome = state === "enabled" ? "be enabled" : "stay disabled";
  return (
    `${n} ${state} ${plural(n, "tool")} ${plural(n, "isn't", "aren't")} offered by ${server.name} right now. ` +
    `${plural(n, "It'll", "They'll")} ${outcome} if ${plural(n, "it comes", "they come")} back.`
  );
}

export const APPLY_NOTE = "Nothing changes until you click Apply. Labels come from the server and are hints.";

export type ConfigureLayout = "page" | "folded" | "open";

export function configureLayout({ greeted, reviewing }: { greeted: boolean; reviewing: boolean }): ConfigureLayout {
  if (!greeted) return "page";
  return reviewing ? "open" : "folded";
}

export function kindsOffered(counts: ToolCounts): typeof SECTIONS {
  return SECTIONS.filter((s) => counts.byKind[s.kind].total > 0);
}
