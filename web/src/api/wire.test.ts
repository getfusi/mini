import { assert, expectTypeOf, test } from "vitest";
import applyRequest from "../../../internal/configui/testdata/wire/apply_request.json";
import applyReply from "../../../internal/configui/testdata/wire/apply.json";
import callRequest from "../../../internal/configui/testdata/wire/call_request.json";
import callReply from "../../../internal/configui/testdata/wire/call.json";
import enums from "../../../internal/configui/testdata/wire/enums.json";
import errorReply from "../../../internal/configui/testdata/wire/error.json";
import serverReply from "../../../internal/configui/testdata/wire/server.json";
import minimalServerReply from "../../../internal/configui/testdata/wire/server_minimal.json";
import sessionReply from "../../../internal/configui/testdata/wire/session.json";
import { SERVER_NAME } from "../model/util.ts";
import {
  COMMAND_PROBLEMS,
  NEW_TOOLS_MODES,
  STATES,
  type ApplyRequest,
  type CallRequest,
  type CallResult,
  type ErrorReply,
  type ServerView,
  type Session,
  type Tool,
} from "./types.ts";

// A JSON import types its strings as string, so the wire types' string unions are widened to compare.
type Wire<T> = T extends string
  ? string
  : T extends readonly (infer Item)[]
    ? Wire<Item>[]
    : T extends object
      ? { [K in keyof T]-?: Wire<T[K]> }
      : T;

type RequiredKeys<T> = { [K in keyof T]-?: object extends Pick<T, K> ? never : K }[keyof T];

// The keys must match both ways, since a renamed optional field would otherwise still type-check.
test("the wire types name exactly the keys the Go handlers send and accept", () => {
  expectTypeOf<keyof typeof sessionReply>().toEqualTypeOf<keyof Session>();
  expectTypeOf<keyof typeof serverReply>().toEqualTypeOf<keyof ServerView>();
  expectTypeOf<keyof (typeof serverReply.tools)[number]>().toEqualTypeOf<keyof Tool>();
  expectTypeOf<keyof typeof applyReply>().toEqualTypeOf<keyof ServerView>();
  expectTypeOf<keyof typeof applyRequest>().toEqualTypeOf<keyof ApplyRequest>();
  expectTypeOf<keyof typeof callRequest>().toEqualTypeOf<keyof CallRequest>();
  expectTypeOf<keyof typeof callReply>().toEqualTypeOf<keyof CallResult>();
  expectTypeOf<keyof typeof errorReply>().toEqualTypeOf<keyof ErrorReply>();
});

// A reply with nothing optional set shows which keys Go always sends, so omitempty and "?" can't disagree.
test("the wire types make required exactly the keys Go always sends", () => {
  expectTypeOf<keyof typeof minimalServerReply>().toEqualTypeOf<RequiredKeys<ServerView>>();
  expectTypeOf<keyof (typeof minimalServerReply.tools)[number]>().toEqualTypeOf<RequiredKeys<Tool>>();
});

test("the wire types give each key the type the Go handlers send", () => {
  expectTypeOf(sessionReply).toExtend<Wire<Session>>();
  expectTypeOf(serverReply).toExtend<Wire<ServerView>>();
  expectTypeOf(applyReply).toExtend<Wire<ServerView>>();
  expectTypeOf(applyRequest).toExtend<Wire<ApplyRequest>>();
  expectTypeOf(callRequest).toExtend<Wire<CallRequest>>();
  expectTypeOf(callReply).toExtend<Wire<CallResult>>();
  expectTypeOf(errorReply).toExtend<Wire<ErrorReply>>();
});

test("the page knows every state, command problem and new-tools mode mini sends", () => {
  assert.deepEqual(STATES.toSorted(), enums.states);
  assert.deepEqual(COMMAND_PROBLEMS.toSorted(), enums.command_problems);
  assert.deepEqual(NEW_TOOLS_MODES.toSorted(), enums.new_tools);
});

test("the page checks a server name with the same pattern as mini", () => {
  assert.equal(SERVER_NAME.source, enums.server_name);
});
