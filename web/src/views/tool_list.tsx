import type { ServerView } from "../api/types.ts";
import type { PermissionEditor } from "../hooks/permission_editor.ts";
import type { ToolListView } from "../hooks/tool_list.ts";
import type { ToolRuns } from "../hooks/tool_runs.ts";
import {
  countLine,
  currentTool,
  filterID,
  matchingTools,
  rovingIndex,
  sectionID,
  toolSections,
  type Section,
} from "../model/listing.ts";
import { isStaged } from "../model/permission_edits.ts";
import { serverTools, type ToolView } from "../model/tools.ts";
import { SectionHeader } from "./section_header.tsx";
import { ToolItem } from "./tool_item.tsx";

export interface ToolListProps {
  readonly server: ServerView;
  readonly list: ToolListView;
  readonly editor: Pick<PermissionEditor, "edits" | "flip" | "setMany">;
  readonly runs: ToolRuns;
}

export function ToolList({ server, list, editor, runs }: ToolListProps) {
  const tools = serverTools(server);
  if (tools.length === 0) return <p class="muted">{server.name} offers no tools.</p>;
  const matched = matchingTools(tools, list.query);
  const shown = list.changesOnly ? matched.filter((t) => isStaged(t, editor.edits)) : matched;
  const rows = { allTools: tools, hintID: `tool-keys-${server.name}` };
  return (
    <>
      <ToolFilter id={filterID(server)} query={list.query} onQuery={list.setQuery} />
      <ShownBar count={countLine(tools, shown)} hintID={rows.hintID} />
      {toolSections(shown).map((section) => (
        <ToolSection key={section.kind} {...{ server, list, editor, runs, section, rows }} />
      ))}
      {shown.length === 0 && (
        <p class="muted tool-empty">
          {list.changesOnly ? "No changed tools match the filter." : `No tools match “${list.query.trim()}”.`}
        </p>
      )}
    </>
  );
}

function ShownBar({ count, hintID }: { readonly count: string; readonly hintID: string }) {
  return (
    <div class="shown-bar">
      <p class="tool-count" aria-live="polite" tabIndex={-1}>
        {count}
      </p>
      {/* Hidden visually but kept for screen readers (aria-describedby), the only way they learn the arrow keys. */}
      <p class="visually-hidden" id={hintID}>
        Up and down arrows move between tools within a section; Escape closes an open tool.
      </p>
    </div>
  );
}

interface ToolSectionProps extends ToolListProps {
  readonly section: Section & { readonly tools: ToolView[] };
  readonly rows: { readonly allTools: ToolView[]; readonly hintID: string };
}

function ToolSection(props: ToolSectionProps) {
  const { server, list, editor, section } = props;
  const filtered = list.query.trim() !== "" || list.changesOnly;
  const open = filtered || !list.collapsed.has(section.kind);
  const id = sectionID(server, section.kind);
  return (
    <section class={open ? "kind-section" : "kind-section is-collapsed"}>
      <SectionHeader
        id={id}
        section={section}
        state={{ open, filtered }}
        edits={editor.edits}
        onSetMany={editor.setMany}
        onCollapse={list.toggleSection}
      />
      {open && <ToolRows id={`${id}-tools`} {...props} />}
    </section>
  );
}

function ToolRows({ id, server, list, editor, runs, section, rows }: ToolSectionProps & { readonly id: string }) {
  const tabStopTool = currentTool(section.tools, list.tabStop);
  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- keys and focus bubble up from the rows' controls; the list itself never takes focus
    <ul
      class="tool-list card"
      id={id}
      onFocusIn={(e) => noteTabStop(e, list.setTabStop)}
      onKeyDown={(e) => listKey(e, list.toggleTool)}
    >
      {section.tools.map((tool) => (
        <ToolItem
          key={tool.name}
          tool={tool}
          server={server.name}
          panelID={`tool-${server.name}-${rows.allTools.indexOf(tool)}`}
          hintID={tool.name === tabStopTool ? rows.hintID : null}
          {...{ list, editor, runs }}
        />
      ))}
    </ul>
  );
}

function rowOf(target: EventTarget | null): HTMLLIElement | null {
  return target instanceof Element ? target.closest<HTMLLIElement>("li[data-tool]") : null;
}

function noteTabStop(e: FocusEvent, onTabStop: ToolListView["setTabStop"]): void {
  const row = rowOf(e.target);
  const name = row?.dataset["tool"];
  if (row?.parentElement && name !== undefined)
    onTabStop({ name, index: [...row.parentElement.children].indexOf(row) });
}

// The list is one Tab stop: arrows move a row's button to the same button in another row, and Escape
// closes the open row from anywhere inside it but a Try it field, where it would lose the user's place.
function listKey(e: KeyboardEvent, onToggle: (name: string) => void): void {
  const row = rowOf(e.target);
  const name = row?.dataset["tool"];
  if (!row || name === undefined || !(e.currentTarget instanceof HTMLElement)) return;
  if (e.key === "Escape") {
    if (!row.classList.contains("open") || isFormControl(e.target)) return;
    e.preventDefault();
    onToggle(name);
    row.querySelector<HTMLElement>(".tool-row")?.focus();
    return;
  }
  const control = [".tool-row", ".switch"].find((c) => e.target instanceof Element && e.target.matches(c));
  const rows = [...e.currentTarget.children];
  const next = control === undefined ? null : rovingIndex(e.key, rows.indexOf(row), rows.length);
  if (next === null || control === undefined) return;
  e.preventDefault();
  rows[next]?.querySelector<HTMLElement>(control)?.focus();
}

interface ToolFilterProps {
  readonly id: string;
  readonly query: string;
  readonly onQuery: (query: string) => void;
}

function ToolFilter({ id, query, onQuery }: ToolFilterProps) {
  return (
    <input
      id={id}
      type="search"
      class="tool-filter"
      aria-label="Filter tools"
      placeholder="Filter by name or description"
      autocomplete="off"
      value={query}
      onInput={(e) => onQuery(e.currentTarget.value)}
    />
  );
}

function isFormControl(target: EventTarget | null): boolean {
  return target instanceof Element && target.matches("input, textarea, select");
}
