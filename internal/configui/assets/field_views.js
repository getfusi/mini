import { h } from "./vendor/preact.js";
import htm from "./vendor/htm.js";
import { RichText } from "./text_views.js";

const html = htm.bind(h);

// field is one entry of schemaFields(schema).
export function FieldName({ field }) {
  return html`<code class="field-name">${field.name}</code>
    <span class="field-type">${field.type}</span>
    ${field.required && html`<span class="chip">required</span>`}`;
}

export function FieldNotes({ field }) {
  return html`${field.description && html`<p class="description"><${RichText} text=${field.description} /></p>`}
    ${field.values.length > 0 && html`<p class="muted">One of: <code>${field.values.join(", ")}</code></p>`}
    ${field.defaultValue !== null && html`<p class="muted">Default: <code>${field.defaultValue}</code></p>`}`;
}
