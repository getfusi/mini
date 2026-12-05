import type { ComponentChildren } from "preact";
import type { ServerView } from "../api/types.ts";
import {
  APPLY_NOTE,
  absentSummary,
  kindsOffered,
  toolCounts,
  toolSummary,
  type EnabledCount,
  type ToolCounts,
} from "../model/configure.ts";
import { filterID, sectionID, type Section } from "../model/listing.ts";
import type { ToolKind } from "../model/tools.ts";
import { SectionMark } from "./section_mark.tsx";

export interface ConfigureCardProps {
  readonly server: ServerView;
  readonly open: boolean;
  readonly fadeContents?: boolean;
  readonly onReview: () => void;
  readonly onExpand: (kind: ToolKind) => void;
  readonly children?: ComponentChildren;
}

export function ConfigureCard({ server, open, fadeContents, onReview, onExpand, children }: ConfigureCardProps) {
  const counts = toolCounts(server);
  const absent = absentSummary(server);
  return (
    <section
      class={fadeContents ? "card configure fade-contents" : "card configure"}
      aria-labelledby="configure-heading"
    >
      <header class="configure-header">
        <h2 id="configure-heading">Configure tools</h2>
        <span class="optional">Optional</span>
        {!open && counts.total > 0 && <ReviewButton server={server} onReview={onReview} />}
      </header>
      <p class="configure-summary">{toolSummary(server, counts)}</p>
      {!open && absent && <p class="configure-absent">{absent}</p>}
      {counts.total > 0 && <KindCounts server={server} counts={counts} open={open} onExpand={onExpand} />}
      {open && (
        <div class="configure-body">
          <p class="purpose-note">{APPLY_NOTE}</p>
          {children}
        </div>
      )}
    </section>
  );
}

export function ConfigureCardLoading() {
  return (
    <section class="card configure configure-loading fade-in" aria-labelledby="configure-heading" aria-busy="true">
      <header class="configure-header">
        <h2 id="configure-heading">Configure tools</h2>
        <span class="optional">Optional</span>
      </header>
      <p class="configure-summary loading-line" role="status">
        <span class="spinner" aria-hidden="true" />
        Loading tools…
      </p>
    </section>
  );
}

interface KindCountsProps extends Pick<ConfigureCardProps, "server" | "open" | "onExpand"> {
  readonly counts: ToolCounts;
}

function KindCounts({ server, counts, open, onExpand }: KindCountsProps) {
  return (
    <p class="kind-counts">
      {kindsOffered(counts).map((s) => (
        <KindCount key={s.kind} {...{ server, open, onExpand }} section={s} count={counts.byKind[s.kind]} />
      ))}
    </p>
  );
}

// Review hands focus to the filter it reveals.
function ReviewButton({ server, onReview }: { readonly server: ServerView; readonly onReview: () => void }) {
  return (
    <button
      type="button"
      class="button secondary review-tools"
      data-review
      data-refocus={filterID(server)}
      onClick={onReview}
    >
      Review
    </button>
  );
}

interface KindCountProps {
  readonly server: ServerView;
  readonly section: Section;
  readonly count: EnabledCount;
  readonly open: boolean;
  readonly onExpand: (kind: ToolKind) => void;
}

function KindCount({ server, section, count, open, onExpand }: KindCountProps) {
  const label = (
    <>
      <SectionMark kind={section.kind} />
      {`${section.heading}: ${count.on} of ${count.total} enabled`}
    </>
  );
  if (!open) return <span class="kind-count">{label}</span>;
  return (
    <a class="kind-count" href={`#${sectionID(server, section.kind)}`} onClick={() => onExpand(section.kind)}>
      {label}
    </a>
  );
}
