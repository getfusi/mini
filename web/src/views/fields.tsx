import type { SchemaField } from "../model/schema.ts";
import { RichText } from "./text.tsx";

export function FieldName({ field }: { readonly field: SchemaField }) {
  return (
    <>
      <code class="field-name">{field.name}</code>
      <span class="field-type">{field.type}</span>
      {field.required && <span class="chip">required</span>}
    </>
  );
}

export function FieldNotes({ field }: { readonly field: SchemaField }) {
  return (
    <>
      {field.description && (
        <p class="description">
          <RichText text={field.description} />
        </p>
      )}
      {field.values.length > 0 && (
        <p class="muted">
          One of: <code>{field.values.join(", ")}</code>
        </p>
      )}
      {field.defaultValue !== null && (
        <p class="muted">
          Default: <code>{field.defaultValue}</code>
        </p>
      )}
    </>
  );
}
