import {
  COMMAND_PROBLEMS,
  type CommandProblem,
  type ServerView,
  type State,
  type ConfigProblem,
} from "../api/types.ts";
import { code, link, message, partsFromBackticks, type Message, type MessagePart } from "./message.ts";
import { isArray, text } from "./util.ts";

export type StatusKind = State | "cant_start" | "invalid_config";

export interface ServerStatus {
  kind: StatusKind;
  message: Message;
}

const STATE_LABELS: Record<StatusKind, string> = {
  logging_in: "logging in",
  ready: "ready",
  invalid_config: "invalid config",
  connecting: "connecting",
  cant_start: "can't start",
  needs_login: "needs login",
  needs_token: "needs token",
  failed: "failed",
  disabled: "turned off",
};

export function stateLabel(server: ServerView): string {
  return STATE_LABELS[serverStatus(server).kind];
}

// Each message says what happened, then one next step that works from that state.
const STATUS_OF_STATE: Record<State, (server: ServerView) => ServerStatus> = {
  ready: readyStatus,
  logging_in: ({ name }) => ({
    kind: "logging_in",
    message: message(`Finish logging in to ${name} in your browser. This page updates when you're done.`),
  }),
  connecting: (server) => ({ kind: connectingKind(server), message: connectingMessage(server) }),
  needs_login: ({ name }) => ({
    kind: "needs_login",
    message: message(
      `${name} needs you to log in. This page updates once it connects. To log in, run:`,
      `mini login ${name}`,
    ),
  }),
  needs_token: (server) => ({
    kind: "needs_token",
    message: message([
      `${server.name} needs a token before it can connect. Create one on its website and add it to ${serverFile(server)}. This page updates once it connects. `,
      link("See how to add a token", "https://mini.getfusi.com/docs/logins/#tokens-and-api-keys"),
    ]),
  }),
  failed: (server) => ({ kind: "failed", message: failedMessage(server) }),
  disabled: (server) => ({
    kind: "disabled",
    message: message([
      `${server.name} is turned off. Delete `,
      code("enabled: false"),
      ` from ${serverFile(server)}; mini starts it within seconds.`,
    ]),
  }),
};

export function serverStatus(server: ServerView): ServerStatus {
  if (!Object.hasOwn(STATUS_OF_STATE, server.state)) {
    return {
      kind: "failed",
      message: message(`${server.name} is in a state this page doesn't know. To see it, run:`, "mini status"),
    };
  }
  return STATUS_OF_STATE[server.state](server);
}

function readyStatus(server: ServerView): ServerStatus {
  const { name } = server;
  if (server.login_revoked !== true) {
    return { kind: server.config_problem ? "invalid_config" : "ready", message: message([]) };
  }
  return {
    kind: "needs_login",
    message: message(
      `${name} needs a new login: its login was rejected, so agents' calls to it fail. To log in again, run:`,
      `mini login ${name}`,
    ),
  };
}

const COMMAND_PROBLEM_TEXT: Partial<Record<CommandProblem, string>> = {
  missing: "no such file",
  not_executable: "it isn't executable",
};
const KNOWN_COMMAND_PROBLEMS: ReadonlySet<unknown> = new Set(COMMAND_PROBLEMS);

// A command mini can't run isn't on its way to connecting, whatever the daemon's state says.
function connectingKind(server: ServerView): StatusKind {
  return KNOWN_COMMAND_PROBLEMS.has(server.command_problem) ? "cant_start" : "connecting";
}

function connectingMessage(server: ServerView): Message {
  const { name, command_problem: problem } = server;
  const command = text(server.command);
  if (command && problem === "not_on_path") {
    return message([
      "mini couldn't find ",
      code(command),
      ` on its PATH, so ${name} can't start. Install it, or put its full path in `,
      code("command"),
      ` in ${serverFile(server)}; mini retries within seconds.`,
    ]);
  }
  const problemText = problem === undefined ? undefined : COMMAND_PROBLEM_TEXT[problem];
  if (command && problemText) return cantRunMessage(server, command, problemText);
  const lastError = text(server.last_error);
  if (lastError) return message(`${name} hasn't connected yet, and mini keeps trying. Last attempt: ${lastError}`);
  if (!server.retrying) return message(`Connecting to ${name}…`);
  return message(
    `${name} hasn't connected yet, and mini keeps trying. If it doesn't connect within a minute, this shows why:`,
    "mini status",
  );
}

function cantRunMessage(server: ServerView, command: string, problem: string): Message {
  return message([
    `mini couldn't start ${server.name}: `,
    code(command),
    `: ${problem}. Fix `,
    code("command"),
    ` in ${serverFile(server)}; mini retries within seconds.`,
  ]);
}

function failedMessage(server: ServerView): Message {
  const { name } = server;
  const missing = isArray(server.missing_env) ? server.missing_env.map(text).filter(Boolean) : [];
  if (missing.length > 0) return missingEnvMessage(server, missing);
  if (server.untrusted) {
    return message([
      `An agent added ${name}, so mini won't start it until you trust it. Delete the `,
      code("agent_added"),
      ` line from ${serverFile(server)}; mini starts it within seconds.`,
    ]);
  }
  if (server.unreadable) return unreadableFileMessage(server);
  return message(`mini couldn't start ${name}. To see why, run:`, "mini status");
}

function missingEnvMessage(server: ServerView, missing: string[]): Message {
  const shellProblem = text(server.shell_profile_error);
  const parts: MessagePart[] = [
    `${server.name} needs ${missing.join(", ")}, which mini was started without; `,
    ...partsFromBackticks(text(server.unset_env_remedy)),
    ".",
  ];
  if (shellProblem) parts.push(` mini couldn't read your shell profile: ${shellProblem}.`);
  return message(parts);
}

export function configProblemMessage(server: ServerView, problem: ConfigProblem): Message {
  const { only_trimming_rules: onlyRules, rule, uses_previous: usesPrevious } = problem;
  if (!onlyRules && !usesPrevious) return unreadableFileMessage(server);
  const broken = onlyRules ? "trimming rules have" : "settings file has";
  const outcome = usesPrevious ? `is still using the previous ${onlyRules ? "ones" : "settings"}` : "isn't using them";
  const toolsWork = serverStatus(server).kind === "invalid_config" ? " Its tools still work." : "";
  return message([
    `${server.name}'s ${broken} a mistake, so mini ${outcome}.${toolsWork} Fix `,
    ...(rule ? ["the ", code(rule), " rule in "] : [onlyRules ? "them in " : ""]),
    serverFileName(server),
    ".",
  ]);
}

function unreadableFileMessage(server: ServerView): Message {
  const { name } = server;
  return message([
    `${name}'s settings file has a mistake, so ${name} isn't running. Fix `,
    serverFileName(server),
    ". mini picks it up within seconds.",
  ]);
}

function serverFileName(server: ServerView): MessagePart {
  const file = text(server.config_file).split(/[\\/]/).at(-1);
  return file ? code(file) : serverFile(server);
}

function serverFile(server: ServerView): string {
  return text(server.config_file) || `${server.name}'s server file`;
}

export type SignInOutcome = "loading" | "ready" | "failed";

// A sign-in only proves the login: the panel waits on the connect after it, and gives way to the
// server's own notice when that connect fails, so it never greets a server that isn't working.
export function signInOutcome(server: ServerView | null): SignInOutcome {
  if (!server) return "loading";
  if (server.state === "ready") return "ready";
  const waiting =
    server.state === "logging_in" ||
    (serverStatus(server).kind === "connecting" && !server.retrying && !server.last_error);
  return waiting ? "loading" : "failed";
}
