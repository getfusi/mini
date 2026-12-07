import type { CallResult } from "../api/types.ts";
import {
  argumentsFrom,
  inputsFrom,
  parseArgumentsJSON,
  withRequired,
  WHOLE_CALL,
  type Args,
  type Collected,
  type Input,
  type Inputs,
} from "./invoke.ts";
import type { Message } from "./message.ts";
import { sampleArguments } from "./sample_arguments.ts";

export interface ArgumentForm {
  readonly inputs: Inputs;
  readonly jsonOnlyArgs: Args;
  // The JSON view's text, or null while the form is shown.
  readonly json: string | null;
  readonly errors: Readonly<Record<string, string>>;
}

export type SettledStep =
  | { readonly phase: "idle" }
  | { readonly phase: "confirming"; readonly args: Args }
  | { readonly phase: "done"; readonly args: Args; readonly result: CallResult }
  | { readonly phase: "failed"; readonly args: Args; readonly message: Message };

// A running call keeps the step it started from on screen until it ends: dropping it would shrink the page
// for an instant, and a reader at its end would be scrolled up to fit.
export type CallStep =
  | SettledStep
  | { readonly phase: "running"; readonly args: Args; readonly abort: AbortController; readonly shown: SettledStep };

export function shownStep(step: CallStep): SettledStep {
  return step.phase === "running" ? step.shown : step;
}

export interface ToolRun {
  readonly form: ArgumentForm;
  readonly step: CallStep;
}

// A tool's first Try it starts from sample arguments, so the user edits values instead of looking up names.
export function freshRun(schema: unknown): ToolRun {
  const { inputs, extra } = inputsFrom(schema, sampleArguments(schema));
  return { form: { inputs, jsonOnlyArgs: extra, json: null, errors: {} }, step: { phase: "idle" } };
}

export function prettyJSON(value: unknown): string {
  return JSON.stringify(value, null, 2);
}

export function collectArguments(schema: unknown, form: ArgumentForm): Collected {
  if (form.json === null) {
    return withRequired(schema, argumentsFrom(schema, form.inputs, form.jsonOnlyArgs), { byField: true });
  }
  const parsed = parseArgumentsJSON(form.json);
  if ("error" in parsed) return { args: {}, errors: { [WHOLE_CALL]: parsed.error } };
  return withRequired(schema, { args: parsed.args, errors: {} }, { byField: false });
}

// Typing in a field takes over a value the JSON view held for it.
export function withInput(form: ArgumentForm, name: string, input: Input): ArgumentForm {
  const { [name]: _, ...errors } = form.errors;
  const { [name]: _held, ...jsonOnlyArgs } = form.jsonOnlyArgs;
  return { ...form, inputs: { ...form.inputs, [name]: input }, jsonOnlyArgs, errors };
}

// A field that won't parse keeps the form, so switching views never drops what the user typed.
export function formToJSON(schema: unknown, form: ArgumentForm): ArgumentForm {
  const { args, errors } = argumentsFrom(schema, form.inputs, form.jsonOnlyArgs);
  return Object.keys(errors).length > 0 ? { ...form, errors } : { ...form, json: prettyJSON(args), errors: {} };
}

export function formFromJSON(schema: unknown, form: ArgumentForm): ArgumentForm {
  const parsed = parseArgumentsJSON(form.json ?? "");
  if ("error" in parsed) return { ...form, errors: { [WHOLE_CALL]: parsed.error } };
  const { inputs, extra } = inputsFrom(schema, parsed.args);
  return { inputs, jsonOnlyArgs: extra, json: null, errors: {} };
}
