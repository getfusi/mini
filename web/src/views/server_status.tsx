import type { ServerView } from "../api/types.ts";
import { refreshMessage } from "../model/error_copy.ts";
import { serverStatus, stateLabel, configProblemMessage } from "../model/server_status.ts";
import { MessageBody } from "./text.tsx";

export function hasUnreadableFileDetails(server: ServerView): boolean {
  const problem = server.config_problem;
  return server.unreadable === true && !!problem && !problem.only_trimming_rules && !problem.uses_previous;
}

export function StatusNotice({ server }: { readonly server: ServerView }) {
  if (hasUnreadableFileDetails(server)) return <ConfigNotice server={server} />;
  const status = serverStatus(server);
  return (
    <div class={`notice notice-${status.kind}`} role="status">
      <MessageBody message={status.message} />
    </div>
  );
}

export function ConfigNotice({ server }: { readonly server: ServerView }) {
  const problem = server.config_problem;
  if (!problem) return null;
  const unreadable = hasUnreadableFileDetails(server);
  return (
    <div class={`notice ${unreadable ? "notice-failed" : "notice-warning"}`}>
      <div role="status">
        <MessageBody message={configProblemMessage(server, problem)} />
      </div>
      <details open={unreadable}>
        <summary>Show details</summary>
        <pre>{[server.config_file, problem.detail].filter(Boolean).join("\n")}</pre>
      </details>
    </div>
  );
}

export interface RefreshNoticeProps {
  readonly name: string;
  readonly error: unknown;
  readonly loaded: boolean;
}

export function RefreshNotice({ name, error, loaded }: RefreshNoticeProps) {
  return (
    <div class="notice notice-failed refresh-notice" role="alert">
      <MessageBody message={refreshMessage({ error, name, loaded })} />
    </div>
  );
}

export function ServerHeader({ server }: { readonly server: ServerView }) {
  return (
    <header class="server-header">
      <h1>{server.name}</h1>
      <span class={`state state-${serverStatus(server).kind}`}>{stateLabel(server)}</span>
    </header>
  );
}
