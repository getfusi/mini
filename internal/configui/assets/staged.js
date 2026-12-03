import { html } from "./views.js";
import { MessageBody } from "./text_views.js";
import { Switch } from "./tool_views.js";
import { message, plural } from "./model.js";
import { absentNames, editCounts, editSummary, hasEdits, newToolsAfter, savedNewTools } from "./hiding.js";

const NAMES_SHOWN = 5;

export function nameList(names) {
  const shown = names.length > NAMES_SHOWN ? names.slice(0, NAMES_SHOWN - 1) : names;
  const more = names.length - shown.length;
  const items = [...shown.map((name) => ({ code: name })), ...(more > 0 ? [`${more} more`] : [])];
  return items.flatMap((item, i) => [i === 0 ? "" : i === items.length - 1 ? " and " : ", ", item]).filter((p) => p !== "");
}

const ABSENT_COPY = {
  visible: (n, server) => `${plural(n, "it", "them")} as disabled, so ${plural(n, "it'll", "they'll")} stay disabled if ${server} adds ${plural(n, "it", "them")} back.`,
  hidden: (n, server) => `${plural(n, "it", "them")} as enabled, so ${plural(n, "it'll", "they'll")} be enabled if ${server} adds ${plural(n, "it", "them")} back.`,
};

export function AbsentNote({ server, edits, onRemove, query = "" }) {
  const names = absentNames(server);
  if (names.length === 0 || edits.newTools !== null || !anyMatch(names, query)) return null;
  const removing = edits.removed.size > 0;
  const prose = [`${server.name} doesn't offer `, ...nameList(names),
    ` right now. Your configuration still lists ${ABSENT_COPY[savedNewTools(server)](names.length, server.name)}`];
  return html`<section class=${removing ? "notice absent is-staged" : "notice absent"} aria-label=${`Tools ${server.name} doesn't offer right now`}>
    <${MessageBody} message=${message(prose)} />
    <div class="absent-actions">
      ${removing && html`<span class="chip chip-staged">will be removed</span>`}
      <button type="button" class="flip" onClick=${onRemove}
        aria-label=${removing ? `Keep ${plural(names.length, "it", "them")} in your configuration` : null}>
        ${removing ? "Undo" : "Remove from configuration"}
      </button>
    </div>
  </section>`;
}

function anyMatch(names, query) {
  const needle = query.trim().toLowerCase();
  return needle === "" || names.some((name) => name.toLowerCase().includes(needle));
}

export function NewToolsSetting({ server, edits, onFlip }) {
  const on = newToolsAfter(server, edits) === "visible";
  const staged = edits.newTools !== null;
  const id = `new-tools-${server.name}`;
  return html`<div class=${staged ? "new-tools card is-staged" : "new-tools card"}>
    <div class="new-tools-text">
      <p class="new-tools-label">
        Automatically enable new tools when ${server.name} updates the tool list
        ${staged && html` <span class="chip chip-staged">${on ? "will be enabled" : "will be disabled"}</span>`}
      </p>
      <p class="new-tools-about" id=${`${id}-about`}>
        ${on
          ? "MCP servers update their tools regularly. We recommend leaving this on so your agents get new tools."
          : `Tools ${server.name} adds later stay disabled until you enable them here. Tools enabled now stay enabled.`}
      </p>
    </div>
    <${Switch} on=${on} label=${`Automatically enable new tools when ${server.name} updates the tool list`}
      text=${on ? "Enabled" : "Disabled"} describedBy=${`${id}-about`} onFlip=${onFlip} />
  </div>`;
}

export function DroppedNote({ dropped }) {
  if (dropped.length === 0) return null;
  const n = dropped.length;
  return html`<p class="notice" role="status">${dropped.join(", ")} ${plural(n, "is", "are")} no longer offered, so ${plural(n, "its change was", "their changes were")} dropped.</p>`;
}

export function ApplyBar({ server, edits, phase, drift, onApply, onDiscard, onReview, changesOnly = false, onChangesOnly }) {
  const pending = hasEdits(server, edits);
  if (!pending && phase.kind !== "saved") return null;
  const applying = phase.kind === "applying";
  const held = drift !== null && !drift.reviewed;
  const statusID = `apply-status-${server.name}`;
  // Buttons that vanish on save hand focus to the status, so a keyboard user hears where they are.
  return html`<div class=${pending ? "apply-bar" : "apply-bar is-saved"} role="region" aria-label="Changes to tools"
      data-refocus=${statusID}>
    ${drift && html`<${DriftNotice} drift=${drift} onReview=${onReview} />`}
    <p class="apply-status" role="status" id=${statusID} tabindex="-1">
      ${applying ? "Applying…" : pending ? editSummary(editCounts(server, edits), server.name) : "Saved. Agents see the change now."}
    </p>
    ${pending && html`<${ChangesToggle} counts=${editCounts(server, edits)} on=${changesOnly} onToggle=${onChangesOnly} />`}
    ${phase.kind === "failed" && html`<div class="apply-error" role="alert"><${MessageBody} message=${phase.message} /></div>`}
    ${pending && html`<div class="apply-actions">
      <button type="button" class="button secondary" aria-disabled=${String(applying)} onClick=${applying ? null : onDiscard}>
        Discard
      </button>
      <button type="button" class="button" aria-label=${`Apply changes to ${server.name}`} disabled=${held}
        aria-disabled=${String(applying)} onClick=${applying ? null : onApply}>
        Apply
      </button>
    </div>`}
  </div>`;
}

const DRIFT_STATES = { visible: "disabled", hidden: "enabled" };
const DRIFT_MODES = {
  visible: "New tools are now enabled automatically.",
  hidden: "New tools now stay disabled until you enable them.",
};

// Apply writes the whole list, so it waits until the user has seen what changed under their edits.
function DriftNotice({ drift, onReview }) {
  const { newTools, listing, added, removed } = drift.change;
  const state = DRIFT_STATES[listing];
  return html`<div class="drift" role="alert">
    <p>These settings changed outside this page. Apply keeps their changes plus yours; Discard drops yours.</p>
    ${drift.reviewed
      ? html`<ul class="drift-list">
          ${newTools !== null && html`<li key="mode">${DRIFT_MODES[newTools]}</li>`}
          ${added.map((n) => html`<li key=${"+" + n}>Now ${state}: <code>${n}</code></li>`)}
          ${removed.map((n) => html`<li key=${"-" + n}>No longer ${state}: <code>${n}</code></li>`)}
        </ul>`
      : html`<button type="button" class="button secondary" onClick=${onReview}>Review</button>`}
  </div>`;
}

function ChangesToggle({ counts, on, onToggle }) {
  const rows = counts.hide + counts.show;
  if (rows === 0) return null;
  return html`<button type="button" class="link changes-toggle" aria-pressed=${String(on)} onClick=${() => onToggle(!on)}>
    ${on ? "Show all tools" : `Show ${rows} tool ${plural(rows, "change")}`}
  </button>`;
}
