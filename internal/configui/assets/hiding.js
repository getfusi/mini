import { plural, serverTools } from "./model.js";

// Wanted states, not flips, so an edit keeps its meaning when the saved list changes underneath it;
// newTools is null to keep the saved mode.
export const NO_EDITS = { wanted: new Map(), removed: new Set(), newTools: null };

export function flipTool(edits, tool) {
  const wanted = new Map(edits.wanted);
  if (willHide(tool, edits) !== tool.hidden) wanted.delete(tool.name);
  else wanted.set(tool.name, !tool.hidden);
  return { ...edits, wanted };
}

export function setTools(edits, tools, hide) {
  const wanted = new Map(edits.wanted);
  for (const tool of tools) {
    if (hide === tool.hidden) wanted.delete(tool.name);
    else wanted.set(tool.name, hide);
  }
  return { ...edits, wanted };
}

export function flipRemoval(edits, names) {
  return { ...edits, removed: edits.removed.size > 0 ? new Set() : new Set(names) };
}

export function flipNewTools(edits, server) {
  const next = newToolsAfter(server, edits) === "visible" ? "hidden" : "visible";
  return { ...edits, newTools: next === savedNewTools(server) ? null : next };
}

export function willHide(tool, edits) {
  return edits.wanted.get(tool.name) ?? tool.hidden;
}

export function savedNewTools(server) {
  return server.new_tools === "hidden" ? "hidden" : "visible";
}

export function newToolsAfter(server, edits) {
  return edits.newTools ?? savedNewTools(server);
}

// Saved names that match no current tool; mini keeps applying them in case the server offers them again.
export function absentNames(server) {
  const offered = new Set(serverTools(server).map((t) => t.name.toLowerCase()));
  return savedNames(server).filter((name) => !offered.has(name.toLowerCase()));
}

function removing(server, edits) {
  // Switching modes already leaves absent names out, since each one's effect is the new mode's default.
  if (edits.newTools !== null) return [];
  // Only names still absent, so a tool the server offers again keeps its setting.
  return absentNames(server).filter((name) => edits.removed.has(name));
}

export function withoutVanishedTools(server, edits) {
  const offered = new Set(serverTools(server).map((t) => t.name));
  const dropped = [...edits.wanted.keys()].filter((name) => !offered.has(name));
  const wanted = new Map(edits.wanted);
  dropped.forEach((name) => wanted.delete(name));
  return { edits: dropped.length > 0 ? { ...edits, wanted } : edits, dropped };
}

export function permissionsAfter(server, edits) {
  const mode = newToolsAfter(server, edits);
  const listed = (tool) => (mode === "hidden" ? !willHide(tool, edits) : willHide(tool, edits));
  const offered = serverTools(server).filter(listed).map((t) => t.name);
  const kept = mode === savedNewTools(server) ? absentNames(server).filter((n) => !edits.removed.has(n)) : [];
  return { new_tools: mode, listed: inSavedOrder(savedNames(server), [...offered, ...kept]) };
}

// Saved names keep their spelling and place, so an unchanged file isn't rewritten.
function inSavedOrder(saved, names) {
  const lower = (n) => n.toLowerCase();
  const wanted = new Set(names.map(lower));
  const savedLower = new Set(saved.map(lower));
  return [...saved.filter((n) => wanted.has(lower(n))), ...names.filter((n) => !savedLower.has(lower(n)))];
}

export function hasEdits(server, edits) {
  const { hide, show, remove, newTools } = editCounts(server, edits);
  return hide + show + remove > 0 || newTools !== null;
}

export function editCounts(server, edits) {
  const tools = serverTools(server);
  return {
    hide: staged(tools, edits, false).length,
    show: staged(tools, edits, true).length,
    remove: removing(server, edits).length,
    newTools: edits.newTools,
  };
}

const NEW_TOOLS_CHANGES = {
  visible: "turn on automatic enabling of new tools (tools you've disabled stay disabled)",
  hidden: "turn off automatic enabling of new tools (tools enabled now stay enabled)",
};

export function editSummary({ hide, show, remove, newTools }, server) {
  const tools = (n) => `${n} ${plural(n, "tool")}`;
  const parts = [];
  if (newTools !== null) parts.push(NEW_TOOLS_CHANGES[newTools]);
  if (hide > 0) parts.push(`disable ${tools(hide)}`);
  if (show > 0) parts.push(`enable ${tools(show)}`);
  if (remove > 0) parts.push(`remove ${tools(remove)} ${server} no longer offers from your configuration`);
  const sentence = parts.join(", ");
  return sentence.charAt(0).toUpperCase() + sentence.slice(1);
}

function staged(tools, edits, wasHidden) {
  return tools.filter((t) => t.hidden === wasHidden && edits.wanted.get(t.name) === !wasHidden);
}

export function savedNames(server) {
  return Array.isArray(server.listed) ? server.listed.filter((name) => typeof name === "string") : [];
}

export function savedPermissions(server) {
  return { newTools: savedNewTools(server), names: savedNames(server) };
}

export function savedChange(before, after) {
  // Across a mode change the list means the opposite, so its names aren't compared.
  if (before.newTools !== after.newTools) return { newTools: after.newTools, listing: after.newTools, added: [], removed: [] };
  const lower = (names) => new Set(names.map((n) => n.toLowerCase()));
  const was = lower(before.names);
  const now = lower(after.names);
  return {
    newTools: null,
    listing: after.newTools,
    added: after.names.filter((n) => !was.has(n.toLowerCase())),
    removed: before.names.filter((n) => !now.has(n.toLowerCase())),
  };
}

export function changedUnderneath(before, after) {
  const { newTools, added, removed } = savedChange(before, after);
  return newTools !== null || added.length > 0 || removed.length > 0;
}

const IDLE = { kind: "idle" };
const NOTHING_SAVED = { newTools: "visible", names: [] };

// The page's editing state. phase is idle, applying, saved or failed (with a message); base is the
// saved permissions the edits began from, and seen the saved permissions the user last reviewed.
// dropped names the tools whose staged change went when the server stopped offering them.
export const EDITOR_START = { edits: NO_EDITS, phase: IDLE, base: NOTHING_SAVED, seen: NOTHING_SAVED, dropped: [] };

// A reducer, so each action starts from the latest state however quickly actions arrive.
export function editor(state, action) {
  const applying = state.phase.kind === "applying";
  switch (action.type) {
    case "flip":
      return applying ? state : withEdits(state, action.server, flipTool(state.edits, action.tool));
    case "set":
      return applying ? state : withEdits(state, action.server, setTools(state.edits, action.tools, action.hide));
    case "remove":
      return applying ? state : withEdits(state, action.server, flipRemoval(state.edits, absentNames(action.server)));
    case "new_tools":
      return applying ? state : withEdits(state, action.server, flipNewTools(state.edits, action.server));
    case "offered": {
      // A server that isn't ready lists no tools, which says nothing about which ones went away.
      if (action.server.state !== "ready") return state;
      const { edits, dropped } = withoutVanishedTools(action.server, state.edits);
      return dropped.length > 0 ? { ...state, edits, dropped } : state;
    }
    case "discard":
      return applying ? state : { ...state, edits: NO_EDITS, phase: IDLE, dropped: [] };
    case "review":
      return { ...state, seen: savedPermissions(action.server) };
    case "applying":
      return { ...state, phase: { kind: "applying" } };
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

function withEdits(state, server, edits) {
  if (hasEdits(server, state.edits)) return { ...state, edits, phase: IDLE, dropped: [] };
  const saved = savedPermissions(server);
  return { ...state, edits, phase: IDLE, base: saved, seen: saved, dropped: [] };
}

export function driftOf(server, { edits, base, seen }) {
  const saved = savedPermissions(server);
  if (!hasEdits(server, edits) || !changedUnderneath(base, saved)) return null;
  return { change: savedChange(base, saved), reviewed: !changedUnderneath(seen, saved) };
}
