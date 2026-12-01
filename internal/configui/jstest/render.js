import { Confirm, InvokePanel } from "../assets/invoke_views.js";

// The views tests stop at InvokePanel, whose runs come from a hook; invoke_panel.test.js renders the
// panel with a fake store and stops at Confirm, which uses hooks itself.
const VIEW_LEAVES = new Set([InvokePanel]);

// The other components use no hooks, so they can be expanded by calling them.
export function expand(node, leaves = VIEW_LEAVES) {
  if (Array.isArray(node)) return node.flatMap((n) => expand(n, leaves));
  if (node === null || node === undefined || typeof node === "boolean") return [];
  if (typeof node !== "object") return [node];
  if (leaves.has(node.type)) return [node];
  if (typeof node.type === "function") return expand(node.type(node.props), leaves);
  return [node, ...expand(node.props.children, leaves)];
}

export function shown(message) {
  const prose = message.parts.map((part) => (typeof part === "string" ? part : `\`${part.code}\``)).join("");
  return message.command ? `${prose}\n$ ${message.command}` : prose;
}

export const PANEL_LEAVES = new Set([Confirm]);

export function renderTree(vnode, leaves = VIEW_LEAVES) {
  const nodes = expand(vnode, leaves);
  return {
    texts: nodes.filter((n) => typeof n === "string"),
    elements: nodes.filter((n) => typeof n === "object"),
  };
}
