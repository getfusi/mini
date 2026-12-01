import { h } from "./vendor/preact.js";
import htm from "./vendor/htm.js";
import { formatSchema, hasUnlistedFields, previewText, schemaFields, toolBadges } from "./model.js";
import { FieldName, FieldNotes } from "./field_views.js";
import { InvokePanel } from "./invoke_views.js";
import { Badge } from "./section_views.js";
import { Highlighted, RichText } from "./text_views.js";

const html = htm.bind(h);

export function Badges({ tool }) {
  return toolBadges(tool).map((b) => html`<${Badge} key=${b.label} badge=${b} />`);
}

export function ToolItem({ tool, panelID, open, onToggle, hiding, onFlip, server, runs, hintID, query = "" }) {
  const staged = hiding !== tool.hidden;
  const classes = ["tool", open && "open", hiding && "is-hidden", staged && "is-staged"].filter(Boolean).join(" ");
  const tabIndex = hintID ? 0 : -1;

  const titled = tool.title !== "" && tool.title !== tool.name;
  // Kept out of the button's name: the open row reads out the whole description.
  const preview = previewText(tool.description);
  return html`<li class=${classes} data-tool=${tool.name}>
    <div class="tool-line">
      <button
        type="button"
        class="tool-row"
        tabindex=${tabIndex}
        aria-describedby=${hintID}
        aria-expanded=${String(open)}
        aria-controls=${panelID}
        onClick=${() => onToggle(tool.name)}
      >
        <span class="tool-head">
          ${titled
            ? html`<span class="tool-label"><${Highlighted} text=${tool.title} query=${query} /></span>`
            : html`<span class="tool-name"><${Highlighted} text=${tool.name} query=${query} /></span>`}
          ${staged && html`<span class="chip chip-staged">${hiding ? "will be disabled" : "will be enabled"}</span>`}
          <${Badges} tool=${tool} />
        </span>
        ${titled && html`<span class="tool-name tool-sub"><${Highlighted} text=${tool.name} query=${query} /></span>`}
        ${!open && preview && html`<span class="tool-preview" aria-hidden="true"><${RichText} text=${preview} query=${query} /></span>`}
      </button>
      <${EnabledSwitch} tool=${tool} enabled=${!hiding} onFlip=${onFlip} tabIndex=${tabIndex} />
    </div>
    ${open && html`<${ToolDetails} id=${panelID} tool=${tool} server=${server} runs=${runs} query=${query} />`}
  </li>`;
}

function EnabledSwitch({ tool, enabled, onFlip, tabIndex }) {
  return html`<${Switch} on=${enabled} label=${`Enable ${tool.name}`} text=${enabled ? "Enabled" : "Disabled"}
    tabIndex=${tabIndex} onFlip=${() => onFlip(tool)} />`;
}

// Space flips the switch; Enter, which opens a row, is kept from flipping it by accident.
export function Switch({ on, label, text, onFlip, tabIndex = 0, describedBy = null }) {
  return html`<button
    type="button"
    role="switch"
    class="switch"
    tabindex=${tabIndex}
    aria-checked=${String(on)}
    aria-label=${label}
    aria-describedby=${describedBy}
    onKeyDown=${(e) => e.key === "Enter" && e.preventDefault()}
    onClick=${onFlip}
  >
    <span class="switch-track" aria-hidden="true"><span class="switch-thumb"></span></span>
    <span class="switch-text" aria-hidden="true">${text}</span>
  </button>`;
}

// tool is one entry of serverTools(server), so every text field is already a string.
function ToolDetails({ id, tool, server, runs, query }) {
  return html`<div class="tool-details" id=${id}>
    ${tool.description && html`<p class="description"><${RichText} text=${tool.description} query=${query} /></p>`}
    <${SchemaJSON} summary="Input JSON schema" schema=${tool.inputSchema} />
    <details>
      <summary>Annotations</summary>
      <pre>${Object.keys(tool.annotations).length > 0 ? formatSchema(tool.annotations) : "None"}</pre>
    </details>
    <${InvokePanel} server=${server} tool=${tool} idPrefix=${id} runs=${runs} />
    ${tool.outputSchema && html`<${SchemaSection} title="Output" schema=${tool.outputSchema} empty="No fields." />`}
  </div>`;
}

function SchemaSection({ title, schema, empty }) {
  const fields = schemaFields(schema);
  return html`<section class="schema">
    <h3>${title}</h3>
    ${fields.length > 0
      ? html`<${FieldList} fields=${fields} />`
      : html`<p class="muted">${hasUnlistedFields(schema) ? "See the JSON schema." : empty}</p>`}
    <${SchemaJSON} summary="JSON schema" schema=${schema} />
  </section>`;
}

function SchemaJSON({ summary, schema }) {
  if (schema === undefined) return null;
  return html`<details>
    <summary>${summary}</summary>
    <pre>${formatSchema(schema)}</pre>
  </details>`;
}

function FieldList({ fields }) {
  return html`<dl class="fields">
    ${fields.map((f) => html`<${Field} key=${f.name} field=${f} />`)}
  </dl>`;
}

function Field({ field }) {
  return html`<dt><${FieldName} field=${field} /></dt>
    <dd><${FieldNotes} field=${field} /></dd>`;
}
