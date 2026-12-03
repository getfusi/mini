import { code, message, type Message } from "./message.ts";
import { field, isServerName, text } from "./util.ts";

function reopenMessage(happened: string, name: string): Message {
  if (isServerName(name)) return message(`${happened} To open this page again, run:`, `mini config ${name}`);
  return message(
    [
      `${happened} To open this page again, run `,
      code("mini config"),
      " followed by the server's name. To see your servers, run:",
    ],
    "mini ls",
  );
}

function expiredMessage(name: string): Message {
  return reopenMessage("This page's session has ended.", name);
}

// A restarted mini listens on a new port, so the open page can't reach it either.
function unreachableMessage(name: string): Message {
  return reopenMessage("mini isn't reachable. It may have stopped or restarted.", name);
}

export interface RefreshFailure {
  error: unknown;
  name: string;
  loaded: boolean;
}

export function refreshMessage({ error, name, loaded }: RefreshFailure): Message {
  if (error instanceof TypeError) {
    const happened = loaded
      ? "This page can't reach mini, so what it shows may be out of date."
      : `This page can't reach mini to load ${name}.`;
    return reopenMessage(`${happened} It keeps trying; if mini stopped or restarted, it won't reconnect.`, name);
  }
  const happened = loaded
    ? `This page couldn't refresh ${name}, so what it shows may be out of date.`
    : `This page couldn't load ${name}.`;
  return message(
    `${happened} It keeps trying. Last error: ${text(field(error, "message")) || "Something went wrong."}`,
  );
}

export function errorMessage(err: unknown, name: string): Message {
  if (field(err, "code") === "session_expired") return expiredMessage(name);
  if (err instanceof TypeError) return unreachableMessage(name);
  return message(text(field(err, "message")) || "Something went wrong.", text(field(err, "command")));
}
