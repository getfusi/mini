import { useEffect, useRef } from "preact/hooks";
import { confirmLevel, type Args } from "../model/invoke.ts";
import { prettyJSON } from "../model/invoke_form.ts";
import type { ToolView } from "../model/tools.ts";

export interface ConfirmProps {
  readonly tool: ToolView;
  readonly args: Args;
  readonly idPrefix: string;
  readonly running: boolean;
  readonly onRun: () => void;
  readonly onCancel: () => void;
}

export function Confirm({ tool, args, idPrefix, running, onRun, onCancel }: ConfirmProps) {
  const strong = confirmLevel(tool.annotations) === "strong";
  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- Escape bubbles up from its buttons
    <div
      class={strong ? "confirm confirm-strong" : "confirm"}
      role="alertdialog"
      aria-labelledby={`${idPrefix}-confirm`}
      data-refocus={`${idPrefix}-run`}
      onKeyDown={(e) => cancelOnEscape(e, onCancel)}
    >
      <ConfirmQuestion id={`${idPrefix}-confirm`} tool={tool.name} strong={strong} />
      <pre>{prettyJSON(args)}</pre>
      <ConfirmButtons strong={strong} running={running} onRun={onRun} onCancel={onCancel} />
    </div>
  );
}

interface ConfirmButtonsProps extends Pick<ConfirmProps, "running" | "onRun" | "onCancel"> {
  readonly strong: boolean;
}

function ConfirmButtons({ strong, running, onRun, onCancel }: ConfirmButtonsProps) {
  const runRef = useRef<HTMLButtonElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);
  // Focus lands where Enter is safe: on Cancel when the tool says it's destructive.
  useEffect(() => {
    (strong ? cancelRef : runRef).current?.focus();
  }, [strong]);
  return (
    <>
      <button
        type="button"
        ref={runRef}
        class={strong ? "button danger" : "button"}
        aria-disabled={running}
        onClick={running ? undefined : onRun}
      >
        {running ? "Running…" : "Run it"}
      </button>
      <button type="button" ref={cancelRef} class="button secondary" onClick={onCancel}>
        Cancel
      </button>
    </>
  );
}

function ConfirmQuestion({
  id,
  tool,
  strong,
}: {
  readonly id: string;
  readonly tool: string;
  readonly strong: boolean;
}) {
  if (!strong) {
    return (
      <p id={id}>{tool} doesn't say it's read-only, so it may change things. Run it for real with these arguments?</p>
    );
  }
  return (
    <p id={id}>
      <strong>{tool} says it can delete or overwrite data.</strong> Run it for real with these arguments?
    </p>
  );
}

// Escape answers the confirmation as Cancel; stopping it keeps the list from closing the whole row.
function cancelOnEscape(e: KeyboardEvent, onCancel: () => void): void {
  if (e.key !== "Escape") return;
  e.stopPropagation();
  onCancel();
}
