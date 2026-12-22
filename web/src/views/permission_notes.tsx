import type { Permission, ServerView } from "../api/types.ts";
import { anyNameMatches } from "../model/listing.ts";
import { message, nameList } from "../model/message.ts";
import { absentNames, absentPermission, type Edits } from "../model/permission_edits.ts";
import { plural } from "../model/util.ts";
import { MessageBody } from "./text.tsx";

const ABSENT_COPY: Record<Permission, (n: number, server: string) => string> = {
  disabled: (n, server) =>
    `${plural(n, "it", "them")} as disabled, so ${plural(n, "it'll", "they'll")} stay disabled if ${server} adds ${plural(n, "it", "them")} back.`,
  enabled: (n, server) =>
    `${plural(n, "it", "them")} as enabled, so ${plural(n, "it'll", "they'll")} be enabled if ${server} adds ${plural(n, "it", "them")} back.`,
};

export interface AbsentNoteProps {
  readonly server: ServerView;
  readonly edits: Edits;
  readonly onRemove: () => void;
  readonly filter: string;
}

export function AbsentNote({ server, edits, onRemove, filter }: AbsentNoteProps) {
  const names = absentNames(server);
  if (names.length === 0 || edits.newTools !== null || !anyNameMatches(names, filter)) return null;
  const removing = edits.removed.size > 0;
  const prose = [
    `${server.name} doesn't offer `,
    ...nameList(names),
    ` right now. Your configuration still lists ${ABSENT_COPY[absentPermission(server)](names.length, server.name)}`,
  ];
  return (
    <section
      class={removing ? "notice absent is-staged" : "notice absent"}
      aria-label={`Tools ${server.name} doesn't offer right now`}
    >
      <MessageBody message={message(prose)} />
      <AbsentActions removing={removing} count={names.length} onRemove={onRemove} />
    </section>
  );
}

interface AbsentActionsProps {
  readonly removing: boolean;
  readonly count: number;
  readonly onRemove: () => void;
}

function AbsentActions({ removing, count, onRemove }: AbsentActionsProps) {
  return (
    <div class="absent-actions">
      {removing && <span class="chip chip-staged">will be removed</span>}
      <button
        type="button"
        class="flip"
        onClick={onRemove}
        aria-label={removing ? `Keep ${plural(count, "it", "them")} in your configuration` : undefined}
      >
        {removing ? "Undo" : "Remove from configuration"}
      </button>
    </div>
  );
}

export function DroppedNote({ dropped }: { readonly dropped: readonly string[] }) {
  if (dropped.length === 0) return null;
  const n = dropped.length;
  return (
    <p class="notice" role="status">
      {`${dropped.join(", ")} ${plural(n, "is", "are")} no longer offered, so ${plural(n, "its change was", "their changes were")} dropped.`}
    </p>
  );
}
