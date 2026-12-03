import { useEffect, useState } from "preact/hooks";
import { openedBySignIn, sessionServer, startSession } from "./api/client.ts";
import { useSlashToFilter, useTouchOnInteraction } from "./hooks/page.ts";
import { errorMessage } from "./model/error_copy.ts";
import { ServerPage } from "./views/server_page.tsx";
import { MessageBody } from "./views/text.tsx";

export function App() {
  const { server, fatal, fail } = useSession();
  useTouchOnInteraction();
  useSlashToFilter();
  if (fatal !== null) {
    return (
      <div class="notice notice-failed" role="alert">
        <MessageBody message={errorMessage(fatal, sessionServer())} />
      </div>
    );
  }
  if (server === null) return <p class="muted">Loading…</p>;
  return <ServerPage name={server} openedBySignIn={openedBySignIn()} onFatal={fail} />;
}

interface Session {
  readonly server: string | null;
  // What ended the page: a session that couldn't start or expired, or a server that's gone.
  readonly fatal: unknown;
  readonly fail: (err: unknown) => void;
}

function useSession(): Session {
  const [server, setServer] = useState<string | null>(null);
  const [fatal, setFatal] = useState<unknown>(null);
  useEffect(() => {
    startSession().then(setServer).catch(setFatal);
  }, []);
  useEffect(() => {
    if (server) document.title = `${server} · mini`;
  }, [server]);
  return { server, fatal, fail: setFatal };
}
