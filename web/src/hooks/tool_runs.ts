import { useState } from "preact/hooks";
import { callTool } from "../api/client.ts";
import { callErrorMessage, planCall, type Args, type Input } from "../model/invoke.ts";
import {
  collectArguments,
  formFromJSON,
  formToJSON,
  freshRun,
  shownStep,
  withInput,
  type ArgumentForm,
  type CallStep,
  type ToolRun,
} from "../model/invoke_form.ts";
import type { ToolView } from "../model/tools.ts";

export type RunUpdate = (change: (run: ToolRun) => ToolRun) => void;
export type ToolRuns = (tool: Pick<ToolView, "name" | "inputSchema">) => readonly [ToolRun, RunUpdate];

// Each tool's form and call live above its row, so a collapsed or filtered-out row keeps a running
// call, and opening it again shows how the call ended. A run is kept from its first change on, so the
// sample arguments never replace what the user typed.
export function useToolRuns(): ToolRuns {
  const [runs, setRuns] = useState<ReadonlyMap<string, ToolRun>>(() => new Map());
  return ({ name, inputSchema }) => [
    runs.get(name) ?? freshRun(inputSchema),
    (change) => setRuns((all) => new Map(all).set(name, change(all.get(name) ?? freshRun(inputSchema)))),
  ];
}

export interface Invoke {
  readonly form: ArgumentForm;
  readonly step: CallStep;
  readonly run: (args: Args) => Promise<void>;
  readonly submit: () => void;
  readonly cancel: () => void;
  readonly reset: () => void;
  readonly setInput: (name: string, input: Input) => void;
  readonly setJSON: (json: string) => void;
  readonly toJSON: () => void;
  readonly toForm: () => void;
}

export interface InvokeTarget {
  server: string;
  tool: ToolView;
  run: readonly [ToolRun, RunUpdate];
  fieldsID: string;
}

export function useInvoke({ server, tool, run: [{ form, step }, update], fieldsID }: InvokeTarget): Invoke {
  const setForm = (change: (form: ArgumentForm) => ArgumentForm): void =>
    update((r) => ({ ...r, form: change(r.form) }));
  const run = (args: Args): Promise<void> => callAndRecord({ server, tool: tool.name, args, update });
  const submit = (): void => {
    const collected = collectArguments(tool.inputSchema, form);
    setForm((f) => ({ ...f, errors: collected.errors }));
    if (Object.keys(collected.errors).length > 0) focusFirstInvalid(fieldsID);
    const plan = planCall(tool.annotations, collected);
    if (plan.phase === "running") void run(plan.args);
    else if (plan.phase === "confirming") update((r) => ({ ...r, step: plan }));
  };
  return {
    form,
    step,
    run,
    submit,
    cancel: () => (step.phase === "running" ? step.abort.abort() : undefined),
    reset: () => update((r) => ({ ...r, step: { phase: "idle" } })),
    setInput: (name, input) => setForm((f) => withInput(f, name, input)),
    setJSON: (json) => setForm((f) => ({ ...f, json })),
    toJSON: () => setForm((f) => formToJSON(tool.inputSchema, f)),
    toForm: () => setForm((f) => formFromJSON(tool.inputSchema, f)),
  };
}

interface RecordedCall {
  server: string;
  tool: string;
  args: Args;
  update: RunUpdate;
}

async function callAndRecord({ server, tool, args, update }: RecordedCall): Promise<void> {
  const setStep = (step: CallStep): void => update((r) => ({ ...r, step }));
  const abort = new AbortController();
  update((r) => ({ ...r, step: { phase: "running", args, abort, shown: shownStep(r.step) } }));
  try {
    setStep({ phase: "done", args, result: await callTool({ tool, args, signal: abort.signal }) });
  } catch (err) {
    setStep({ phase: "failed", args, message: callErrorMessage(err, { tool, server }) });
  }
}

// After the render that marks the fields, so the field is announced with its error.
function focusFirstInvalid(fieldsID: string): void {
  setTimeout(() => {
    const invalid = document.getElementById(fieldsID)?.querySelector('[aria-invalid="true"]');
    if (invalid instanceof HTMLElement) invalid.focus();
  });
}
