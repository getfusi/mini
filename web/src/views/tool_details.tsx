import { Fragment } from "preact";
import type { RunUpdate } from "../hooks/tool_runs.ts";
import type { ToolRun } from "../model/invoke_form.ts";
import { formatSchema, hasUnlistedFields, schemaFields, type SchemaField } from "../model/schema.ts";
import type { ToolView } from "../model/tools.ts";
import { FieldName, FieldNotes } from "./fields.tsx";
import { Heading, Subheadings } from "./headings.tsx";
import { InvokePanel } from "./invoke_panel.tsx";
import { RichText } from "./text.tsx";

export interface ToolDetailsProps {
  readonly id: string;
  readonly tool: ToolView;
  readonly server: string;
  readonly run: readonly [ToolRun, RunUpdate];
  readonly query: string;
}

export function ToolDetails({ id, tool, server, run, query }: ToolDetailsProps) {
  return (
    <div class="tool-details" id={id}>
      {tool.description && (
        <p class="description">
          <RichText text={tool.description} query={query} />
        </p>
      )}
      <SchemaJSON summary="Input JSON schema" schema={tool.inputSchema} />
      <details>
        <summary>Annotations</summary>
        <pre>{Object.keys(tool.annotations).length > 0 ? formatSchema(tool.annotations) : "None"}</pre>
      </details>
      <Subheadings>
        <InvokePanel server={server} tool={tool} idPrefix={id} run={run} />
        {tool.outputSchema !== undefined && <OutputSchema schema={tool.outputSchema} />}
      </Subheadings>
    </div>
  );
}

function OutputSchema({ schema }: { readonly schema: unknown }) {
  const fields = schemaFields(schema);
  return (
    <section class="schema">
      <Heading class="schema-heading">Output</Heading>
      {fields.length > 0 ? (
        <FieldList fields={fields} />
      ) : (
        <p class="muted">{hasUnlistedFields(schema) ? "See the JSON schema." : "No fields."}</p>
      )}
      <SchemaJSON summary="JSON schema" schema={schema} />
    </section>
  );
}

function SchemaJSON({ summary, schema }: { readonly summary: string; readonly schema: unknown }) {
  if (schema === undefined) return null;
  return (
    <details>
      <summary>{summary}</summary>
      <pre>{formatSchema(schema)}</pre>
    </details>
  );
}

function FieldList({ fields }: { readonly fields: SchemaField[] }) {
  return (
    <dl class="fields">
      {fields.map((field) => (
        <Fragment key={field.name}>
          <dt>
            <FieldName field={field} />
          </dt>
          <dd>
            <FieldNotes field={field} />
          </dd>
        </Fragment>
      ))}
    </dl>
  );
}
