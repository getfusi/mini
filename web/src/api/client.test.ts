import assert from "node:assert/strict";
import { test, vi } from "vitest";
import { callTool, openedBySignIn, startSession, touchThrottle } from "./client.ts";

test("touchThrottle sends at most once a minute", () => {
  let now = 0;
  let sent = 0;
  const touch = touchThrottle(
    () => sent++,
    () => now,
  );
  touch();
  now = 59_999;
  touch();
  assert.equal(sent, 1);
  now = 60_000;
  touch();
  assert.equal(sent, 2);
});

test("callTool stays a cancel when the call is aborted while its reply arrives", async () => {
  const aborted = new DOMException("The operation was aborted.", "AbortError");
  vi.stubGlobal("fetch", async () => ({ ok: true, status: 200, json: () => Promise.reject(aborted) }));
  await assert.rejects(callTool({ tool: "get_note", args: {} }), { name: "AbortError" });
});

test("startSession marks the session as opened by a sign-in only for login=1", async () => {
  vi.stubGlobal("fetch", async () => Response.json({ bearer: "b", server: "linear" }));
  for (const [flag, want] of [
    ["1", true],
    ["again", false],
    ["<b>hi</b>", false],
    [null, false],
  ] as const) {
    history.replaceState(null, "", `/#t=entry&s=linear${flag === null ? "" : `&login=${encodeURIComponent(flag)}`}`);
    await startSession();
    assert.equal(openedBySignIn(), want, `login=${String(flag)}`);
  }
});

test("startSession after a reload resumes the tab's session, and a tab that never had one has ended", async () => {
  await assert.rejects(startSession(), { code: "session_expired" });
  vi.stubGlobal("fetch", async () => Response.json({ bearer: "b", server: "linear" }));
  history.replaceState(null, "", "/#t=entry&s=linear");
  assert.equal(await startSession(), "linear");
  vi.stubGlobal("fetch", async () => assert.fail("a reload must not spend another entry"));
  assert.equal(await startSession(), "linear");
});
