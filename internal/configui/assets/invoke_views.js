import { h } from "./vendor/preact.js";
import { useEffect, useRef, useState } from "./vendor/preact-hooks.js";
import htm from "./vendor/htm.js";
import { callTool } from "./api.js";
import { MessageBody } from "./text_views.js";
import {
  argumentsFrom,
  callErrorMessage,
  confirmLevel,
  formProps,
  inputKind,
  inputsFrom,
  NULL,
  nullable,
  parseArgumentsJSON,
  planCall,
  resultParts,
  runNote,
  setTo,
  tokenLine,
  trimNotice,
  UNSET,
  withRequired,
} from "./invoke.js";
import { FieldName, FieldNotes } from "./field_views.js";
import { hasUnlistedFields, schemaFields } from "./model.js";

const html = htm.bind(h);
// mini's own per-call options, which the page's Run doesn't offer.
const RESERVED = "__mini";
const pretty = (value) => JSON.stringify(value, null, 2);

export function InvokePanel({ server, tool, idPrefix, runs }) {
  const call = useInvoke(server, tool, runs(tool.name), idPrefix);
  const jsonError = `${idPrefix}-args-error`;
  const { form, step } = call;
  const note = runNote(tool.annotations);
  // While the confirmation is up, it shows the arguments Run it sends, so the form can't change them.
  return html`<details class="invoke" data-called=${String(step.phase !== "idle")} ref=${openIfCalled}>
    <summary>Try it</summary>
    <fieldset class="arg-form" disabled=${step.phase === "confirming"}>
      ${form.json === null
        ? html`<${ArgumentFields} schema=${tool.inputSchema} form=${form} idPrefix=${idPrefix} onInput=${call.setInput} />
            <button type="button" class="link" onClick=${call.toJSON}>Edit as JSON</button>`
        : html`<textarea class="json-args" aria-label="Arguments as JSON" rows="6"
              aria-invalid=${form.errors[""] ? "true" : null} aria-describedby=${form.errors[""] ? jsonError : null}
              value=${form.json} onInput=${(e) => call.setJSON(e.currentTarget.value)} />
            <button type="button" class="link" onClick=${call.toForm}>Edit as a form</button>`}
    </fieldset>
    ${form.errors[""] && html`<p class="field-error" id=${jsonError} role="alert">${form.errors[""]}</p>`}
    ${note && html`<p class="muted">${note}</p>`}
    ${tool.hidden && html`<p class="run-as-you">Disabled for agents: this runs as you.</p>`}
    <${RunControls} tool=${tool} step=${step} call=${call} idPrefix=${idPrefix} />
    ${step.phase === "failed" && html`<div class="notice notice-failed" role="alert"><${MessageBody} message=${step.message} /></div>`}
    ${step.phase === "done" && html`<${CallResultView} result=${step.result} forAgents=${!tool.hidden} />`}
  </details>`;
}

// A row reopened on a call that ran or is running shows how it went without another click. The ref
// is one function for every render, so Preact applies it only when the fold mounts and a fold the
// user closed stays closed.
export function openIfCalled(el) {
  if (el?.dataset.called === "true") el.open = true;
}

// Run stays in place, inert while a call runs, so focus stays on it; whatever replaces it hands focus back.
function RunControls({ tool, step, call, idPrefix }) {
  const runID = `${idPrefix}-run`;
  if (step.phase === "confirming") {
    return html`<${Confirm} tool=${tool} idPrefix=${idPrefix} args=${step.args} onRun=${() => call.run(step.args)} onCancel=${call.reset} />`;
  }
  const running = step.phase === "running";
  return html`<span class="run-controls" data-refocus=${runID}>
    <button type="button" id=${runID} class="button" aria-disabled=${String(running)} onClick=${running ? null : call.submit}>
      ${running ? "Running…" : `Run ${tool.name}`}
    </button>
    ${running && html`<button type="button" class="button secondary" onClick=${call.cancel}>Cancel</button>`}
  </span>`;
}

const FRESH_RUN = { form: { inputs: {}, extra: {}, json: null, errors: {} }, step: { phase: "idle" } };

// useToolRuns keeps each tool's form and call above its row, so a collapsed or filtered-out row
// keeps a running call, and opening it again shows how the call ended.
export function useToolRuns() {
  const [runs, setRuns] = useState({});
  return (tool) => [
    runOf(runs, tool),
    (change) => setRuns((all) => ({ ...all, [tool]: change(runOf(all, tool)) })),
  ];
}

// Tool and argument names come from the upstream, so a name like "constructor" must not read Object's.
const runOf = (runs, tool) => (Object.hasOwn(runs, tool) ? runs[tool] : FRESH_RUN);

function useInvoke(server, tool, [{ form, step }, update], idPrefix) {
  const setForm = (change) => update((r) => ({ ...r, form: change(r.form) }));
  const setStep = (next) => update((r) => ({ ...r, step: next }));
  const run = async (args) => {
    const abort = new AbortController();
    setStep({ phase: "running", args, abort });
    try {
      const result = await callTool({ server, tool: tool.name, args, signal: abort.signal });
      setStep({ phase: "done", args, result });
    } catch (err) {
      setStep({ phase: "failed", args, message: callErrorMessage(err, { tool: tool.name, server }) });
    }
  };
  const submit = () => {
    const collected = collectArguments(tool.inputSchema, form);
    setForm((f) => ({ ...f, errors: collected.errors }));
    if (Object.keys(collected.errors).length > 0) focusFirstInvalid(idPrefix);
    const plan = planCall(tool.annotations, collected);
    if (plan.phase === "running") run(plan.args);
    else if (plan.phase === "confirming") setStep(plan);
  };
  return {
    form, step, run, submit,
    cancel: () => step.abort?.abort(),
    reset: () => setStep({ phase: "idle" }),
    setInput: (name, input) => setForm((f) => ({ ...f, inputs: { ...f.inputs, [name]: input }, errors: without(f.errors, name) })),
    setJSON: (json) => setForm((f) => ({ ...f, json })),
    toJSON: () => setForm((f) => formToJSON(tool.inputSchema, f)),
    toForm: () => setForm((f) => formFromJSON(tool.inputSchema, f)),
  };
}

// After the render that marks the fields, so the field is announced with its error.
function focusFirstInvalid(idPrefix) {
  setTimeout(() => globalThis.document?.getElementById(idPrefix)?.querySelector('[aria-invalid="true"]')?.focus());
}

function without(errors, name) {
  const { [name]: _, ...rest } = errors;
  return rest;
}

function collectArguments(schema, form) {
  if (form.json === null) return withRequired(schema, argumentsFrom(schema, form.inputs, form.extra), { byField: true });
  const parsed = parseArgumentsJSON(form.json);
  if (parsed.error) return { args: {}, errors: { "": parsed.error } };
  return withRequired(schema, { args: parsed.args, errors: {} }, { byField: false });
}

// A field that won't parse keeps the form, so switching views never drops what the user typed.
function formToJSON(schema, form) {
  const { args, errors } = argumentsFrom(schema, form.inputs, form.extra);
  return Object.keys(errors).length > 0 ? { ...form, errors } : { ...form, json: pretty(args), errors: {} };
}

function formFromJSON(schema, form) {
  const parsed = parseArgumentsJSON(form.json);
  if (parsed.error) return { ...form, errors: { "": parsed.error } };
  return { ...inputsFrom(schema, parsed.args), json: null, errors: {} };
}

export function ArgumentFields({ schema, form, idPrefix, onInput }) {
  const props = formProps(schema);
  const fields = schemaFields(schema).filter((field) => field.name !== RESERVED);
  const unlisted = hasUnlistedFields(schema) ? "Takes arguments the form can't list: see the JSON schema, and edit as JSON." : "Takes no arguments.";
  return html`<div class="arg-fields">
    ${fields.length === 0 && html`<p class="muted">${unlisted}</p>`}
    ${fields.map((field) => html`<${ArgumentField}
      key=${field.name} id=${`${idPrefix}-arg-${field.name}`} field=${field} prop=${props[field.name]}
      input=${Object.hasOwn(form.inputs, field.name) ? form.inputs[field.name] : UNSET}
      error=${form.errors[field.name]} onInput=${(input) => onInput(field.name, input)} />`)}
    ${Object.keys(form.extra).length > 0 &&
      html`<p class="muted">Also sent, from the JSON view: ${Object.keys(form.extra).join(", ")}</p>`}
  </div>`;
}

function ArgumentField({ id, field, prop, input, error, onInput }) {
  const kind = inputKind(prop);
  // Only a string field sends what's left when its text is cleared; other kinds parse it.
  const empty = kind === "string" && input.state === "set" && input.text === "";
  return html`<div class="arg">
    <label for=${id}><${FieldName} field=${field} /></label>
    <${FieldNotes} field=${field} />
    <${Control} id=${id} kind=${kind} prop=${prop} input=${input} onInput=${onInput} errorID=${error ? `${id}-error` : null} />
    <span class="arg-state">
      ${{ null: "sends null", unset: "not sent" }[input.state] ?? (empty ? "sends empty text" : "")}
      ${input.state !== "unset" && html`<button type="button" class="link" onClick=${() => onInput(UNSET)}>Don't send</button>`}
      ${nullable(prop) && input.state !== "null" && html`<button type="button" class="link" onClick=${() => onInput(NULL)}>Send null</button>`}
    </span>
    ${error && html`<span class="field-error" id=${`${id}-error`}>${error}</span>`}
  </div>`;
}

function Control({ id, kind, prop, input, onInput, errorID }) {
  const value = input.state === "set" ? input.text : "";
  const set = (e) => onInput(setTo(e.currentTarget.value));
  const invalid = { "aria-invalid": errorID ? "true" : null, "aria-describedby": errorID };
  if (kind === "boolean" || kind === "enum") {
    const options = kind === "boolean" ? ["true", "false"] : prop.enum.map((v) => JSON.stringify(v));
    return html`<select id=${id} ...${invalid} value=${value} onChange=${set}>
      <option value="" disabled>choose…</option>
      ${options.map((label, i) => html`<option value=${kind === "boolean" ? label : String(i)}>${label}</option>`)}
    </select>`;
  }
  if (kind === "lines" || kind === "json") {
    const hint = kind === "lines" ? "one per line" : "JSON";
    return html`<textarea id=${id} ...${invalid} rows="3" placeholder=${hint} value=${value} onInput=${set} />`;
  }
  const numeric = kind === "number" || kind === "integer";
  return html`<input id=${id} ...${invalid} type="text" inputmode=${numeric ? "decimal" : "text"} value=${value} onInput=${set} />`;
}

export function Confirm({ tool, args, onRun, onCancel, idPrefix }) {
  const strong = confirmLevel(tool.annotations) === "strong";
  // Focus lands where Enter is safe: on Cancel when the tool says it's destructive.
  const run = useRef(null);
  const cancel = useRef(null);
  useEffect(() => {
    (strong ? cancel : run).current?.focus();
  }, []);
  return html`<div class=${strong ? "confirm confirm-strong" : "confirm"} role="alertdialog"
      aria-labelledby=${`${idPrefix}-confirm`} data-refocus=${`${idPrefix}-run`} onKeyDown=${cancelOnEscape(onCancel)}>
    <p id=${`${idPrefix}-confirm`}>${strong
      ? html`<strong>${tool.name} says it can delete or overwrite data.</strong> Run it for real with these arguments?`
      : `${tool.name} doesn't say it's read-only, so it may change things. Run it for real with these arguments?`}</p>
    <pre>${pretty(args)}</pre>
    <button type="button" ref=${run} class=${strong ? "button danger" : "button"} onClick=${onRun}>Run it</button>
    <button type="button" ref=${cancel} class="button secondary" onClick=${onCancel}>Cancel</button>
  </div>`;
}

// Escape answers the confirmation as Cancel; stopping it keeps the list from closing the whole row.
export function cancelOnEscape(onCancel) {
  return (e) => {
    if (e.key !== "Escape") return;
    e.stopPropagation();
    onCancel();
  };
}

function CallResultView({ result, forAgents }) {
  const notice = trimNotice(result.agent);
  return html`<div class="call-result" aria-live="polite">
    ${result.agent?.isError === true && html`<p class="notice notice-failed">The tool reported an error; this is what it returned.</p>`}
    <p class="muted">${tokenLine(result, { trimmed: notice !== null })}</p>
    ${notice && html`<p class="notice">mini trimmed this for agents. An agent can read the cut parts back if it needs them.</p>`}
    <h4>${forAgents ? "What an agent gets" : "What an agent would get if enabled"}</h4>
    ${resultParts(result.agent).map((part) => html`<p class="part-label">${part.label}</p><pre>${part.text}</pre>`)}
    <details>
      <summary>Exactly what an agent gets</summary>
      <pre>${pretty(result.agent)}</pre>
    </details>
    <details>
      <summary>What the server sent</summary>
      <pre>${pretty(result.raw)}</pre>
    </details>
  </div>`;
}
