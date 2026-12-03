import { test } from "vitest";
import assert from "node:assert/strict";
import { isServerName, toggled } from "./util.ts";

test("toggled opens a closed name and closes an open one, leaving the others", () => {
  const open = toggled(new Set(["a"]), "b");
  assert.deepEqual([...open], ["a", "b"]);
  assert.deepEqual([...toggled(open, "a")], ["b"]);
});

test("isServerName accepts only what mini accepts as a server name", () => {
  for (const name of ["linear", "my-server", "a_b", "_private", "Neon2"]) assert.ok(isServerName(name), name);
  for (const name of ["", "a__b", "trailing_", "a b", "x`; rm -rf ~", "../etc", null])
    assert.ok(!isServerName(name), String(name));
});
