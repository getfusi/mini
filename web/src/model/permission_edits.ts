import type { ApplyRequest, Permission, Permissions, ServerView } from "../api/types.ts";
import type { Message } from "./message.ts";
import { serverTools, type ToolView } from "./tools.ts";
import { plural } from "./util.ts";

type ToolRef = Pick<ToolView, "name" | "enabled">;

// Wanted states, not flips, so an edit keeps its meaning when the saved permissions change underneath it;
// newTools is null to keep the saved one.
export interface Edits {
  readonly enabled: ReadonlyMap<string, boolean>;
  readonly removed: ReadonlySet<string>;
  readonly newTools: Permission | null;
}

export const NO_EDITS: Edits = { enabled: new Map(), removed: new Set(), newTools: null };

export function flipTool(edits: Edits, tool: ToolRef): Edits {
  const enabled = new Map(edits.enabled);
  if (enabledAfter(tool, edits) !== tool.enabled) enabled.delete(tool.name);
  else enabled.set(tool.name, !tool.enabled);
  return { ...edits, enabled };
}

export function setTools(edits: Edits, tools: ToolRef[], enable: boolean): Edits {
  const enabled = new Map(edits.enabled);
  for (const tool of tools) {
    if (enable === tool.enabled) enabled.delete(tool.name);
    else enabled.set(tool.name, enable);
  }
  return { ...edits, enabled };
}

export function flipRemoval(edits: Edits, names: string[]): Edits {
  return { ...edits, removed: edits.removed.size > 0 ? new Set() : new Set(names) };
}

export function flipNewTools(edits: Edits, server: ServerView): Edits {
  const next = newToolsAfter(server, edits) === "enabled" ? "disabled" : "enabled";
  return { ...edits, newTools: next === server.permissions.new_tools ? null : next };
}

export function enabledAfter(tool: ToolRef, edits: Edits): boolean {
  return edits.enabled.get(tool.name) ?? tool.enabled;
}

export function isStaged(tool: ToolRef, edits: Edits): boolean {
  return enabledAfter(tool, edits) !== tool.enabled;
}

export function newToolsAfter(server: ServerView, edits: Edits): Permission {
  return edits.newTools ?? server.permissions.new_tools;
}

function savedLine({ tools }: Permissions, name: string): [string, Permission] | undefined {
  return Object.entries(tools).find(([tool]) => tool.toLowerCase() === name.toLowerCase());
}

export function permissionFor(permissions: Permissions, name: string): Permission {
  return savedLine(permissions, name)?.[1] ?? permissions.new_tools;
}

export function absentNames({ permissions, tools }: ServerView): string[] {
  const offered = new Set(tools.map((t) => t.name.toLowerCase()));
  // A line that repeats new_tools changes nothing if the tool comes back, so the page doesn't mention it.
  return Object.keys(permissions.tools).filter(
    (name) => !offered.has(name.toLowerCase()) && permissions.tools[name] !== permissions.new_tools,
  );
}

export function absentPermission({ permissions }: ServerView): Permission {
  // absentNames leaves out lines that repeat new_tools, so the rest all say the other one.
  return permissions.new_tools === "enabled" ? "disabled" : "enabled";
}

function removing(server: ServerView, edits: Edits): string[] {
  // Once new tools switch, these lines say what new tools get, so there is nothing left to remove.
  if (edits.newTools !== null) return [];
  // Only names still absent, so a tool the server offers again keeps its setting.
  return absentNames(server).filter((name) => edits.removed.has(name));
}

export function withoutVanishedTools(server: ServerView, edits: Edits): { edits: Edits; dropped: string[] } {
  const offered = new Set(serverTools(server).map((t) => t.name));
  const dropped = [...edits.enabled.keys()].filter((name) => !offered.has(name));
  const enabled = new Map(edits.enabled);
  dropped.forEach((name) => enabled.delete(name));
  return { edits: dropped.length > 0 ? { ...edits, enabled } : edits, dropped };
}

export function applyRequestAfter(server: ServerView, edits: Edits): ApplyRequest {
  const changed = serverTools(server).filter((tool) => isStaged(tool, edits));
  return {
    ...(edits.newTools !== null && { new_tools: edits.newTools }),
    tools: Object.fromEntries(
      changed.map((tool): [string, Permission] => [tool.name, tool.enabled ? "disabled" : "enabled"]),
    ),
    remove: removing(server, edits),
    loaded: server.permissions,
  };
}

export interface EditCounts {
  disable: number;
  enable: number;
  remove: number;
  newTools: Permission | null;
}

export function hasEdits(server: ServerView, edits: Edits): boolean {
  const { disable, enable, remove, newTools } = editCounts(server, edits);
  return disable + enable + remove > 0 || newTools !== null;
}

export function editCounts(server: ServerView, edits: Edits): EditCounts {
  const tools = serverTools(server);
  return {
    disable: staged(tools, edits, false).length,
    enable: staged(tools, edits, true).length,
    remove: removing(server, edits).length,
    newTools: edits.newTools,
  };
}

function staged(tools: ToolRef[], edits: Edits, enable: boolean): ToolRef[] {
  return tools.filter((t) => t.enabled !== enable && edits.enabled.get(t.name) === enable);
}

const NEW_TOOLS_CHANGES: Record<Permission, string> = {
  enabled: "turn on automatic enabling of new tools (tools you've disabled stay disabled)",
  disabled: "turn off automatic enabling of new tools (tools enabled now stay enabled)",
};

export function editSummary({ disable, enable, remove, newTools }: EditCounts, server: string): string {
  const parts = [];
  if (newTools !== null) parts.push(NEW_TOOLS_CHANGES[newTools]);
  if (disable > 0) parts.push(`disable ${toolCount(disable)}`);
  if (enable > 0) parts.push(`enable ${toolCount(enable)}`);
  if (remove > 0) parts.push(`remove ${toolCount(remove)} ${server} no longer offers from your configuration`);
  const sentence = parts.join(", ");
  return sentence.charAt(0).toUpperCase() + sentence.slice(1);
}

function toolCount(n: number): string {
  return `${n} ${plural(n, "tool")}`;
}

export interface SavedChange {
  newTools: Permission | null;
  tools: { name: string; label: string }[];
}

export function savedChange(before: Permissions, after: Permissions): SavedChange {
  const gone = Object.keys(before.tools).filter((name) => savedLine(after, name) === undefined);
  const names = [...Object.keys(after.tools), ...gone];
  const changed = names.filter((name) => permissionFor(before, name) !== permissionFor(after, name));
  const label = (name: string): string => {
    const now = permissionFor(after, name);
    return now === after.new_tools ? `No longer ${permissionFor(before, name)}` : `Now ${now}`;
  };
  return {
    newTools: before.new_tools === after.new_tools ? null : after.new_tools,
    tools: changed.map((name) => ({ name, label: label(name) })),
  };
}

export function changedUnderneath(before: Permissions, after: Permissions): boolean {
  const { newTools, tools } = savedChange(before, after);
  return newTools !== null || tools.length > 0;
}

export type Phase = { kind: "idle" } | { kind: "applying" } | { kind: "saved" } | { kind: "failed"; message: Message };

export interface EditorState {
  edits: Edits;
  phase: Phase;
  // The saved permissions the edits began from.
  base: Permissions;
  // The saved permissions the user last reviewed.
  seen: Permissions;
  // Tools whose staged change went when the server stopped offering them.
  dropped: string[];
}

const IDLE: Phase = { kind: "idle" };
const NOTHING_SAVED: Permissions = { new_tools: "enabled", tools: {} };

export const EDITOR_START: EditorState = {
  edits: NO_EDITS,
  phase: IDLE,
  base: NOTHING_SAVED,
  seen: NOTHING_SAVED,
  dropped: [],
};

type EditAction =
  | { type: "flip"; server: ServerView; tool: ToolRef }
  | { type: "set"; server: ServerView; tools: ToolRef[]; enable: boolean }
  | { type: "remove"; server: ServerView }
  | { type: "new_tools"; server: ServerView };

type DiscardAction = { type: "discard" };

export type EditorAction =
  | EditAction
  | DiscardAction
  | { type: "offered"; server: ServerView }
  | { type: "review"; server: ServerView }
  | { type: "applying" | "applied" | "settled" | "refused" }
  | { type: "failed"; message: Message };

// A reducer, so each action starts from the latest state however quickly actions arrive.
export function editor(state: EditorState, action: EditorAction): EditorState {
  switch (action.type) {
    case "flip":
    case "set":
    case "remove":
    case "new_tools":
    case "discard":
      return state.phase.kind === "applying" ? state : edited(state, action);
    case "offered":
      return offered(state, action.server);
    case "review":
      return { ...state, seen: action.server.permissions };
    case "applying":
    case "refused":
      return { ...state, phase: action.type === "applying" ? { kind: "applying" } : IDLE };
    case "applied":
      return { ...state, edits: NO_EDITS, phase: { kind: "saved" }, dropped: [] };
    case "settled":
      return state.phase.kind === "saved" ? { ...state, phase: IDLE } : state;
    case "failed":
      return { ...state, phase: { kind: "failed", message: action.message } };
    default:
      return state;
  }
}

function edited(state: EditorState, action: EditAction | DiscardAction): EditorState {
  if (action.type === "discard") return { ...state, edits: NO_EDITS, phase: IDLE, dropped: [] };
  return withEdits(state, action.server, editsAfter(state.edits, action));
}

function editsAfter(edits: Edits, action: EditAction): Edits {
  if (action.type === "flip") return flipTool(edits, action.tool);
  if (action.type === "set") return setTools(edits, action.tools, action.enable);
  if (action.type === "remove") return flipRemoval(edits, absentNames(action.server));
  return flipNewTools(edits, action.server);
}

// A server that isn't ready lists no tools, which says nothing about which ones went away.
function offered(state: EditorState, server: ServerView): EditorState {
  if (server.state !== "ready") return state;
  const { edits, dropped } = withoutVanishedTools(server, state.edits);
  return dropped.length > 0 ? { ...state, edits, dropped } : state;
}

function withEdits(state: EditorState, server: ServerView, edits: Edits): EditorState {
  if (hasEdits(server, state.edits)) return { ...state, edits, phase: IDLE, dropped: [] };
  const saved = server.permissions;
  return { ...state, edits, phase: IDLE, base: saved, seen: saved, dropped: [] };
}

export interface Drift {
  change: SavedChange;
  reviewed: boolean;
}

export function driftOf(server: ServerView, { edits, base, seen }: EditorState): Drift | null {
  const saved = server.permissions;
  if (!hasEdits(server, edits) || !changedUnderneath(base, saved)) return null;
  return { change: savedChange(base, saved), reviewed: !changedUnderneath(seen, saved) };
}
