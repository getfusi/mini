import { inputHint, inputKind, setTo, UNSET, formProps, type Input, type InputKind } from "../model/invoke.ts";
import type { ArgumentForm } from "../model/invoke_form.ts";
import { hasUnlistedFields, isSchema, schemaFields, type SchemaField } from "../model/schema.ts";
import { isArray } from "../model/util.ts";
import { FieldName, FieldNotes } from "./fields.tsx";

// mini's own per-call options, which the page's Run doesn't offer.
const RESERVED = "__mini";

export interface ArgumentFieldsProps {
  readonly schema: unknown;
  readonly form: ArgumentForm;
  readonly idPrefix: string;
  readonly onInput: (name: string, input: Input) => void;
}

export function ArgumentFields({ schema, form, idPrefix, onInput }: ArgumentFieldsProps) {
  const props = formProps(schema);
  const fields = schemaFields(schema).filter((field) => field.name !== RESERVED);
  const extra = Object.keys(form.jsonOnlyArgs);
  return (
    <div class="arg-fields">
      {fields.length === 0 && <NoFieldsNote schema={schema} />}
      {fields.map((field, i) => (
        <ArgumentField
          key={field.name}
          // Upstream argument names may hold spaces, which an id can't, so ids are numbered.
          id={`${idPrefix}-arg-${i}`}
          field={field}
          prop={Object.hasOwn(props, field.name) ? props[field.name] : undefined}
          input={(Object.hasOwn(form.inputs, field.name) ? form.inputs[field.name] : undefined) ?? UNSET}
          error={Object.hasOwn(form.errors, field.name) ? form.errors[field.name] : undefined}
          onInput={(input) => onInput(field.name, input)}
        />
      ))}
      {extra.length > 0 && <p class="muted">Also sent, from the JSON view: {extra.join(", ")}</p>}
    </div>
  );
}

function NoFieldsNote({ schema }: { readonly schema: unknown }) {
  const unlisted = hasUnlistedFields(schema);
  return (
    <p class="muted">
      {unlisted ? "Takes arguments the form can't list: see the JSON schema, and edit as JSON." : "Takes no arguments."}
    </p>
  );
}

interface ArgumentFieldProps {
  readonly id: string;
  readonly field: SchemaField;
  readonly prop: unknown;
  readonly input: Input;
  readonly error: string | undefined;
  readonly onInput: (input: Input) => void;
}

function ArgumentField({ id, field, prop, input, error, onInput }: ArgumentFieldProps) {
  const errorID = error === undefined ? undefined : `${id}-error`;
  return (
    <div class="arg">
      <label htmlFor={id}>
        <FieldName field={field} />
      </label>
      <FieldNotes field={field} />
      <Control control={{ id, kind: inputKind(prop), prop, errorID }} input={input} onInput={onInput} />
      {error !== undefined && (
        <span class="field-error" id={errorID}>
          {error}
        </span>
      )}
    </div>
  );
}

interface ControlProps {
  readonly control: {
    readonly id: string;
    readonly kind: InputKind;
    readonly prop: unknown;
    readonly errorID: string | undefined;
  };
  readonly input: Input;
  readonly onInput: (input: Input) => void;
}

function Control({ control: { id, kind, prop, errorID }, input, onInput }: ControlProps) {
  const common = {
    id,
    value: input.state === "set" ? input.text : "",
    "aria-invalid": errorID === undefined ? undefined : ("true" as const),
    "aria-describedby": errorID,
  };
  const set = (e: { currentTarget: { value: string } }): void => onInput(setTo(e.currentTarget.value));
  if (kind === "boolean" || kind === "enum") {
    return (
      <select {...common} onChange={set}>
        <option value="">choose…</option>
        <Choices kind={kind} prop={prop} />
      </select>
    );
  }
  const hint = inputHint(kind, prop);
  if (kind === "lines" || kind === "textOrJSON" || kind === "json")
    return <textarea {...common} rows={3} placeholder={hint} onInput={set} />;
  const inputMode = kind === "number" || kind === "integer" ? "decimal" : "text";
  return <input {...common} type="text" inputMode={inputMode} placeholder={hint} onInput={set} />;
}

function Choices({ kind, prop }: { readonly kind: "boolean" | "enum"; readonly prop: unknown }) {
  const values = kind === "boolean" ? [true, false] : isSchema(prop) && isArray(prop.enum) ? prop.enum : [];
  return (
    <>
      {values.map((v, i) => (
        // An enum's option values are indexes, since its values can be any JSON.
        <option key={i} value={kind === "boolean" ? String(v) : String(i)}>
          {typeof v === "string" ? v : JSON.stringify(v)}
        </option>
      ))}
    </>
  );
}
