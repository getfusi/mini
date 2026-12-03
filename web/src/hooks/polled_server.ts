import { useEffect, useRef, useState } from "preact/hooks";
import type { ServerView } from "../api/types.ts";
import { pollServer } from "../model/poll.ts";

export interface PolledServer {
  readonly server: ServerView | null;
  readonly lastRefreshError: unknown;
  // Installs a view from elsewhere (Apply's reply); a poll that began before it is dropped.
  readonly replace: (view: ServerView) => void;
}

export function usePolledServer(onFatal: (err: unknown) => void): PolledServer {
  const [server, setServer] = useState<ServerView | null>(null);
  const [lastRefreshError, setLastRefreshError] = useState<unknown>(null);
  const generationRef = useRef(0);
  useEffect(
    () => pollServer({ generation: generationRef, onView: setServer, onTrouble: setLastRefreshError, onFatal }),
    [onFatal],
  );
  const replace = (view: ServerView): void => {
    generationRef.current++;
    setServer(view);
  };
  return { server, lastRefreshError, replace };
}
