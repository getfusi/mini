import { render } from "./vendor/preact.js";
import { useEffect, useReducer, useRef, useState } from "./vendor/preact-hooks.js";
import { applyPermissions, getServer, listServers, sessionServer, openedBySignIn, startSession, touch, touchThrottle } from "./api.js";
import { driftOf, editor, EDITOR_START, hasEdits, permissionsAfter } from "./hiding.js";
import { errorMessage, pollDelay, toggled, without } from "./model.js";
import { AbsentNote, ApplyBar, DroppedNote, NewToolsSetting } from "./staged.js";
import { useToolRuns } from "./invoke_views.js";
import { html, ServerHeader, StatusNotice, ToolList } from "./views.js";
import { NotReady, SignedInPanel, signInOutcome } from "./signed_in.js";
import { ConfigureCard, configureLayout } from "./configure_card.js";
import { fitName } from "./fit_name.js";
import { foldedSections } from "./listing.js";
import { MessageBody } from "./text_views.js";

const SAVED_NOTICE_MS = 4000;

function App() {
  const [servers, setServers] = useState(null);
  const [error, setError] = useState(null);
  useEffect(() => {
    startSession().then(listServers).then(setServers).catch(setError);
  }, []);
  useTouchOnInteraction();
  useSlashToFilter();
  useEffect(() => {
    if (servers?.length > 0) document.title = `${servers.map((s) => s.name).join(", ")} · mini`;
  }, [servers]);
  if (error) {
    return html`<div class="notice notice-failed" role="alert"><${MessageBody} message=${errorMessage(error, sessionServer())} /></div>`;
  }
  if (!servers) return html`<p class="muted">Loading…</p>`;
  const signedIn = (s) => s.name === sessionServer() && openedBySignIn();
  return servers.map((s) => html`<${ServerPage} key=${s.name} name=${s.name} signedIn=${signedIn(s)} onError=${setError} />`);
}

function ServerPage({ name, signedIn, onError }) {
  const [server, replaceServer] = usePolledServer(name, onError);
  const [expanded, setExpanded] = useState(() => new Set());
  const [query, setQuery] = useState("");
  const [collapsed, setCollapsed] = useState(foldedSections);
  const [current, setCurrent] = useState({ name: null, index: 0 });
  const hiding = useHidingEdits(name, server, replaceServer);
  const [changesOnly, setChangesOnly] = useState(false);
  const [reviewing, review] = useReviewing(name);
  const pending = Boolean(server) && hasEdits(server, hiding.edits);
  useEffect(() => {
    if (!pending) setChangesOnly(false);
  }, [pending]);
  const runs = useToolRuns();
  const section = useRef(null);
  const noteFocus = useFocusRecovery(section);
  useFittedName(server?.state, signedIn);
  const panel = signedIn && signInOutcome(server) !== "failed"
    ? html`<${SignedInPanel} name=${name} server=${server} />`
    : null;
  // The same fragment shape on every render keeps the greeting mounted, so its animation plays once.
  if (!server || server.state !== "ready") return html`${panel}${panel ? null : NotReady({ name, server, signedIn })}`;
  const notice = server.login_revoked === true && html`<${StatusNotice} server=${server} />`;
  const tools = html`<${NewToolsSetting} server=${server} edits=${hiding.edits} onFlip=${hiding.flipNewTools} />
    <${ToolList}
      server=${server}
      expanded=${expanded}
      onToggle=${(tool) => setExpanded((names) => toggled(names, tool))}
      query=${query}
      onQuery=${setQuery}
      collapsed=${collapsed}
      onCollapse=${(kind) => setCollapsed((kinds) => toggled(kinds, kind))}
      edits=${hiding.edits}
      changesOnly=${changesOnly}
      onFlip=${hiding.flip}
      onSetMany=${hiding.setMany}
      runs=${runs}
      current=${current}
      onCurrent=${setCurrent}
    />
    <${AbsentNote} server=${server} edits=${hiding.edits} onRemove=${hiding.remove} query=${query} />
    <${DroppedNote} dropped=${hiding.dropped} />
    <${ApplyBar}
      server=${server}
      edits=${hiding.edits}
      phase=${hiding.phase}
      drift=${hiding.drift}
      onApply=${hiding.apply}
      onDiscard=${hiding.discard}
      onReview=${hiding.review}
      changesOnly=${changesOnly}
      onChangesOnly=${setChangesOnly}
    />`;
  const layout = configureLayout({ greeted: Boolean(panel), reviewing });
  if (layout === "page") {
    return html`<section class="server" ref=${section} onfocusin=${noteFocus}>
      <${ServerHeader} server=${server} />
      <p class="purpose">Choose which tools your agents can use. Nothing changes until you click Apply. Labels come from the server and are hints.</p>
      ${notice}${tools}
    </section>`;
  }
  const open = layout === "open";
  return html`${panel}<section class="server" ref=${section} onfocusin=${noteFocus}>
    ${notice}
    <${ConfigureCard} server=${server} open=${open} onReview=${review}
      onExpand=${(kind) => setCollapsed((kinds) => without(kinds, kind))}>${open && tools}</${ConfigureCard}>
  </section>`;
}

function useReviewing(name) {
  const key = `mini-reviewing-${name}`;
  const [reviewing, setReviewing] = useState(() => sessionStorage.getItem(key) === "1");
  const review = () => {
    sessionStorage.setItem(key, "1");
    setReviewing(true);
  };
  return [reviewing, review];
}

function useFittedName(state, signedIn) {
  useEffect(() => {
    const heading = document.getElementById("sign-in-heading");
    if (!heading) return;
    fitName(heading);
    document.fonts?.ready.then(() => heading.isConnected && fitName(heading));
  }, [state, signedIn]);
}

function useHidingEdits(name, server, replaceServer) {
  const [state, dispatch] = useReducer(editor, EDITOR_START);
  useEffect(() => server && dispatch({ type: "offered", server }), [server]);
  useLeaveWarning(Boolean(server) && hasEdits(server, state.edits));
  useEffect(() => {
    if (state.phase.kind !== "saved") return undefined;
    const timer = setTimeout(() => dispatch({ type: "settled" }), SAVED_NOTICE_MS);
    return () => clearTimeout(timer);
  }, [state.phase]);
  const apply = () => {
    if (state.phase.kind === "applying") return;
    dispatch({ type: "applying" });
    applyPermissions(name, permissionsAfter(server, state.edits))
      .then((view) => {
        replaceServer(view);
        dispatch({ type: "applied" });
      })
      .catch((err) => dispatch({ type: "failed", message: errorMessage(err, name) }));
  };
  return {
    edits: state.edits,
    phase: state.phase,
    dropped: state.dropped,
    drift: server && driftOf(server, state),
    flip: (tool) => dispatch({ type: "flip", tool, server }),
    setMany: (tools, hide) => dispatch({ type: "set", tools, hide, server }),
    remove: () => dispatch({ type: "remove", server }),
    flipNewTools: () => dispatch({ type: "new_tools", server }),
    discard: () => dispatch({ type: "discard" }),
    review: () => dispatch({ type: "review", server }),
    apply,
  };
}

function useLeaveWarning(pending) {
  useEffect(() => {
    if (!pending) return undefined;
    const warn = (e) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [pending]);
}

// Chrome fires no blur when it removes the focused element, so the page remembers what had focus and,
// once that element is gone, moves focus to where its container points, else to the list's Tab stop.
function useFocusRecovery(section) {
  const last = useRef(null);
  useEffect(() => {
    const lost = last.current;
    if (!lost || lost.target.isConnected || document.activeElement !== document.body) return;
    const home = lost.home && document.getElementById(lost.home);
    const find = (selector) => section.current?.querySelector(selector);
    (home || find('.tool-row[tabindex="0"]') || find(".tool-count"))?.focus();
  });
  return (e) => {
    last.current = { target: e.target, home: e.target.closest("[data-refocus]")?.dataset.refocus };
  };
}

// replaceServer installs a view from elsewhere (Apply's reply); a poll that began before it is dropped.
function usePolledServer(name, onError) {
  const [server, setServer] = useState(null);
  const generation = useRef(0);
  useEffect(() => pollServer({ name, generation, onView: setServer, onError }), [name]);
  const replaceServer = (view) => {
    generation.current++;
    setServer(view);
  };
  return [server, replaceServer];
}

// Polls one server, and again whenever the window regains focus; returns the function that stops it.
function pollServer({ name, generation, onView, onError }) {
  let stopped = false;
  let loading = false;
  let timer;
  const load = () => {
    if (loading) return;
    loading = true;
    clearTimeout(timer);
    const started = generation.current;
    getServer(name)
      .then((view) => {
        if (stopped) return;
        if (started === generation.current) onView(view);
        timer = setTimeout(load, pollDelay(view));
      })
      .catch((err) => stopped || onError(err))
      .finally(() => (loading = false));
  };
  load();
  window.addEventListener("focus", load);
  return () => {
    stopped = true;
    clearTimeout(timer);
    window.removeEventListener("focus", load);
  };
}

function useSlashToFilter() {
  useEffect(() => {
    const focusFilter = (e) => {
      if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
      if (e.target.closest?.("input, textarea, select, [contenteditable]")) return;
      e.preventDefault();
      const filter = document.querySelector(".tool-filter");
      if (filter) {
        filter.focus();
        return;
      }
      // Focus before click, so focus recovery sees the button vanish and moves to the filter.
      const review = document.querySelector("[data-review]");
      review?.focus();
      review?.click();
    };
    document.addEventListener("keydown", focusFilter);
    return () => document.removeEventListener("keydown", focusFilter);
  }, []);
}

function useTouchOnInteraction() {
  useEffect(() => {
    // A failed touch needs no handling here: the next poll or Apply reports an ended session.
    const send = touchThrottle(() => touch().catch(() => {}));
    document.addEventListener("pointerdown", send);
    document.addEventListener("keydown", send);
    return () => {
      document.removeEventListener("pointerdown", send);
      document.removeEventListener("keydown", send);
    };
  }, []);
}

render(html`<${App} />`, document.getElementById("app"));
