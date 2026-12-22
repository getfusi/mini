import { useEffect, useReducer } from "preact/hooks";
import { applyPermissions, getServer } from "../api/client.ts";
import type { ServerView } from "../api/types.ts";
import { field } from "../model/util.ts";
import { errorMessage } from "../model/error_copy.ts";
import {
  applyRequestAfter,
  driftOf,
  editor,
  EDITOR_START,
  hasEdits,
  type Drift,
  type EditorAction,
  type EditorState,
  type Edits,
  type Phase,
} from "../model/permission_edits.ts";
import type { ToolView } from "../model/tools.ts";
import { useLeaveWarning } from "./page.ts";

const SAVED_NOTICE_MS = 4000;

export interface PermissionEditor {
  readonly edits: Edits;
  readonly phase: Phase;
  readonly dropped: readonly string[];
  readonly drift: Drift | null;
  readonly flip: (tool: ToolView) => void;
  readonly setMany: (tools: ToolView[], enable: boolean) => void;
  readonly remove: () => void;
  readonly flipNewTools: () => void;
  readonly discard: () => void;
  readonly review: () => void;
  readonly apply: () => void;
}

type ServerAction =
  | { type: "flip"; tool: ToolView }
  | { type: "set"; tools: ToolView[]; enable: boolean }
  | {
      type: "remove" | "new_tools" | "review";
    };

export function usePermissionEditor(
  name: string,
  server: ServerView | null,
  replaceServer: (view: ServerView) => void,
): PermissionEditor {
  const [state, dispatch] = useReducer(editor, EDITOR_START);
  useEditorEffects(server, state, dispatch);
  const onServer = (action: ServerAction): void => {
    if (server) dispatch({ ...action, server });
  };
  return {
    ...state,
    drift: server && driftOf(server, state),
    flip: (tool) => onServer({ type: "flip", tool }),
    setMany: (tools, enable) => onServer({ type: "set", tools, enable }),
    remove: () => onServer({ type: "remove" }),
    flipNewTools: () => onServer({ type: "new_tools" }),
    review: () => onServer({ type: "review" }),
    discard: () => dispatch({ type: "discard" }),
    apply: () => applyEdits({ name, server, state, dispatch, replaceServer }),
  };
}

function useEditorEffects(
  server: ServerView | null,
  state: EditorState,
  dispatch: (action: EditorAction) => void,
): void {
  useEffect(() => {
    if (server) dispatch({ type: "offered", server });
  }, [server, dispatch]);
  useLeaveWarning(server !== null && hasEdits(server, state.edits));
  useSettledNotice(state.phase, dispatch);
}

function useSettledNotice(phase: Phase, dispatch: (action: EditorAction) => void): void {
  useEffect(() => {
    if (phase.kind !== "saved") return undefined;
    const timer = setTimeout(() => dispatch({ type: "settled" }), SAVED_NOTICE_MS);
    return () => clearTimeout(timer);
  }, [phase, dispatch]);
}

interface ApplyRequest {
  name: string;
  server: ServerView | null;
  state: EditorState;
  dispatch: (action: EditorAction) => void;
  replaceServer: (view: ServerView) => void;
}

function applyEdits({ name, server, state, dispatch, replaceServer }: ApplyRequest): void {
  if (!server || state.phase.kind === "applying") return;
  dispatch({ type: "applying" });
  applyPermissions(applyRequestAfter(server, state.edits))
    .then((view) => {
      replaceServer(view);
      dispatch({ type: "applied" });
    })
    .catch((err: unknown) => onApplyFailed(err, { name, dispatch, replaceServer }));
}

// The page's own "changed outside this page" notice, with its Review, covers a refused save, so
// fetching the file's current view brings it up at once instead of an alert that would repeat it.
function onApplyFailed(err: unknown, { name, dispatch, replaceServer }: ApplyFailure): void {
  const refetch = field(err, "code") === "changed_since_load";
  const untilFileFixed = field(err, "code") === "file_has_mistake";
  dispatch(refetch ? { type: "refused" } : { type: "failed", message: errorMessage(err, name), untilFileFixed });
  if (!refetch) return;
  getServer()
    .then(replaceServer)
    .catch((e: unknown) => dispatch({ type: "failed", message: errorMessage(e, name) }));
}

type ApplyFailure = Pick<ApplyRequest, "name" | "dispatch" | "replaceServer">;
