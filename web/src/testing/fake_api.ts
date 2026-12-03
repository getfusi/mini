import { vi } from "vitest";
import type { CallResult, ServerView, Tool } from "../api/types.ts";
import { field, isArray } from "../model/util.ts";

export type ToolSpec = Partial<Tool> & { name: string };

// Tools default to enabled.
export function readyServer(name: string, tools: ToolSpec[], saved: Partial<ServerView> = {}): ServerView {
  return {
    name,
    state: "ready",
    new_tools: "visible",
    listed: [],
    ...saved,
    tools: tools.map((t) => ({ hidden: false, ...t })),
  };
}

export interface Request {
  path: string;
  body: unknown;
  signal: AbortSignal | null;
  authorization: string | null;
}

export type Body = object | string | number | boolean | null;
// An APIFailure is sent as an error reply; another Error is thrown, as a network failure is.
type Reply = Body | APIFailure | Error | ((request: Request) => Body | Promise<Body>);

export interface FakeAPI {
  readonly requests: Request[];
  // The view /api/server sends; a test changes it to model an edit made elsewhere.
  view: ServerView;
  // A reply that overrides the default for a path, once each in order; an Error is sent as a failure.
  queue: (path: string, ...replies: Reply[]) => void;
  paths: () => string[];
}

export function fakeAPI(server: ServerView): FakeAPI {
  const queued = new Map<string, Reply[]>();
  const requests: Request[] = [];
  const api: FakeAPI = {
    requests,
    view: server,
    queue: (path, ...replies) => queued.set(path, [...(queued.get(path) ?? []), ...replies]),
    paths: () => requests.map((r) => r.path),
  };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
    const { pathname } = new URL(url, "http://mini.test");
    const request = {
      path: pathname,
      body: typeof init.body === "string" ? (JSON.parse(init.body) as unknown) : null,
      signal: init.signal ?? null,
      authorization: new Headers(init.headers).get("Authorization"),
    };
    requests.push(request);
    const reply = queued.get(pathname)?.shift() ?? defaultReply(api, pathname);
    return respond(isReplyFunction(reply) ? await reply(request) : reply);
  });
  return api;
}

function isReplyFunction(reply: Reply): reply is (request: Request) => unknown {
  return typeof reply === "function";
}

function defaultReply(api: FakeAPI, path: string): Reply {
  if (path === "/api/session") return { bearer: "bearer", server: api.view.name };
  if (path === "/api/server") return api.view;
  if (path === "/api/apply") return (request: Request) => applied(api, request.body);
  if (path === "/api/call") return callResult({ content: [{ type: "text", text: "ok" }] });
  return {};
}

// What mini's apply handler answers: the saved permissions, with each tool's state recomputed from them.
function applied(api: FakeAPI, body: unknown): ServerView {
  const { view } = api;
  const mode = field(body, "new_tools");
  const names = field(body, "listed");
  if ((mode !== "visible" && mode !== "hidden") || !isArray(names)) throw new Error("bad apply request");
  const saved = names.map(String);
  const listed = new Set(saved.map((n) => n.toLowerCase()));
  const tools = view.tools.map((t): Tool => ({
    ...t,
    hidden: listed.has(t.name.toLowerCase()) === (mode === "visible"),
  }));
  api.view = { ...view, new_tools: mode, listed: saved, tools };
  return api.view;
}

export function callResult(agent: unknown, raw: unknown = agent): CallResult {
  return { agent, raw, raw_tokens: 10, agent_tokens: 10 };
}

export class APIFailure extends Error {
  readonly status: number;
  readonly body: unknown;

  constructor(status: number, body: unknown) {
    super(`HTTP ${status}`);
    this.status = status;
    this.body = body;
  }
}

export function apiError(status: number, error: string, message = ""): APIFailure {
  return new APIFailure(status, { error, message });
}

function respond(reply: unknown): Response {
  if (reply instanceof APIFailure) return Response.json(reply.body, { status: reply.status });
  if (reply instanceof Error) throw reply;
  return Response.json(reply);
}
