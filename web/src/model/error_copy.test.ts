import { test } from "vitest";
import assert from "node:assert/strict";
import { errorMessage, refreshMessage } from "./error_copy.ts";
import { messageText } from "../testing/message_text.ts";

test("errorMessage gives an ended or unreachable page the mini config command for its server", () => {
  assert.equal(
    messageText(errorMessage({ code: "session_expired" }, "linear")),
    "This page's session has ended. To open this page again, run:\n$ mini config linear",
  );
  assert.equal(
    messageText(errorMessage(new TypeError("Failed to fetch"), "linear")),
    "mini isn't reachable. It may have stopped or restarted. To open this page again, run:\n$ mini config linear",
  );
});

test("errorMessage lists the servers when the page never learned its own", () => {
  for (const name of ["", "x`; rm -rf ~"]) {
    assert.equal(
      messageText(errorMessage({ code: "session_expired" }, name)),
      "This page's session has ended. To open this page again, run `mini config` followed by the server's name. " +
        "To see your servers, run:\n$ mini ls",
      name,
    );
  }
  assert.match(
    messageText(errorMessage(new TypeError("Failed to fetch"), "")),
    /^mini isn't reachable\. It may have stopped or restarted\. .*\n\$ mini ls$/,
  );
});

test("refreshMessage says the page may be stale once it has loaded, with the reopen command when mini is unreachable", () => {
  const offline = new TypeError("Failed to fetch");
  const failed = new Error("read linear.yaml: input/output error");
  assert.equal(
    messageText(refreshMessage({ error: offline, name: "linear", loaded: true })),
    "This page can't reach mini, so what it shows may be out of date. It keeps trying; if mini stopped or restarted, " +
      "it won't reconnect. To open this page again, run:\n$ mini config linear",
  );
  assert.equal(
    messageText(refreshMessage({ error: failed, name: "linear", loaded: true })),
    "This page couldn't refresh linear, so what it shows may be out of date. It keeps trying. " +
      "Last error: read linear.yaml: input/output error",
  );
});

test("refreshMessage doesn't call a page that never loaded out of date", () => {
  const offline = new TypeError("Failed to fetch");
  const failed = new Error("read linear.yaml: input/output error");
  assert.equal(
    messageText(refreshMessage({ error: offline, name: "linear", loaded: false })),
    "This page can't reach mini to load linear. It keeps trying; if mini stopped or restarted, it won't reconnect. " +
      "To open this page again, run:\n$ mini config linear",
  );
  assert.equal(
    messageText(refreshMessage({ error: failed, name: "linear", loaded: false })),
    "This page couldn't load linear. It keeps trying. Last error: read linear.yaml: input/output error",
  );
});

test("errorMessage shows the API's own message, and its command when it gives one", () => {
  assert.equal(messageText(errorMessage(new Error("server linear not found"), "linear")), "server linear not found");
  const removed = {
    code: "not_found",
    message: "linear is no longer in mini. To see your servers, run:",
    command: "mini ls",
  };
  assert.equal(
    messageText(errorMessage(removed, "linear")),
    "linear is no longer in mini. To see your servers, run:\n$ mini ls",
  );
});
