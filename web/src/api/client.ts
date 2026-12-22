import { field, isServerName, parseExactJSON, text } from "../model/util.ts";
import type { ApplyRequest, CallRequest, CallResult, ServerView, Session } from "./types.ts";

const BEARER_KEY = "mini-bearer";
const SERVER_KEY = "mini-server";
const LOGIN_KEY = "mini-login";

export class APIError extends Error {
  readonly code: string | undefined;
  readonly command: string | undefined;

  constructor(body: unknown) {
    super(text(field(body, "message")) || "Request failed.");
    this.code = optionalText(field(body, "error"));
    this.command = optionalText(field(body, "command"));
  }
}

function optionalText(value: unknown): string | undefined {
  return typeof value === "string" ? value : undefined;
}

export async function startSession(): Promise<string> {
  const fragment = new URLSearchParams(location.hash.slice(1));
  const entry = fragment.get("t");
  if (!entry) {
    if (!sessionStorage.getItem(BEARER_KEY)) throw new APIError({ error: "session_expired" });
    return sessionServer();
  }
  history.replaceState(null, "", location.pathname);
  const server = fragment.get("s");
  sessionStorage.setItem(SERVER_KEY, isServerName(server) ? server : "");
  sessionStorage.setItem(LOGIN_KEY, fragment.get("login") === "1" ? "1" : "");
  const resp = await fetch("/api/session", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ entry }),
  });
  if (!resp.ok) throw new APIError({ error: "session_expired" });
  const session = replyOf<Session>(await resp.json());
  sessionStorage.setItem(BEARER_KEY, session.bearer);
  sessionStorage.setItem(SERVER_KEY, session.server);
  return session.server;
}

// The session's server, kept so the reopen instruction can name it after the session has ended.
export function sessionServer(): string {
  return sessionStorage.getItem(SERVER_KEY) || "";
}

export function openedBySignIn(): boolean {
  return sessionStorage.getItem(LOGIN_KEY) === "1";
}

// oxlint-disable-next-line typescript/no-unnecessary-type-parameters -- the caller names the Go handler's reply type
function replyOf<Reply>(body: unknown): Reply {
  // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- the one cast to a wire type; wire.test.ts holds the types to the replies
  return body as Reply;
}

interface Request {
  method?: string;
  headers?: Record<string, string>;
  body?: string;
  signal?: AbortSignal | null;
}

async function request<Reply>(path: string, init: Request = {}): Promise<Reply> {
  const bearer = sessionStorage.getItem(BEARER_KEY) || "";
  const resp = await fetch(path, { ...init, headers: { ...init.headers, Authorization: "Bearer " + bearer } });
  if (resp.status === 401) throw new APIError({ error: "session_expired" });
  // A cancelled call can abort while its body arrives; that must stay a cancel, not an empty reply.
  const body: unknown = await resp
    .text()
    .then(parseExactJSON)
    .catch((err: unknown) => {
      if (field(err, "name") === "AbortError") throw err;
      return null;
    });
  if (!resp.ok) throw new APIError(body);
  return replyOf<Reply>(body);
}

function postJSON<Reply>(path: string, body: unknown, signal?: AbortSignal): Promise<Reply> {
  return request(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
    signal: signal ?? null,
  });
}

export function getServer(): Promise<ServerView> {
  return request("/api/server");
}

export function applyPermissions(request: ApplyRequest): Promise<ServerView> {
  return postJSON("/api/apply", request);
}

export interface ToolCall {
  tool: string;
  args: unknown;
  signal?: AbortSignal;
}

// Aborting signal cancels the upstream call too.
export function callTool({ tool, args, signal }: ToolCall): Promise<CallResult> {
  const body: CallRequest = { tool, arguments: args };
  return postJSON("/api/call", body, signal);
}

export function touch(): Promise<unknown> {
  return postJSON("/api/touch", {});
}

const TOUCH_INTERVAL_MS = 60_000;

// The session expires after an hour without a POST, so a long edit keeps it alive, once a minute at most.
export function touchThrottle(send: () => unknown, now: () => number = Date.now): () => void {
  let last = -Infinity;
  return () => {
    if (now() - last < TOUCH_INTERVAL_MS) return;
    last = now();
    send();
  };
}
