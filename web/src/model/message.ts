export type MessagePart = string | { code: string } | { link: string; url: string };

export interface Message {
  parts: MessagePart[];
  // "" for none.
  command: string;
}

export function message(parts: MessagePart | MessagePart[], command = ""): Message {
  return { parts: [parts].flat(), command };
}

export function code(name: string): MessagePart {
  return { code: name };
}

export function link(label: string, url: string): MessagePart {
  return { link: label, url };
}

export interface Span {
  text: string;
  code: boolean;
}

export function codeSpans(text: string): Span[] {
  return text
    .split(/(`[^`\n]+`)/)
    .filter((part) => part !== "")
    .map((part) => (/^`[^`\n]+`$/.test(part) ? { text: part.slice(1, -1), code: true } : { text: part, code: false }));
}

export function partsFromBackticks(text: string): MessagePart[] {
  return codeSpans(text).map((span) => (span.code ? code(span.text) : span.text));
}

const NAMES_SHOWN = 5;

export function nameList(names: string[]): MessagePart[] {
  const shown = names.length > NAMES_SHOWN ? names.slice(0, NAMES_SHOWN - 1) : names;
  const more = names.length - shown.length;
  const items = [...shown.map(code), ...(more > 0 ? [`${more} more`] : [])];
  return items
    .flatMap((item, i) => [i === 0 ? "" : i === items.length - 1 ? " and " : ", ", item])
    .filter((p) => p !== "");
}
