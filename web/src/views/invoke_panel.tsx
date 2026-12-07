import { useInvoke, type Invoke, type RunUpdate } from "../hooks/tool_runs.ts";
import { runNote, WHOLE_CALL } from "../model/invoke.ts";
import type { CallStep, ToolRun } from "../model/invoke_form.ts";
import type { ToolView } from "../model/tools.ts";
import { ArgumentFields } from "./argument_fields.tsx";
import { CallResultView } from "./call_result.tsx";
import { Confirm } from "./confirm.tsx";
import { MessageBody } from "./text.tsx";

export interface InvokePanelProps {
  readonly server: string;
  readonly tool: ToolView;
  readonly idPrefix: string;
  readonly run: readonly [ToolRun, RunUpdate];
}

export function InvokePanel({ server, tool, idPrefix, run }: InvokePanelProps) {
  const call = useInvoke({ server, tool, run, fieldsID: idPrefix });
  const { step } = call;
  const note = runNote(tool.annotations);
  return (
    <details class="invoke" data-called={step.phase !== "idle"} ref={openIfCalled}>
      <summary>Try it</summary>
      <Arguments {...{ tool, call, idPrefix }} />
      <CallError id={`${idPrefix}-args-error`} error={call.form.errors[WHOLE_CALL]} />
      {note && <p class="muted">{note}</p>}
      {!tool.enabled && <p class="run-as-you">Disabled for agents: this runs as you.</p>}
      <RunControls tool={tool} call={call} idPrefix={idPrefix} />
      <RunOutcome step={step} forAgents={tool.enabled} />
    </details>
  );
}

// A row reopened on a call that ran or is running shows how it went without another click. The ref
// is one function for every render, so Preact applies it only when the fold mounts and a fold the
// user closed stays closed.
function openIfCalled(el: HTMLDetailsElement | null): void {
  if (el?.dataset["called"] === "true") el.open = true;
}

function CallError({ id, error }: { readonly id: string; readonly error: string | undefined }) {
  if (error === undefined) return null;
  return (
    <p class="field-error" id={id} role="alert">
      {error}
    </p>
  );
}

interface PanelPartProps {
  readonly tool: ToolView;
  readonly call: Invoke;
  readonly idPrefix: string;
}

// While the confirmation is up, it shows the arguments Run it sends, so the form can't change them.
function Arguments({ tool, call, idPrefix }: PanelPartProps) {
  return (
    <fieldset class="arg-form" disabled={call.step.phase === "confirming"} data-refocus={`${idPrefix}-args-view`}>
      {call.form.json === null ? (
        <FormArguments {...{ tool, call, idPrefix }} />
      ) : (
        <JSONArguments {...{ call, idPrefix }} />
      )}
    </fieldset>
  );
}

function FormArguments({ tool, call, idPrefix }: PanelPartProps) {
  return (
    <>
      <ArgumentFields schema={tool.inputSchema} form={call.form} idPrefix={idPrefix} onInput={call.setInput} />
      <button type="button" id={`${idPrefix}-args-view`} class="link" onClick={call.toJSON}>
        Edit as JSON
      </button>
    </>
  );
}

function JSONArguments({ call, idPrefix }: Omit<PanelPartProps, "tool">) {
  const invalid = call.form.errors[WHOLE_CALL] !== undefined;
  return (
    <>
      <textarea
        class="json-args"
        aria-label="Arguments as JSON"
        rows={6}
        aria-invalid={invalid ? "true" : undefined}
        aria-describedby={invalid ? `${idPrefix}-args-error` : undefined}
        value={call.form.json ?? ""}
        onInput={(e) => call.setJSON(e.currentTarget.value)}
      />
      <button type="button" id={`${idPrefix}-args-view`} class="link" onClick={call.toForm}>
        Edit as a form
      </button>
    </>
  );
}

// Run stays in place, inert while a call runs, so focus stays on it; whatever replaces it hands focus back.
function RunControls({ tool, call, idPrefix }: PanelPartProps) {
  const { step } = call;
  if (step.phase === "confirming") {
    const onRun = (): void => void call.run(step.args);
    return <Confirm tool={tool} idPrefix={idPrefix} args={step.args} onRun={onRun} onCancel={call.reset} />;
  }
  return <RunButtons tool={tool} call={call} idPrefix={idPrefix} running={step.phase === "running"} />;
}

function RunButtons({ tool, call, idPrefix, running }: PanelPartProps & { readonly running: boolean }) {
  return (
    <span class="run-controls" data-refocus={`${idPrefix}-run`}>
      <button
        type="button"
        id={`${idPrefix}-run`}
        class="button"
        aria-disabled={running}
        onClick={running ? undefined : call.submit}
      >
        {running ? "Running…" : `Run ${tool.name}`}
      </button>
      {running && (
        <button type="button" class="button secondary" onClick={call.cancel}>
          Cancel
        </button>
      )}
    </span>
  );
}

function RunOutcome({ step, forAgents }: { readonly step: CallStep; readonly forAgents: boolean }) {
  if (step.phase === "running") {
    return (
      <p class="loading-line" role="status">
        <span class="spinner" aria-hidden="true" />
        Running…
      </p>
    );
  }
  if (step.phase === "done") return <CallResultView result={step.result} forAgents={forAgents} />;
  if (step.phase !== "failed") return null;
  return (
    <div class="notice notice-failed" role="alert">
      <MessageBody message={step.message} />
    </div>
  );
}
