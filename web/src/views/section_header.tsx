import { bulkLabel, enabledLine, type Section } from "../model/listing.ts";
import { enabledAfter, isStaged, type Edits } from "../model/permission_edits.ts";
import type { ToolKind, ToolView } from "../model/tools.ts";
import { Heading } from "./headings.tsx";
import { SectionMark } from "./section_mark.tsx";

export interface SectionHeaderProps {
  readonly id: string;
  readonly section: Section & { readonly tools: ToolView[] };
  // While a filter is on, every section with matches stays open, so its toggle does nothing.
  readonly state: { readonly open: boolean; readonly filtered: boolean };
  readonly edits: Edits;
  readonly onSetMany: (tools: ToolView[], enable: boolean) => void;
  readonly onCollapse: (kind: ToolKind) => void;
}

export function SectionHeader({ id, section, state, edits, onSetMany, onCollapse }: SectionHeaderProps) {
  const enabled = section.tools.filter((t) => enabledAfter(t, edits)).length;
  const pending = section.tools.filter((t) => isStaged(t, edits)).length;
  const count = enabledLine({ tools: section.tools, enabled, filtered: state.filtered });
  const bulk = { section, filtered: state.filtered, onSetMany };
  return (
    <header class="section-header">
      <Heading class="section-heading">
        <SectionToggle {...{ id, section, state, onCollapse }}>
          {state.open || pending === 0 ? count : `${count} · ${pending} pending`}
        </SectionToggle>
      </Heading>
      <p class="section-about" id={`${id}-about`}>
        {section.about}
      </p>
      <div class="section-actions">
        <BulkButton {...bulk} verb="Disable" count={enabled} />
        <BulkButton {...bulk} verb="Enable" count={section.tools.length - enabled} />
      </div>
    </header>
  );
}

interface SectionToggleProps extends Pick<SectionHeaderProps, "id" | "section" | "state" | "onCollapse"> {
  readonly children: string;
}

function SectionToggle({ id, section, state: { open, filtered }, onCollapse, children }: SectionToggleProps) {
  return (
    <button
      type="button"
      class="section-toggle"
      id={id}
      aria-expanded={open}
      aria-controls={`${id}-tools`}
      aria-describedby={`${id}-about`}
      aria-disabled={filtered ? "true" : undefined}
      onClick={filtered ? undefined : () => onCollapse(section.kind)}
    >
      <span class="section-title">
        <SectionMark kind={section.kind} />
        {section.heading}
      </span>
      <span class="section-count">{children}</span>
    </button>
  );
}

interface BulkButtonProps extends Pick<SectionHeaderProps, "section" | "onSetMany"> {
  readonly verb: "Disable" | "Enable";
  readonly count: number;
  readonly filtered: boolean;
}

// Both buttons stay put when one has nothing left to change, so focus stays on the one pressed.
function BulkButton({ section, onSetMany, verb, count, filtered }: BulkButtonProps) {
  const label = bulkLabel({ verb, count, filtered });
  return (
    <button
      type="button"
      class="flip"
      aria-label={`${label} in ${section.heading}`}
      aria-disabled={count === 0}
      onClick={count === 0 ? undefined : () => onSetMany(section.tools, verb === "Enable")}
    >
      {label}
    </button>
  );
}
