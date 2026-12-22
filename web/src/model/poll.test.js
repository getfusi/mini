import { onTestFinished, test, vi } from "vitest";
import assert from "node:assert/strict";
import { APIError } from "../api/client.ts";
import { editor, EDITOR_START, hasEdits } from "./permission_edits.ts";
import { pollDelay, pollServer } from "./poll.ts";
import { serverTools } from "./tools.ts";

const VIEW = {
  name: "linear",
  state: "ready",
  permissions: { new_tools: "enabled", tools: {} },
  tools: [{ name: "list_issues", permission: "enabled" }],
};
const internal = () => new APIError({ error: "internal", message: "read linear.yaml: input/output error" });
const offline = () => new TypeError("Failed to fetch");

function startPoll(replies, { hidden = false } = {}) {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const page = { views: [], troubles: [], fatal: null, fetches: 0, generation: { current: 0 } };
  const win = new EventTarget();
  const doc = Object.assign(new EventTarget(), { hidden });
  const fetchServer = async () => {
    const reply = replies[page.fetches++] ?? VIEW;
    if (reply instanceof Error) throw reply;
    return reply;
  };
  page.stop = pollServer({
    generation: page.generation,
    fetchServer,
    window: win,
    document: doc,
    onView: (v) => page.views.push(v),
    onTrouble: (e) => page.troubles.push(e),
    onFatal: (e) => (page.fatal = e),
  });
  page.win = win;
  page.doc = doc;
  onTestFinished(() => {
    page.stop();
    vi.useRealTimers();
  });
  return page;
}

async function advance(ms) {
  await vi.advanceTimersByTimeAsync(ms);
}

test("a failed poll keeps the page and its staged edits, retries, and picks up the next view", async () => {
  const page = startPoll([VIEW, offline(), { ...VIEW }]);
  await advance(0);
  assert.equal(page.views.length, 1);
  let state = editor(EDITOR_START, { type: "offered", server: page.views[0] });
  state = editor(state, { type: "flip", tool: serverTools(page.views[0])[0], server: page.views[0] });
  await advance(5000);
  assert.equal(page.fatal, null, "a dropped connection must not replace the page with an error");
  assert.deepEqual(page.troubles, [], "one failure says nothing yet");
  await advance(1000);
  assert.equal(page.views.length, 2, "the retry a second later should deliver the next view");
  state = editor(state, { type: "offered", server: page.views[1] });
  assert.ok(hasEdits(page.views[1], state.edits), "the staged flip should survive the failed poll");
});

test("an ended session still ends the page and stops polling", async () => {
  const page = startPoll([new APIError({ error: "session_expired" })]);
  await advance(0);
  assert.equal(page.fatal?.code, "session_expired");
  await advance(60_000);
  assert.equal(page.fetches, 1, "an ended session must not keep polling");
});

test("a server removed from mini ends the page at once", async () => {
  const page = startPoll([VIEW, new APIError({ error: "not_found", message: "linear is no longer in mini." })]);
  await advance(0);
  assert.equal(page.views.length, 1);
  await advance(5000);
  assert.equal(page.fatal?.code, "not_found");
  assert.deepEqual(page.troubles, []);
});

test("repeated failures surface the error inline, and a later success clears it", async () => {
  const page = startPoll([VIEW, internal(), offline(), offline(), offline()]);
  await advance(0);
  assert.equal(page.views.length, 1);
  await advance(5000);
  await advance(1000);
  assert.deepEqual(page.troubles, [], "two failures in a row still say nothing");
  await advance(2000);
  assert.equal(page.troubles.length, 1, "the third failure in a row should show the notice");
  assert.ok(page.troubles[0] instanceof TypeError);
  await advance(4000);
  await advance(4000);
  assert.equal(page.troubles.at(-1), null, "a poll that succeeds should clear the notice");
  assert.equal(page.fatal, null, "transient failures, however many, must not end the page");
  assert.equal(page.views.length, 2);
});

test("a poll that began before Apply's reply is dropped, even when it follows a failure", async () => {
  let answer;
  const late = new Promise((resolve) => (answer = resolve));
  const page = startPoll([VIEW, offline(), late]);
  await advance(0);
  assert.equal(page.views.length, 1);
  await advance(5000);
  await advance(1000);
  page.generation.current++;
  answer({ ...VIEW, permissions: { new_tools: "enabled", tools: { stale: "disabled" } } });
  await advance(0); // lets the stale reply be handled before asserting it was dropped
  assert.equal(page.views.length, 1, "a view read before Apply must not overwrite Apply's reply");
  await advance(5000);
  assert.equal(page.views.length, 2, "the poll after Apply should be delivered");
});

test("a hidden tab stops polling and polls at once when shown again", async () => {
  const page = startPoll([VIEW, VIEW]);
  await advance(0);
  assert.equal(page.views.length, 1);
  page.doc.hidden = true;
  await advance(5000);
  assert.equal(page.fetches, 2, "the poll already scheduled runs once");
  await advance(60_000);
  assert.equal(page.fetches, 2, "a hidden tab must not keep polling");
  page.doc.hidden = false;
  page.doc.dispatchEvent(new Event("visibilitychange"));
  await advance(0);
  assert.equal(page.fetches, 3, "showing the tab should poll at once");
  await advance(5000);
  assert.equal(page.fetches, 4, "and then resume the usual schedule");
});

test("focusing the window polls at once", async () => {
  const page = startPoll([VIEW]);
  await advance(0);
  assert.equal(page.views.length, 1);
  page.win.dispatchEvent(new Event("focus"));
  await advance(0);
  assert.equal(page.fetches, 2);
});

test("pollDelay polls every state, fast while something is in progress", () => {
  assert.equal(pollDelay({ state: "connecting" }), 1000);
  assert.equal(pollDelay({ state: "logging_in" }), 1000);
  assert.equal(pollDelay({ state: "connecting", retrying: true }), 5000, "past the startup hold");
  for (const state of ["ready", "needs_login", "failed", "disabled"]) assert.equal(pollDelay({ state }), 5000, state);
});
