import { h } from "./vendor/preact.js";
import htm from "./vendor/htm.js";
import { matchParts } from "./listing.js";
import { codeSpans } from "./model.js";

const html = htm.bind(h);

export function Highlighted({ text, query = "" }) {
  return matchParts(text, query).map((part) => (part.match ? html`<mark>${part.text}</mark>` : part.text));
}

export function MessageBody({ message }) {
  const prose = message.parts.map((part) => (typeof part === "string" ? part : html`<code class="inline-code">${part.code}</code>`));
  return html`<p class="message-prose">${prose}</p>
    ${message.command && html`<p class="command"><code>${message.command}</code></p>`}`;
}

export function RichText({ text, query = "" }) {
  return codeSpans(text).map((span) =>
    span.code
      ? html`<code class="inline-code"><${Highlighted} text=${span.text} query=${query} /></code>`
      : html`<${Highlighted} text=${span.text} query=${query} />`,
  );
}
