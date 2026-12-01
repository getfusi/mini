import { html, ServerHeader, StatusNotice } from "./views.js";
import { serverStatus } from "./model.js";

// A sign-in only proves the login: the panel waits on the connect after it, and gives way to the
// server's own notice when that connect fails, so it never greets a server that isn't working.
export function signInOutcome(server) {
  if (!server) return "loading";
  if (server.state === "ready") return "ready";
  const waiting = server.state === "logging_in" ||
    (serverStatus(server).kind === "connecting" && !server.retrying && !server.last_error);
  return waiting ? "loading" : "failed";
}

const CHECK = html`<path d="M4.5 12.25l5 5L19.5 6.75" />`;
const CROSS = html`<path d="M6 6l12 12M18 6L6 18" />`;

function SignInStatus({ tone, label, mark }) {
  return html`<p class=${`sign-in-status sign-in-${tone}`} id="sign-in-status">
    <svg class="cap-mark" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${mark}</svg>
    <span class="sign-in-label">${label}</span>
  </p>`;
}

export function SignedInPanel({ name, server }) {
  const ready = signInOutcome(server) === "ready";
  return html`<section class="sign-in" aria-labelledby="sign-in-status sign-in-heading">
    <${SignInStatus} tone="success" label="Connected" mark=${CHECK} />
    <h1 class="rise" id="sign-in-heading">${name}</h1>
    ${server?.host && html`<p class="sign-in-host rise">${server.host}</p>`}
    <p class=${ready ? "sign-in-message rise" : "sign-in-message muted rise"} aria-live="polite">
      ${ready ? "You can close this tab." : "Loading tools…"}
    </p>
  </section>
  <hr class="sign-in-rule sign-in-rule-success" />`;
}

export function SignInFailedPanel({ server }) {
  const label = serverStatus(server).kind === "needs_auth" ? "Sign-in failed" : "Couldn't connect";
  return html`<section class="sign-in" aria-labelledby="sign-in-status sign-in-heading">
    <${SignInStatus} tone="danger" label=${label} mark=${CROSS} />
    <h1 class="rise" id="sign-in-heading">${server.name}</h1>
    ${server.host && html`<p class="sign-in-host rise">${server.host}</p>`}
    <${StatusNotice} server=${server} />
  </section>
  <hr class="sign-in-rule sign-in-rule-danger" />`;
}

export function NotReady({ name, server, signedIn }) {
  if (!server) return html`<p class="muted">Loading ${name}…</p>`;
  if (signedIn) return html`<section class="server"><${SignInFailedPanel} server=${server} /></section>`;
  return html`<section class="server"><${ServerHeader} server=${server} /><${StatusNotice} server=${server} /></section>`;
}
