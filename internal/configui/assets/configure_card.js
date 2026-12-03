import { html } from "./views.js";
import { plural, serverTools } from "./model.js";
import { absentNames, savedNewTools } from "./hiding.js";
import { filterID, SECTIONS, sectionID } from "./listing.js";
import { SectionMark } from "./section_views.js";

export function toolCounts(server) {
  const tools = serverTools(server);
  const byKind = Object.fromEntries(SECTIONS.map((s) => {
    const kind = tools.filter((t) => t.kind === s.kind);
    return [s.kind, { total: kind.length, on: kind.filter((t) => !t.hidden).length }];
  }));
  return { total: tools.length, on: tools.filter((t) => !t.hidden).length, byKind };
}

export function toolSummary(server, { total, on } = toolCounts(server)) {
  if (total === 0) return `${server.name} offers no tools.`;
  if (on === total) return total === 1 ? "The 1 tool is enabled." : `All ${total} tools are enabled.`;
  return `${on} of ${total} ${plural(total, "tool")} ${plural(on, "is", "are")} enabled.`;
}

export function absentSummary(server) {
  const n = absentNames(server).length;
  if (n === 0) return "";
  const state = savedNewTools(server) === "hidden" ? "enabled" : "disabled";
  const outcome = state === "enabled" ? "be enabled" : "stay disabled";
  return `${n} ${state} ${plural(n, "tool")} ${plural(n, "isn't", "aren't")} offered by ${server.name} right now. ` +
    `${plural(n, "It'll", "They'll")} ${outcome} if ${plural(n, "it comes", "they come")} back.`;
}

export function configureLayout({ greeted, reviewing }) {
  if (!greeted) return "page";
  return reviewing ? "open" : "folded";
}

function KindCount({ server, section, count, open, onExpand }) {
  const label = html`<${SectionMark} kind=${section.kind} />${`${section.heading}: ${count.on} of ${count.total} enabled`}`;
  return open
    ? html`<a class="kind-count" href=${`#${sectionID(server, section.kind)}`} onClick=${() => onExpand(section.kind)}>${label}</a>`
    : html`<span class="kind-count">${label}</span>`;
}

export function ConfigureCard({ server, open, onReview, onExpand, children }) {
  const counts = toolCounts(server);
  return html`<section class="card configure" aria-labelledby="configure-heading">
    <header class="configure-header">
      <h2 id="configure-heading">Configure tools</h2>
      <span class="optional">Optional</span>
      ${!open && counts.total > 0 && html`<button type="button" class="button secondary review-tools" data-review
        data-refocus=${filterID(server)} onClick=${onReview}>Review</button>`}
    </header>
    <p class="configure-summary">${toolSummary(server, counts)}</p>
    ${!open && absentSummary(server) && html`<p class="configure-absent">${absentSummary(server)}</p>`}
    ${counts.total > 0 && html`<p class="kind-counts">
      ${SECTIONS.filter((s) => counts.byKind[s.kind].total > 0).map((s) => html`<${KindCount} key=${s.kind} server=${server}
        section=${s} count=${counts.byKind[s.kind]} open=${open} onExpand=${onExpand} />`)}
    </p>`}
    ${open && html`<div class="configure-body">
      <p class="purpose-note">Nothing changes until you click Apply. Labels come from the server and are hints.</p>
      ${children}
    </div>`}
  </section>`;
}
