import { test } from "node:test";
import assert from "node:assert/strict";
import { callTool, openedBySignIn, startSession, touchThrottle } from "../assets/api.js";

test("touchThrottle sends at most once a minute", () => {
  let now = 0;
  let sent = 0;
  const touch = touchThrottle(() => sent++, () => now);
  touch();
  now = 59_999;
  touch();
  assert.equal(sent, 1);
  now = 60_000;
  touch();
  assert.equal(sent, 2);
});

test("callTool stays a cancel when the call is aborted while its reply arrives", async (t) => {
  const aborted = new DOMException("The operation was aborted.", "AbortError");
  globalThis.sessionStorage = { getItem: () => "bearer" };
  t.mock.method(globalThis, "fetch", async () => ({ ok: true, status: 200, json: () => Promise.reject(aborted) }));
  await assert.rejects(callTool({ server: "notes", tool: "get_note", args: {} }), { name: "AbortError" });
});

test("startSession marks the session as opened by a sign-in only for login=1", async (t) => {
  const stored = new Map();
  globalThis.sessionStorage = { getItem: (k) => stored.get(k) ?? null, setItem: (k, v) => stored.set(k, v) };
  globalThis.history = { replaceState: () => {} };
  t.mock.method(globalThis, "fetch", async () => ({ ok: true, json: async () => ({ bearer: "b", servers: ["linear"] }) }));
  for (const [flag, want] of [["1", true], ["again", false], ["<b>hi</b>", false], [null, false]]) {
    globalThis.location = { pathname: "/", hash: "#t=entry&s=linear" + (flag === null ? "" : "&login=" + encodeURIComponent(flag)) };
    await startSession();
    assert.equal(openedBySignIn(), want, `login=${flag}`);
  }
});
