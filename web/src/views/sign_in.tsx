import signInScreen from "../../../internal/webtheme/sign_in.json";
import type { ServerView } from "../api/types.ts";
import { serverStatus, signInOutcome } from "../model/server_status.ts";
import { ServerHeader, StatusNotice } from "./server_status.tsx";

interface SignInStatusProps {
  readonly tone: "success" | "danger";
  readonly label: string;
}

function SignInStatus({ tone, label }: SignInStatusProps) {
  return (
    <p class={`sign-in-status sign-in-${tone}`} id="sign-in-status">
      <svg class="cap-mark" viewBox={signInScreen.viewBox} aria-hidden="true">
        <path d={signInScreen.marks[tone]} />
      </svg>
      <span class="sign-in-label">{label}</span>
    </p>
  );
}

function SignInHeading({ name, host }: { readonly name: string; readonly host: string | undefined }) {
  return (
    <>
      <h1 class="sign-in-name rise" id="sign-in-heading">
        {name}
      </h1>
      {host && <p class="sign-in-host rise">{host}</p>}
    </>
  );
}

export function SignedInPanel({ name, server }: { readonly name: string; readonly server: ServerView | null }) {
  const ready = signInOutcome(server) === "ready";
  return (
    <>
      <section class="sign-in" aria-labelledby="sign-in-status sign-in-heading">
        <SignInStatus tone="success" label={signInScreen.labels.connected} />
        <SignInHeading name={name} host={server?.host} />
        <div class="rise" aria-live="polite">
          {ready ? (
            <>
              <p class="sign-in-message">{signInScreen.connected.message.replace("{name}", name)}</p>
              <p class="sign-in-hint">{signInScreen.connected.hint}</p>
            </>
          ) : (
            <p class="sign-in-message muted">Loading tools…</p>
          )}
        </div>
      </section>
      <hr class="sign-in-rule sign-in-rule-success" />
    </>
  );
}

export function SignInFailedPanel({ server }: { readonly server: ServerView }) {
  const label = serverStatus(server).kind === "needs_auth" ? signInScreen.labels.failed : "Couldn't connect";
  return (
    <>
      <section class="sign-in" aria-labelledby="sign-in-status sign-in-heading">
        <SignInStatus tone="danger" label={label} />
        <SignInHeading name={server.name} host={server.host} />
        <StatusNotice server={server} />
      </section>
      <hr class="sign-in-rule sign-in-rule-danger" />
    </>
  );
}

export interface NotReadyProps {
  readonly name: string;
  readonly server: ServerView | null;
  readonly signedIn: boolean;
}

export function NotReady({ name, server, signedIn }: NotReadyProps) {
  if (!server) return <p class="muted">Loading {name}…</p>;
  return (
    <section class="server">
      {signedIn ? (
        <SignInFailedPanel server={server} />
      ) : (
        <>
          <ServerHeader server={server} />
          <StatusNotice server={server} />
        </>
      )}
    </section>
  );
}
