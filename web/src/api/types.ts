// The JSON the Go handlers send and accept, held to internal/configui/testdata/wire by wire.test.ts.

export const STATES = ["logging_in", "connecting", "ready", "needs_login", "failed", "disabled"] as const;
export type State = (typeof STATES)[number];

export const COMMAND_PROBLEMS = ["missing", "not_on_path", "not_executable"] as const;
export type CommandProblem = (typeof COMMAND_PROBLEMS)[number];

export const NEW_TOOLS_MODES = ["visible", "hidden"] as const;
export type NewToolsMode = (typeof NEW_TOOLS_MODES)[number];

export interface Session {
  bearer: string;
  server: string;
}

export interface Permissions {
  new_tools: NewToolsMode;
  listed: string[];
}

// The permissions to save, with the ones the page loaded, which the file must still hold.
export interface ApplyRequest extends Permissions {
  loaded: Permissions;
}

// Annotations and schemas are the upstream's own and untrusted, so they stay unknown until checked.
export interface Tool {
  name: string;
  title?: string;
  description?: string;
  annotations?: unknown;
  inputSchema?: unknown;
  outputSchema?: unknown;
  hidden: boolean;
}

export interface ServerView extends Permissions {
  name: string;
  state: State;
  host?: string;
  config_file?: string;
  retrying?: boolean;
  missing_env?: string[];
  unset_env_remedy?: string;
  shell_profile_error?: string;
  untrusted?: boolean;
  unreadable?: boolean;
  last_error?: string;
  command?: string;
  command_problem?: CommandProblem;
  login_revoked?: boolean;
  tools: Tool[];
  tool_count?: number;
}

export interface CallRequest {
  tool: string;
  arguments?: unknown;
}

export interface CallResult {
  raw: unknown;
  agent: unknown;
  raw_tokens: number;
  agent_tokens: number;
}

export interface ErrorReply {
  error: string;
  message?: string;
  command?: string;
}
