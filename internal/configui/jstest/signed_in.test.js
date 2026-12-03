import { test } from "node:test";
import assert from "node:assert/strict";
import { html } from "../assets/views.js";
import { NotReady, SignedInPanel, SignInFailedPanel, signInOutcome } from "../assets/signed_in.js";
import { renderTree } from "./render.js";

const tools = (enabled, disabled) => [
  ...Array.from({ length: enabled }, (_, i) => ({ name: `on_${i}`, hidden: false })),
  ...Array.from({ length: disabled }, (_, i) => ({ name: `off_${i}`, hidden: true })),
];
const ready = (enabled, disabled = 0) => ({ name: "linear", state: "ready", listed: [], tools: tools(enabled, disabled) });

function panel(server, view = html`<${SignedInPanel} name="linear" server=${server} />`) {
  const { texts, elements } = renderTree(view);
  const text = (e) => [e?.props.children].flat().filter((c) => typeof c === "string").join("").trim();
  const label = elements.find((e) => e.props?.class === "sign-in-label");
  return { texts: texts.map((t) => t.trim()).filter(Boolean), heading: text(elements.find((e) => e.type === "h1")), status: text(label) };
}

test("A sign-in says the server is connected, names it and its host, and says the tab can close", () => {
  const { heading, status, texts } = panel({ ...ready(69), host: "mcp.linear.app" });
  assert.equal(status, "Connected");
  assert.equal(heading, "linear");
  assert.deepEqual(texts.slice(2), ["mcp.linear.app", "You can close this tab."]);
});

test("A stdio server has no host to show", () => {
  assert.deepEqual(panel(ready(3)).texts.slice(2), ["You can close this tab."]);
});

test("A connect that fails after the sign-in says so above the server's notice; a rejected login says the sign-in failed", () => {
  const failed = panel(null, html`<${SignInFailedPanel} server=${{ name: "linear", state: "failed", last_error: "boom" }} />`);
  assert.equal(failed.status, "Couldn't connect");
  assert.equal(failed.heading, "linear");
  const rejected = panel(null, html`<${SignInFailedPanel} server=${{ name: "linear", state: "needs_auth" }} />`);
  assert.equal(rejected.status, "Sign-in failed");
  assert.ok(rejected.texts.some((t) => t.includes("mini auth linear")), JSON.stringify(rejected.texts));
});

test("Until the tools arrive the panel says it is loading them, never a count of zero", () => {
  for (const server of [null, { name: "linear", state: "connecting", tools: [] }]) {
    const { texts } = panel(server);
    assert.ok(texts.includes("Loading tools…"), `server ${JSON.stringify(server)}: got ${JSON.stringify(texts)}`);
    assert.ok(!texts.some((t) => /\b0\b/.test(t)), `server ${JSON.stringify(server)}: got ${JSON.stringify(texts)}`);
  }
});

test("A connect that fails after the sign-in is a failure, so the page shows the server's notice instead", () => {
  const failing = [
    { name: "linear", state: "failed" },
    { name: "linear", state: "needs_auth" },
    { name: "linear", state: "connecting", retrying: true },
    { name: "linear", state: "connecting", last_error: "connection refused" },
    { name: "linear", state: "connecting", command: "npx", command_problem: "not_on_path" },
  ];
  for (const server of failing) assert.equal(signInOutcome(server), "failed", JSON.stringify(server));
  assert.equal(signInOutcome(null), "loading");
  assert.equal(signInOutcome({ name: "linear", state: "connecting" }), "loading");
  assert.equal(signInOutcome(ready(1)), "ready");
});

test("A server that fails after a sign-in shows the failed sign-in panel; opened without one, its header and notice", () => {
  const server = { name: "linear", state: "failed", last_error: "boom" };
  const lines = (signedIn) => renderTree(NotReady({ name: "linear", server, signedIn })).texts.map((t) => t.trim()).filter(Boolean);
  assert.ok(lines(true).includes("Couldn't connect"), JSON.stringify(lines(true)));
  assert.ok(!lines(false).includes("Couldn't connect") && lines(false).includes("failed"), JSON.stringify(lines(false)));
});
