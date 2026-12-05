import type { ComponentChildren } from "preact";
import { useRef } from "preact/hooks";
import type { ServerView } from "../api/types.ts";
import { useFittedName, useFocusRecovery, useToolsAfterGreeting, useReviewing } from "../hooks/page.ts";
import { usePermissionEditor, type PermissionEditor } from "../hooks/permission_editor.ts";
import { usePolledServer } from "../hooks/polled_server.ts";
import { useToolList, type ToolListView } from "../hooks/tool_list.ts";
import { useToolRuns, type ToolRuns } from "../hooks/tool_runs.ts";
import { APPLY_NOTE, configureLayout } from "../model/configure.ts";
import { hasEdits } from "../model/permission_edits.ts";
import { signInOutcome } from "../model/server_status.ts";
import { ApplyBar } from "./apply_bar.tsx";
import { ByFusi } from "./by_fusi.tsx";
import { ConfigureCard, ConfigureCardLoading } from "./configure_card.tsx";
import { HeadingsAt } from "./headings.tsx";
import { NewToolsSetting } from "./new_tools_setting.tsx";
import { AbsentNote, DroppedNote } from "./permission_notes.tsx";
import { RefreshNotice, ServerHeader, StatusNotice } from "./server_status.tsx";
import { NotReady, SignedInPanel } from "./sign_in.tsx";
import { ToolList } from "./tool_list.tsx";

export interface ServerPageProps {
  readonly name: string;
  readonly openedBySignIn: boolean;
  readonly onFatal: (err: unknown) => void;
}

// The edits, the list's view and the tool runs live here, above the ready check, so a server that
// reconnects keeps them.
export function ServerPage({ name, openedBySignIn, onFatal }: ServerPageProps) {
  const { server, lastRefreshError, replace } = usePolledServer(onFatal);
  const editor = usePermissionEditor(name, server, replace);
  const list = useToolList(server !== null && hasEdits(server, editor.edits));
  const runs = useToolRuns();
  useFittedName(server?.state, openedBySignIn);
  const greeted = openedBySignIn && signInOutcome(server) !== "failed";
  const [toolsShown, onGreetingPlayed] = useToolsAfterGreeting(greeted);
  const refresh = lastRefreshError !== null && (
    <RefreshNotice name={name} error={lastRefreshError} loaded={server !== null} />
  );
  const ready = server?.state === "ready";
  // Keep the greeting first in every fragment so it stays mounted and its animation plays once.
  return (
    <>
      {greeted && <SignedInPanel name={name} server={server} onPlayed={onGreetingPlayed} />}
      {!ready && refresh}
      {!ready && !greeted && <NotReady name={name} server={server} signedIn={openedBySignIn} />}
      {!ready && greeted && toolsShown && <ConfigureCardLoading />}
      {ready && toolsShown && (
        <ReadyServer name={name} greeted={greeted} refresh={refresh} tools={{ server, editor, list, runs }} />
      )}
      {greeted && ready && toolsShown && <ByFusi />}
    </>
  );
}

interface ToolsProps {
  readonly server: ServerView;
  readonly editor: PermissionEditor;
  readonly list: ToolListView;
  readonly runs: ToolRuns;
}

interface ReadyServerProps {
  readonly name: string;
  readonly greeted: boolean;
  readonly refresh: ComponentChildren;
  readonly tools: ToolsProps;
}

function ReadyServer({ name, greeted, refresh, tools }: ReadyServerProps) {
  const [reviewing, onReview] = useReviewing(name);
  const layout = configureLayout({ greeted, reviewing });
  const sectionRef = useRef<HTMLElement>(null);
  const noteFocus = useFocusRecovery(sectionRef);
  const { server } = tools;
  return (
    <section class={greeted ? "server fade-in" : "server"} ref={sectionRef} onFocusIn={noteFocus}>
      {layout === "page" && <ServerHeader server={server} />}
      {layout === "page" && <p class="purpose">{PURPOSE}</p>}
      {refresh}
      {server.login_revoked === true && <StatusNotice server={server} />}
      {layout === "page" ? (
        <HeadingsAt level={2}>
          <ToolsEditor {...tools} />
        </HeadingsAt>
      ) : (
        <ToolsCard tools={tools} open={layout === "open"} onReview={onReview} />
      )}
    </section>
  );
}

const PURPOSE = `Choose which tools your agents can use. ${APPLY_NOTE}`;

function ToolsCard({
  tools,
  open,
  onReview,
}: {
  readonly tools: ToolsProps;
  readonly open: boolean;
  readonly onReview: () => void;
}) {
  return (
    <ConfigureCard server={tools.server} open={open} onReview={onReview} onExpand={tools.list.openSection}>
      {open && (
        <HeadingsAt level={3}>
          <ToolsEditor {...tools} />
        </HeadingsAt>
      )}
    </ConfigureCard>
  );
}

function ToolsEditor({ server, editor, list, runs }: ToolsProps) {
  return (
    <>
      <NewToolsSetting server={server} edits={editor.edits} onFlip={editor.flipNewTools} />
      <ToolList server={server} list={list} editor={editor} runs={runs} />
      <AbsentNote server={server} edits={editor.edits} onRemove={editor.remove} filter={list.query} />
      <DroppedNote dropped={editor.dropped} />
      <ApplyBar server={server} editor={editor} list={list} />
    </>
  );
}
