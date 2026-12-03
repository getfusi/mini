import type { Message } from "../model/message.ts";

// A message as one string, code in backticks and its command on a line of its own, to compare whole.
export function messageText(message: Message): string {
  const prose = message.parts.map((part) => (typeof part === "string" ? part : `\`${part.code}\``)).join("");
  return message.command ? `${prose}\n$ ${message.command}` : prose;
}
