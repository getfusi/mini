import { getServer } from "../api/client.ts";
import type { ServerView, State } from "../api/types.ts";
import { field } from "./util.ts";

const FAST_POLL_MS: Partial<Record<State, number>> = { connecting: 1000, logging_in: 1000 };
const SLOW_POLL_MS = 5000;
const RETRY_MS = [1000, 2000, 4000];
const FAILURES_BEFORE_NOTICE = 3;
const PAGE_ENDING_CODES: ReadonlySet<unknown> = new Set(["session_expired", "not_found"]);

// Every state keeps polling, so a fix or an edit made in the terminal shows up without a reload.
export function pollDelay(server: ServerView): number {
  if (server.state === "ready" || server.retrying) return SLOW_POLL_MS;
  return FAST_POLL_MS[server.state] ?? SLOW_POLL_MS;
}

export interface PollOptions {
  generation: { current: number };
  fetchServer?: () => Promise<ServerView>;
  window?: EventTarget;
  document?: EventTarget & { hidden: boolean };
  onView: (view: ServerView) => void;
  onTrouble: (err: unknown) => void;
  onFatal: (err: unknown) => void;
}

interface Poll {
  stopped: boolean;
  loading: boolean;
  timer: ReturnType<typeof setTimeout> | undefined;
  failures: number;
  hidden: () => boolean;
}

export function pollServer(options: PollOptions): () => void {
  const { window: win = globalThis.window, document: doc = globalThis.document } = options;
  const poll: Poll = { stopped: false, loading: false, timer: undefined, failures: 0, hidden: () => doc.hidden };
  const load = (): void => loadOnce(poll, options, load);
  const loadIfShown = (): void => {
    if (!doc.hidden) load();
  };
  load();
  win.addEventListener("focus", load);
  doc.addEventListener("visibilitychange", loadIfShown);
  return () => {
    poll.stopped = true;
    clearTimeout(poll.timer);
    win.removeEventListener("focus", load);
    doc.removeEventListener("visibilitychange", loadIfShown);
  };
}

function loadOnce(poll: Poll, options: PollOptions, load: () => void): void {
  if (poll.loading || poll.stopped) return;
  poll.loading = true;
  clearTimeout(poll.timer);
  const { generation, fetchServer = getServer } = options;
  const started = generation.current;
  const next = (delay: number | null): void => {
    // Each reply carries every tool's schema, so a hidden tab stops asking until it is shown again.
    if (delay !== null && !poll.hidden()) poll.timer = setTimeout(load, delay);
  };
  void fetchServer()
    .then((view) => next(answered(poll, { view, fresh: started === generation.current, options })))
    .catch((err: unknown) => next(failed(poll, err, options)))
    .finally(() => (poll.loading = false));
}

interface Answer {
  view: ServerView;
  fresh: boolean;
  options: PollOptions;
}

function answered(poll: Poll, { view, fresh, options }: Answer): number | null {
  if (poll.stopped) return null;
  if (poll.failures >= FAILURES_BEFORE_NOTICE) options.onTrouble(null);
  poll.failures = 0;
  if (fresh) options.onView(view);
  return pollDelay(view);
}

function failed(poll: Poll, err: unknown, options: PollOptions): number | null {
  if (poll.stopped) return null;
  if (PAGE_ENDING_CODES.has(field(err, "code"))) {
    options.onFatal(err);
    return null;
  }
  poll.failures++;
  if (poll.failures >= FAILURES_BEFORE_NOTICE) options.onTrouble(err);
  return RETRY_MS[Math.min(poll.failures, RETRY_MS.length) - 1] ?? null;
}
