import { test } from "vitest";
import assert from "node:assert/strict";
import { codeSpans, nameList, type MessagePart } from "./message.ts";

test("codeSpans splits backtick spans out as code and leaves a lone backtick as text", () => {
  assert.deepEqual(codeSpans("Use `save_label` now"), [
    { text: "Use ", code: false },
    { text: "save_label", code: true },
    { text: " now", code: false },
  ]);
  assert.deepEqual(codeSpans("a ` b"), [{ text: "a ` b", code: false }]);
});

test("nameList shows up to five names, and otherwise four and how many more", () => {
  const names = (n: number): string[] => Array.from({ length: n }, (_, i) => `t${i}`);
  const words = (parts: MessagePart[]): string =>
    parts.map((p) => (typeof p === "string" ? p : "code" in p ? p.code : p.link)).join("");
  assert.equal(words(nameList(names(1))), "t0");
  assert.equal(words(nameList(names(5))), "t0, t1, t2, t3 and t4");
  assert.equal(words(nameList(names(7))), "t0, t1, t2, t3 and 3 more");
});
