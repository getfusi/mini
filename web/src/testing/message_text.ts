import type { Message, MessagePart } from "../model/message.ts";

// A message as one string, code in backticks, links as in Markdown, and its command on a line of its own.
export function messageText(message: Message): string {
  const prose = message.parts.map(partText).join("");
  return message.command ? `${prose}\n$ ${message.command}` : prose;
}

function partText(part: MessagePart): string {
  if (typeof part === "string") return part;
  return "code" in part ? `\`${part.code}\`` : `[${part.link}](${part.url})`;
}
