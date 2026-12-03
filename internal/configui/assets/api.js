import { isServerName } from "./model.js";

const BEARER_KEY = "mini-bearer";
const SERVER_KEY = "mini-server";
const LOGIN_KEY = "mini-login";

export class APIError extends Error {
  constructor(body) {
    super(body?.message || "Request failed.");
    this.code = body?.error;
    this.command = body?.command;
  }
}

export async function startSession() {
  const fragment = new URLSearchParams(location.hash.slice(1));
  const entry = fragment.get("t");
  if (!entry) return;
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
  const session = await resp.json();
  sessionStorage.setItem(BEARER_KEY, session.bearer);
  sessionStorage.setItem(SERVER_KEY, session.servers?.[0] ?? "");
}

// The session's server, kept so the reopen instruction can name it after the session has ended.
export function sessionServer() {
  return sessionStorage.getItem(SERVER_KEY) || "";
}

export function openedBySignIn() {
  return sessionStorage.getItem(LOGIN_KEY) === "1";
}

async function request(path, init = {}) {
  const bearer = sessionStorage.getItem(BEARER_KEY) || "";
  const resp = await fetch(path, { ...init, headers: { ...init.headers, Authorization: "Bearer " + bearer } });
  if (resp.status === 401) throw new APIError({ error: "session_expired" });
  // A cancelled call can abort while its body arrives; that must stay a cancel, not an empty reply.
  const body = await resp.json().catch((err) => {
    if (err?.name === "AbortError") throw err;
    return null;
  });
  if (!resp.ok) throw new APIError(body);
  return body;
}

function getJSON(path) {
  return request(path);
}

function postJSON(path, body, signal) {
  return request(path, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), signal,
  });
}

export function listServers() {
  return getJSON("/api/servers");
}

export function getServer(name) {
  return getJSON("/api/server?server=" + encodeURIComponent(name));
}

export function applyPermissions(name, permissions) {
  return postJSON("/api/apply?server=" + encodeURIComponent(name), permissions);
}

// Aborting signal cancels the upstream call too.
export function callTool({ server, tool, args, signal }) {
  return postJSON("/api/call", { server, tool, arguments: args }, signal);
}

export function touch() {
  return postJSON("/api/touch", {});
}

const TOUCH_INTERVAL_MS = 60_000;

// The session expires after an hour without a POST, so a long edit keeps it alive, once a minute at most.
export function touchThrottle(send, now = Date.now) {
  let last = -Infinity;
  return () => {
    if (now() - last < TOUCH_INTERVAL_MS) return;
    last = now();
    send();
  };
}
