import type { ApplyRequest, NewToolsMode, Permissions, ServerView } from "../api/types.ts";
import type { Message } from "./message.ts";
import { serverTools, type ToolView } from "./tools.ts";
import { plural } from "./util.ts";

// The page speaks of enabled and disabled tools; the wire and the server file store a mode and a list
// whose meaning flips with it: see the truth table in web/README.md.

type ToolRef = Pick<ToolView, "name" | "enabled">;

// Wanted states, not flips, so an edit keeps its meaning when the saved list changes underneath it;
// newTools is null to keep the saved mode.
export interface Edits {
  readonly enabled: ReadonlyMap<string, boolean>;
  readonly removed: ReadonlySet<string>;
  readonly newTools: NewToolsMode | null;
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
  const next = newToolsAfter(server, edits) === "visible" ? "hidden" : "visible";
  return { ...edits, newTools: next === savedNewTools(server) ? null : next };
}

export function enabledAfter(tool: ToolRef, edits: Edits): boolean {
  return edits.enabled.get(tool.name) ?? tool.enabled;
}

export function isStaged(tool: ToolRef, edits: Edits): boolean {
  return enabledAfter(tool, edits) !== tool.enabled;
}

export function savedNewTools(server: ServerView): NewToolsMode {
  return server.new_tools === "hidden" ? "hidden" : "visible";
}

export function newToolsAfter(server: ServerView, edits: Edits): NewToolsMode {
  return edits.newTools ?? savedNewTools(server);
}

// Saved names that match no current tool; mini keeps applying them in case the server offers them again.
export function absentNames(server: ServerView): string[] {
  const offered = new Set(serverTools(server).map((t) => t.name.toLowerCase()));
  return savedNames(server).filter((name) => !offered.has(name.toLowerCase()));
}

function removing(server: ServerView, edits: Edits): string[] {
  // Switching modes already leaves absent names out, since each one's effect is the new mode's default.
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

export function permissionsAfter(server: ServerView, edits: Edits): Permissions {
  const mode = newToolsAfter(server, edits);
  const listed = (tool: ToolRef): boolean => enabledAfter(tool, edits) === (mode === "hidden");
  const offered = serverTools(server)
    .filter(listed)
    .map((t) => t.name);
  const kept = mode === savedNewTools(server) ? absentNames(server).filter((n) => !edits.removed.has(n)) : [];
  return { new_tools: mode, listed: inSavedOrder(savedNames(server), [...offered, ...kept]) };
}

export function applyRequestAfter(server: ServerView, edits: Edits): ApplyRequest {
  const { newTools, names } = savedPermissions(server);
  return { ...permissionsAfter(server, edits), loaded: { new_tools: newTools, listed: names } };
}

// Saved names keep their spelling and place, so an unchanged file isn't rewritten.
function inSavedOrder(saved: string[], names: string[]): string[] {
  const wanted = new Set(names.map(lower));
  const savedLower = new Set(saved.map(lower));
  return [...saved.filter((n) => wanted.has(lower(n))), ...names.filter((n) => !savedLower.has(lower(n)))];
}

function lower(name: string): string {
  return name.toLowerCase();
}

export interface EditCounts {
  disable: number;
  enable: number;
  remove: number;
  newTools: NewToolsMode | null;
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

const NEW_TOOLS_CHANGES: Record<NewToolsMode, string> = {
  visible: "turn on automatic enabling of new tools (tools you've disabled stay disabled)",
  hidden: "turn off automatic enabling of new tools (tools enabled now stay enabled)",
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

export function savedNames(server: ServerView): string[] {
  return Array.isArray(server.listed) ? server.listed.filter((name) => typeof name === "string") : [];
}

export interface SavedPermissions {
  newTools: NewToolsMode;
  names: string[];
}

export function savedPermissions(server: ServerView): SavedPermissions {
  return { newTools: savedNewTools(server), names: savedNames(server) };
}

export interface SavedChange {
  newTools: NewToolsMode | null;
  listing: NewToolsMode;
  added: string[];
  removed: string[];
}

export function savedChange(before: SavedPermissions, after: SavedPermissions): SavedChange {
  // Across a mode change the list means the opposite, so its names aren't compared.
  if (before.newTools !== after.newTools) {
    return { newTools: after.newTools, listing: after.newTools, added: [], removed: [] };
  }
  const was = new Set(before.names.map(lower));
  const now = new Set(after.names.map(lower));
  return {
    newTools: null,
    listing: after.newTools,
    added: after.names.filter((n) => !was.has(lower(n))),
    removed: before.names.filter((n) => !now.has(lower(n))),
  };
}

export function changedUnderneath(before: SavedPermissions, after: SavedPermissions): boolean {
  const { newTools, added, removed } = savedChange(before, after);
  return newTools !== null || added.length > 0 || removed.length > 0;
}

export type Phase = { kind: "idle" } | { kind: "applying" } | { kind: "saved" } | { kind: "failed"; message: Message };

export interface EditorState {
  edits: Edits;
  phase: Phase;
  // The saved permissions the edits began from.
  base: SavedPermissions;
  // The saved permissions the user last reviewed.
  seen: SavedPermissions;
  // Tools whose staged change went when the server stopped offering them.
  dropped: string[];
}

const IDLE: Phase = { kind: "idle" };
const NOTHING_SAVED: SavedPermissions = { newTools: "visible", names: [] };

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
      return { ...state, seen: savedPermissions(action.server) };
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
  const saved = savedPermissions(server);
  return { ...state, edits, phase: IDLE, base: saved, seen: saved, dropped: [] };
}

export interface Drift {
  change: SavedChange;
  reviewed: boolean;
}

export function driftOf(server: ServerView, { edits, base, seen }: EditorState): Drift | null {
  const saved = savedPermissions(server);
  if (!hasEdits(server, edits) || !changedUnderneath(base, saved)) return null;
  return { change: savedChange(base, saved), reviewed: !changedUnderneath(seen, saved) };
}
