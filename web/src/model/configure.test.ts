import assert from "node:assert/strict";
import { test } from "vitest";
import type { Permission, ServerView } from "../api/types.ts";
import { readyServer } from "../testing/fake_api.ts";
import { absentSummary, configureLayout, toolCounts, toolSummary } from "./configure.ts";

const HINTS = {
  read: { readOnlyHint: true },
  write: { readOnlyHint: false, destructiveHint: false },
  destructive: { readOnlyHint: false, destructiveHint: true },
  unlabelled: undefined,
};
type Kind = keyof typeof HINTS;
const linear = (kinds: Kind[], disabled = 0, saved: Partial<ServerView> = {}): ServerView =>
  readyServer(
    "linear",
    kinds.map((kind, i) => ({
      name: `t${i}`,
      permission: i < disabled ? "disabled" : "enabled",
      annotations: HINTS[kind],
    })),
    saved,
  );
const MIX: Kind[] = [
  "read",
  "read",
  "read",
  "read",
  "write",
  "write",
  "write",
  "destructive",
  "destructive",
  "unlabelled",
  "unlabelled",
];

test("after a sign-in the tool list starts folded in the card; mini config, with nothing to greet, shows the plain page", () => {
  assert.equal(configureLayout({ greeted: true, reviewing: false }), "folded");
  assert.equal(configureLayout({ greeted: true, reviewing: true }), "open");
  assert.equal(configureLayout({ greeted: false, reviewing: false }), "page");
  assert.equal(configureLayout({ greeted: false, reviewing: true }), "page");
});

test("the summary says how many tools are enabled", () => {
  assert.equal(toolSummary(linear(MIX)), "All 11 tools are enabled.");
  assert.equal(toolSummary(linear(MIX, 2)), "9 of 11 tools are enabled.");
  assert.equal(toolSummary(linear(["read"])), "The 1 tool is enabled.");
  assert.equal(toolSummary(linear(["read", "read"], 1)), "1 of 2 tools is enabled.");
  assert.equal(toolSummary(linear([])), "linear offers no tools.");
});

test("one helper counts the tools enabled, in all and of each kind", () => {
  assert.deepEqual(toolCounts(linear(MIX, 2)), {
    total: 11,
    on: 9,
    byKind: {
      read: { total: 4, on: 2 },
      write: { total: 3, on: 3 },
      destructive: { total: 2, on: 2 },
      unlabelled: { total: 2, on: 2 },
    },
  });
});

test("the card says how many saved tools the server doesn't offer, and what happens if they come back", () => {
  const withAbsent = (names: string[], line: Permission = "disabled"): string =>
    absentSummary(
      linear(["read"], 0, {
        permissions: {
          new_tools: line === "disabled" ? "enabled" : "disabled",
          tools: Object.fromEntries(names.map((name): [string, Permission] => [name, line])),
        },
      }),
    );
  assert.equal(
    withAbsent(["gone", "old", "older"]),
    "3 disabled tools aren't offered by linear right now. They'll stay disabled if they come back.",
  );
  assert.equal(
    withAbsent(["gone"]),
    "1 disabled tool isn't offered by linear right now. It'll stay disabled if it comes back.",
  );
  assert.equal(
    withAbsent(["t0", "gone", "old"], "enabled"),
    "2 enabled tools aren't offered by linear right now. They'll be enabled if they come back.",
  );
  assert.equal(withAbsent(["T0"]), "", "a saved name the server offers, in any case, isn't absent");
});
