import { h } from "./vendor/preact.js";
import htm from "./vendor/htm.js";
import { serverStatus, serverTools, stateLabel } from "./model.js";
import { countLine, currentTool, filterID, matchingTools, rovingIndex, sectionID, toolSections } from "./listing.js";
import { NO_EDITS, willHide } from "./hiding.js";
import { SectionHeader } from "./section_views.js";
import { MessageBody } from "./text_views.js";
import { ToolItem } from "./tool_views.js";

export const html = htm.bind(h);

export function StatusNotice({ server }) {
  const status = serverStatus(server);
  return html`<div class="notice notice-${status.kind}" role="status"><${MessageBody} message=${status.message} /></div>`;
}

export function ServerHeader({ server }) {
  return html`<header class="server-header">
    <h1>${server.name}</h1>
    <span class="state state-${serverStatus(server).kind}">${stateLabel(server)}</span>
  </header>`;
}

const NO_CURRENT = { name: null, index: 0 };

export function ToolList(props) {
  const { server, query = "", onQuery, changesOnly = false, edits = NO_EDITS } = props;
  const tools = serverTools(server);
  if (tools.length === 0) return html`<p class="muted">${server.name} offers no tools.</p>`;
  const matched = matchingTools(tools, query);
  const shown = changesOnly ? matched.filter((t) => willHide(t, edits) !== t.hidden) : matched;
  const hintID = `tool-keys-${server.name}`;
  return html`<${ToolFilter} id=${filterID(server)} query=${query} onQuery=${onQuery} />
    <div class="shown-bar">
      <p class="tool-count" aria-live="polite" tabindex="-1">${countLine(tools, shown)}</p>
      <p class="tool-keys" id=${hintID}>Up and down arrows move between tools within a section; Escape closes an open tool.</p>
    </div>
    ${shown.length > 0
      ? toolSections(shown).map((section) => html`<${ToolSection} key=${section.kind} props=${props} section=${section} tools=${tools} hintID=${hintID} />`)
      : html`<p class="muted tool-empty">${changesOnly ? "No changed tools match the filter." : `No tools match “${query.trim()}”.`}</p>`}`;
}

function ToolSection({ props, section, tools, hintID }) {
  const { server, query = "", edits = NO_EDITS, onSetMany, collapsed = new Set(), onCollapse, current = NO_CURRENT } = props;
  const { onCurrent = () => {}, onToggle, changesOnly = false } = props;
  const filtered = query.trim() !== "" || changesOnly;
  const open = filtered || !collapsed.has(section.kind);
  const id = sectionID(server, section.kind);
  const tabStop = currentTool(section.tools, current);
  const item = (tool) => toolItem(props, { tool, tools, hintID: tool.name === tabStop ? hintID : null });
  return html`<section class=${open ? "kind-section" : "kind-section is-collapsed"}>
    <${SectionHeader} id=${id} listID=${`${id}-tools`} section=${section} open=${open} filtered=${filtered}
      edits=${edits} onSetMany=${onSetMany} onCollapse=${onCollapse} />
    ${open && html`<ul class="tool-list card" id=${`${id}-tools`} onfocusin=${(e) => noteCurrent(e, onCurrent)}
      onKeyDown=${(e) => listKey(e, onToggle)}>${section.tools.map(item)}</ul>`}
  </section>`;
}

function toolItem(props, { tool, tools, hintID }) {
  const { server, query = "", expanded = new Set(), onToggle, edits = NO_EDITS, onFlip, runs } = props;
  return html`<${ToolItem}
    key=${tool.name}
    query=${query}
    tool=${tool}
    panelID=${`tool-${server.name}-${tools.indexOf(tool)}`}
    open=${expanded.has(tool.name)}
    onToggle=${onToggle}
    hiding=${willHide(tool, edits)}
    onFlip=${onFlip}
    server=${server.name}
    runs=${runs}
    hintID=${hintID}
  />`;
}

function noteCurrent(e, onCurrent) {
  const row = e.target.closest("li[data-tool]");
  if (row) onCurrent({ name: row.dataset.tool, index: [...row.parentNode.children].indexOf(row) });
}

// The list is one Tab stop: arrows move a row's button to the same button in another row, and Escape
// closes the open row from anywhere inside it, a Try it field included.
function listKey(e, onToggle) {
  const row = e.target.closest("li[data-tool]");
  if (!row) return;
  if (e.key === "Escape") {
    if (!row.classList.contains("open")) return;
    e.preventDefault();
    onToggle(row.dataset.tool);
    row.querySelector(".tool-row").focus();
    return;
  }
  const control = [".tool-row", ".switch"].find((c) => e.target.matches(c));
  const rows = [...e.currentTarget.children];
  const next = control && rovingIndex(e.key, rows.indexOf(row), rows.length);
  if (next === null || next === undefined) return;
  e.preventDefault();
  rows[next].querySelector(control).focus();
}

function ToolFilter({ id, query, onQuery }) {
  return html`<input
    id=${id}
    type="search"
    class="tool-filter"
    aria-label="Filter tools"
    placeholder="Filter by name or description"
    autocomplete="off"
    value=${query}
    onInput=${(e) => onQuery(e.currentTarget.value)}
  />`;
}
