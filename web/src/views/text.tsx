import { matchParts } from "../model/listing.ts";
import { codeSpans, type Message } from "../model/message.ts";

export function Highlighted({ text, query = "" }: { readonly text: string; readonly query?: string }) {
  return <>{matchParts(text, query).map((part, i) => (part.match ? <mark key={i}>{part.text}</mark> : part.text))}</>;
}

export function RichText({ text, query = "" }: { readonly text: string; readonly query?: string }) {
  return (
    <>
      {codeSpans(text).map((span, i) =>
        span.code ? (
          <code key={i} class="inline-code">
            <Highlighted text={span.text} query={query} />
          </code>
        ) : (
          <Highlighted key={i} text={span.text} query={query} />
        ),
      )}
    </>
  );
}

export function MessageBody({ message }: { readonly message: Message }) {
  return (
    <>
      <p class="message-prose">
        {message.parts.map((part, i) =>
          typeof part === "string" ? (
            part
          ) : (
            <code key={i} class="inline-code">
              {part.code}
            </code>
          ),
        )}
      </p>
      {message.command && (
        <p class="command">
          <code>{message.command}</code>
        </p>
      )}
    </>
  );
}
