import { Fragment } from "preact";
import type { CallResult } from "../api/types.ts";
import { resultParts, tokenLine, trimNotice } from "../model/invoke.ts";
import { prettyJSON } from "../model/invoke_form.ts";
import { field } from "../model/util.ts";
import { Heading } from "./headings.tsx";

export function CallResultView({ result, forAgents }: { readonly result: CallResult; readonly forAgents: boolean }) {
  const notice = trimNotice(result.agent);
  return (
    <div class="call-result" aria-live="polite">
      {field(result.agent, "isError") === true && (
        <p class="notice notice-failed">The tool reported an error; this is what it returned.</p>
      )}
      <p class="muted">{tokenLine(result, { trimmed: notice !== null })}</p>
      {notice && (
        <p class="notice">mini trimmed this for agents. An agent can read the cut parts back if it needs them.</p>
      )}
      <Heading class="result-heading">
        {forAgents ? "What an agent gets" : "What an agent would get if enabled"}
      </Heading>
      <ResultParts result={result.agent} />
      <RawJSON summary="Exactly what an agent gets" value={result.agent} />
      <RawJSON summary="What the server sent" value={result.raw} />
    </div>
  );
}

function ResultParts({ result }: { readonly result: unknown }) {
  return (
    <>
      {resultParts(result).map((part, i) => (
        <Fragment key={i}>
          <p class="part-label">{part.label}</p>
          <pre>{part.text}</pre>
        </Fragment>
      ))}
    </>
  );
}

function RawJSON({ summary, value }: { readonly summary: string; readonly value: unknown }) {
  return (
    <details>
      <summary>{summary}</summary>
      <pre>{prettyJSON(value)}</pre>
    </details>
  );
}
