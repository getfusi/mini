import type { ComponentChildren } from "preact";
import type { PermissionEditor } from "../hooks/permission_editor.ts";
import type { ToolListView } from "../hooks/tool_list.ts";
import type { ToolRuns } from "../hooks/tool_runs.ts";
import { enabledAfter } from "../model/permission_edits.ts";
import { previewText, toolBadges, type ToolView } from "../model/tools.ts";
import { Switch } from "./switch.tsx";
import { Highlighted, RichText } from "./text.tsx";
import { ToolDetails } from "./tool_details.tsx";

export interface ToolItemProps {
  readonly tool: ToolView;
  readonly server: string;
  readonly panelID: string;
  // The arrow-key hint's id on the row holding the list's Tab stop, else null.
  readonly hintID: string | null;
  readonly list: Pick<ToolListView, "query" | "expanded" | "toggleTool">;
  readonly editor: Pick<PermissionEditor, "edits" | "flip">;
  readonly runs: ToolRuns;
}

export function ToolItem({ tool, server, panelID, hintID, list, editor, runs }: ToolItemProps) {
  const open = list.expanded.has(tool.name);
  const enabled = enabledAfter(tool, editor.edits);
  const staged = enabled !== tool.enabled;
  const classes = ["tool", open && "open", !enabled && "is-disabled", staged && "is-staged"].filter(Boolean).join(" ");
  const summary = {
    tool,
    query: list.query,
    open,
    stagedLabel: staged && (enabled ? "will be enabled" : "will be disabled"),
  };
  return (
    <li class={classes} data-tool={tool.name}>
      <div class="tool-line">
        <RowButton {...{ panelID, hintID, open }} onToggle={() => list.toggleTool(tool.name)}>
          <ToolSummary {...summary} />
        </RowButton>
        <EnabledSwitch tool={tool} enabled={enabled} tabIndex={hintID === null ? -1 : 0} onFlip={editor.flip} />
      </div>
      {open && <ToolDetails id={panelID} tool={tool} server={server} run={runs(tool.name)} query={list.query} />}
    </li>
  );
}

interface RowButtonProps extends Pick<ToolItemProps, "panelID" | "hintID"> {
  readonly open: boolean;
  readonly onToggle: () => void;
  readonly children: ComponentChildren;
}

function RowButton({ panelID, hintID, open, onToggle, children }: RowButtonProps) {
  return (
    <button
      type="button"
      class="tool-row"
      tabIndex={hintID === null ? -1 : 0}
      aria-describedby={hintID ?? undefined}
      aria-expanded={open}
      aria-controls={panelID}
      onClick={onToggle}
    >
      {children}
    </button>
  );
}

interface EnabledSwitchProps {
  readonly tool: ToolView;
  readonly enabled: boolean;
  readonly tabIndex: number;
  readonly onFlip: (tool: ToolView) => void;
}

function EnabledSwitch({ tool, enabled, tabIndex, onFlip }: EnabledSwitchProps) {
  const text = enabled ? "Enabled" : "Disabled";
  return (
    <Switch on={enabled} label={`Enable ${tool.name}`} text={text} tabIndex={tabIndex} onFlip={() => onFlip(tool)} />
  );
}

interface ToolSummaryProps {
  readonly tool: ToolView;
  readonly query: string;
  readonly open: boolean;
  readonly stagedLabel: string | false;
}

function ToolSummary({ tool, query, open, stagedLabel }: ToolSummaryProps) {
  const titled = tool.title !== "" && tool.title !== tool.name;
  // Kept out of the button's name: the open row reads out the whole description.
  const preview = open ? "" : previewText(tool.description);
  return (
    <>
      <span class="tool-head">
        <span class={titled ? "tool-label" : "tool-name"}>
          <Highlighted text={titled ? tool.title : tool.name} query={query} />
        </span>
        {stagedLabel && <span class="chip chip-staged">{stagedLabel}</span>}
        <Badges tool={tool} />
      </span>
      {titled && (
        <span class="tool-name tool-sub">
          <Highlighted text={tool.name} query={query} />
        </span>
      )}
      {preview && (
        <span class="tool-preview" aria-hidden="true">
          <RichText text={preview} query={query} />
        </span>
      )}
    </>
  );
}

// A tip repeats what the open row shows, so it stays out of the row button's accessible name.
function Badges({ tool }: { readonly tool: ToolView }) {
  return (
    <>
      {toolBadges(tool).map((badge) => (
        <span key={badge.label} class="chip has-tip">
          {badge.label}
          <span class="tooltip" aria-hidden="true">
            {badge.tip}
          </span>
        </span>
      ))}
    </>
  );
}
