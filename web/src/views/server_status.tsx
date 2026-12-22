import type { ServerView } from "../api/types.ts";
import { refreshMessage } from "../model/error_copy.ts";
import { serverStatus, stateLabel } from "../model/server_status.ts";
import { MessageBody } from "./text.tsx";

export function StatusNotice({ server }: { readonly server: ServerView }) {
  const status = serverStatus(server);
  return (
    <div class={`notice notice-${status.kind}`} role="status">
      <MessageBody message={status.message} />
    </div>
  );
}

export function TrimmingNotice({ server }: { readonly server: ServerView }) {
  if (!server.trimming_error) return null;
  return (
    <p class="notice notice-failed" role="status">
      {server.trimming_error}
    </p>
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
