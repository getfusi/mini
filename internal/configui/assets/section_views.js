import { h } from "./vendor/preact.js";
import htm from "./vendor/htm.js";
import { bulkLabel, enabledLine } from "./listing.js";
import { willHide } from "./hiding.js";

const html = htm.bind(h);

// While a filter is on, every section with matches stays open, so its toggle does nothing.
export function SectionHeader({ id, listID, section, open, filtered, edits, onSetMany, onCollapse }) {
  const enabled = section.tools.filter((t) => !willHide(t, edits)).length;
  const pending = section.tools.filter((t) => willHide(t, edits) !== t.hidden).length;
  const count = enabledLine({ tools: section.tools, enabled, filtered });
  // Both buttons stay put when one has nothing left to change, so focus stays on the one pressed.
  const bulk = (verb, count, hide) => html`<button
    type="button"
    class="flip"
    aria-label=${`${bulkLabel({ verb, count, filtered })} in ${section.heading}`}
    aria-disabled=${String(count === 0)}
    onClick=${count === 0 ? null : () => onSetMany(section.tools, hide)}
  >${bulkLabel({ verb, count, filtered })}</button>`;
  return html`<header class="section-header">
    <h2 class="section-heading">
      <button
        type="button"
        class="section-toggle"
        id=${id}
        aria-expanded=${String(open)}
        aria-controls=${listID}
        aria-describedby=${`${id}-about`}
        aria-disabled=${filtered ? "true" : null}
        onClick=${filtered ? null : () => onCollapse(section.kind)}
      >
        <span class="section-title"><${SectionMark} kind=${section.kind} />${section.heading}</span>
        <span class="section-count">${open || pending === 0 ? count : `${count} · ${pending} pending`}</span>
      </button>
    </h2>
    <p class="section-about" id=${`${id}-about`}>${section.about}</p>
    <div class="section-actions">
      ${bulk("Disable", enabled, true)}
      ${bulk("Enable", section.tools.length - enabled, false)}
    </div>
  </header>`;
}

const MARKS = {
  read: html`<circle cx="10.5" cy="10.5" r="6" /><path d="M15 15l4.5 4.5" />`,
  write: html`<path d="M4.5 19.5h4l11-11-4-4-11 11z" /><path d="M13.5 6.5l4 4" />`,
  destructive: html`<path d="M4 7h16M10 7V4h4v3M6.5 7l1 13h9l1-13" />`,
  unlabelled: html`<path d="M8.5 8.7a3.5 3.5 0 1 1 4.9 3.2c-.9.4-1.4 1.1-1.4 2v.6" /><path d="M12 18.7v.1" />`,
};

export function SectionMark({ kind }) {
  return html`<span class=${`cap-mark section-mark section-mark-${kind}`} aria-hidden="true">
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">${MARKS[kind]}</svg>
  </span>`;
}

export function Badge({ badge }) {
  if (!badge.tip) return html`<span class=${`chip chip-${badge.tone}`}>${badge.label}</span>`;
  // The tip repeats what the open row shows, so it stays out of the row button's accessible name.
  return html`<span class=${`chip chip-${badge.tone} has-tip`}>
    ${badge.label}
    <span class="tooltip" aria-hidden="true">${badge.tip}</span>
  </span>`;
}
