// The JSON the Go handlers send and accept, held to internal/configui/testdata/wire by wire.test.ts.

export const STATES = [
  "logging_in",
  "connecting",
  "ready",
  "needs_login",
  "needs_token",
  "failed",
  "disabled",
] as const;
export type State = (typeof STATES)[number];

export const COMMAND_PROBLEMS = ["missing", "not_on_path", "not_executable"] as const;
export type CommandProblem = (typeof COMMAND_PROBLEMS)[number];

export const PERMISSIONS = ["enabled", "disabled"] as const;
export type Permission = (typeof PERMISSIONS)[number];

export interface Session {
  bearer: string;
  server: string;
}

export interface Permissions {
  new_tools: Permission;
  tools: Record<string, Permission>;
}

export interface ApplyRequest {
  new_tools?: Permission;
  tools: Record<string, Permission>;
  remove: string[];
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
  permission: Permission;
}

export interface ConfigProblem {
  only_trimming_rules?: boolean;
  rule?: string;
  detail: string;
  uses_previous?: boolean;
}

export interface ServerView {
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
  config_problem?: ConfigProblem;
  permissions: Permissions;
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
