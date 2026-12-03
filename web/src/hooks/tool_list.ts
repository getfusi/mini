import { useEffect, useState } from "preact/hooks";
import { foldedSections, NO_CURRENT_ROW, type CurrentRow } from "../model/listing.ts";
import type { ToolKind } from "../model/tools.ts";
import { toggled, without } from "../model/util.ts";

// None of it is saved, and none of it changes a tool.
export interface ToolListView {
  readonly query: string;
  readonly expanded: ReadonlySet<string>;
  readonly collapsed: ReadonlySet<ToolKind>;
  readonly tabStop: CurrentRow;
  readonly changesOnly: boolean;
  readonly setQuery: (query: string) => void;
  readonly toggleTool: (name: string) => void;
  readonly toggleSection: (kind: ToolKind) => void;
  readonly openSection: (kind: ToolKind) => void;
  readonly setTabStop: (row: CurrentRow) => void;
  readonly setChangesOnly: (on: boolean) => void;
}

export function useToolList(pending: boolean): ToolListView {
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(() => new Set());
  const [collapsed, setCollapsed] = useState<ReadonlySet<ToolKind>>(foldedSections);
  const [tabStop, setTabStop] = useState(NO_CURRENT_ROW);
  const [changesOnly, setChangesOnly] = useState(false);
  // With nothing left staged, the changes-only view would show nothing, so it turns itself off.
  useEffect(() => {
    if (!pending) setChangesOnly(false);
  }, [pending]);
  return {
    query,
    expanded,
    collapsed,
    tabStop,
    changesOnly,
    setQuery,
    toggleTool: (name) => setExpanded((names) => toggled(names, name)),
    toggleSection: (kind) => setCollapsed((kinds) => toggled(kinds, kind)),
    openSection: (kind) => setCollapsed((kinds) => without(kinds, kind)),
    setTabStop,
    setChangesOnly,
  };
}
