import type { NewToolsMode, ServerView } from "../api/types.ts";
import type { PermissionEditor } from "../hooks/permission_editor.ts";
import type { ToolListView } from "../hooks/tool_list.ts";
import {
  editCounts,
  editSummary,
  hasEdits,
  type Drift,
  type EditCounts,
  type SavedChange,
} from "../model/permission_edits.ts";
import { plural } from "../model/util.ts";
import { MessageBody } from "./text.tsx";

export interface ApplyBarProps {
  readonly server: ServerView;
  readonly editor: Pick<PermissionEditor, "edits" | "phase" | "drift" | "apply" | "discard" | "review">;
  readonly list: Pick<ToolListView, "changesOnly" | "setChangesOnly">;
}

export function ApplyBar({ server, editor, list }: ApplyBarProps) {
  const { edits, phase, drift } = editor;
  const pending = hasEdits(server, edits);
  if (!pending && phase.kind !== "saved") return null;
  const counts = editCounts(server, edits);
  const statusID = `apply-status-${server.name}`;
  // Buttons that vanish on save hand focus to the status, so a keyboard user hears where they are.
  return (
    <section class={pending ? "apply-bar" : "apply-bar is-saved"} aria-label="Changes to tools" data-refocus={statusID}>
      {drift && <DriftNotice drift={drift} onReview={editor.review} />}
      <p class="apply-status" role="status" id={statusID} tabIndex={-1}>
        {phase.kind === "applying" ? "Applying…" : pending ? editSummary(counts, server.name) : SAVED}
      </p>
      {pending && <ChangesToggle counts={counts} on={list.changesOnly} onToggle={list.setChangesOnly} />}
      {phase.kind === "failed" && (
        <div class="apply-error" role="alert">
          <MessageBody message={phase.message} />
        </div>
      )}
      {pending && <ApplyActions server={server} editor={editor} held={drift !== null && !drift.reviewed} />}
    </section>
  );
}

const SAVED = "Saved. Agents see the change now.";

interface ApplyActionsProps extends Pick<ApplyBarProps, "server" | "editor"> {
  // Apply writes the whole list, so it waits until the user has seen what changed under their edits.
  readonly held: boolean;
}

// Both buttons stay focusable but inert while Apply is in flight, so focus doesn't drop to the page.
function ApplyActions({ server, editor, held }: ApplyActionsProps) {
  const applying = editor.phase.kind === "applying";
  return (
    <div class="apply-actions">
      <button
        type="button"
        class="button secondary"
        aria-disabled={applying}
        onClick={applying ? undefined : editor.discard}
      >
        Discard
      </button>
      <button
        type="button"
        class="button"
        aria-label={`Apply changes to ${server.name}`}
        disabled={held}
        aria-disabled={applying}
        onClick={applying ? undefined : editor.apply}
      >
        Apply
      </button>
    </div>
  );
}

const DRIFT_STATES: Record<NewToolsMode, string> = { visible: "disabled", hidden: "enabled" };
const DRIFT_MODES: Record<NewToolsMode, string> = {
  visible: "New tools are now enabled automatically.",
  hidden: "New tools now stay disabled until you enable them.",
};

function DriftNotice({ drift, onReview }: { readonly drift: Drift; readonly onReview: () => void }) {
  return (
    <div class="drift" role="alert">
      <p>These settings changed outside this page. Apply keeps their changes plus yours; Discard drops yours.</p>
      {drift.reviewed ? (
        <DriftList change={drift.change} />
      ) : (
        <button type="button" class="button secondary" onClick={onReview}>
          Review
        </button>
      )}
    </div>
  );
}

function DriftList({ change: { newTools, listing, added, removed } }: { readonly change: SavedChange }) {
  const state = DRIFT_STATES[listing];
  return (
    <ul class="drift-list">
      {newTools !== null && <li key="mode">{DRIFT_MODES[newTools]}</li>}
      {added.map((n) => (
        <li key={`+${n}`}>
          Now {state}: <code>{n}</code>
        </li>
      ))}
      {removed.map((n) => (
        <li key={`-${n}`}>
          No longer {state}: <code>{n}</code>
        </li>
      ))}
    </ul>
  );
}

interface ChangesToggleProps {
  readonly counts: EditCounts;
  readonly on: boolean;
  readonly onToggle: (on: boolean) => void;
}

function ChangesToggle({ counts, on, onToggle }: ChangesToggleProps) {
  const rows = counts.disable + counts.enable;
  if (rows === 0) return null;
  return (
    <button type="button" class="link changes-toggle" aria-pressed={on} onClick={() => onToggle(!on)}>
      {on ? "Show all tools" : `Show ${rows} tool ${plural(rows, "change")}`}
    </button>
  );
}
