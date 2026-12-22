import { cleanup, render, screen } from "@testing-library/preact";
import { expect, test } from "vitest";
import type { Permission, Permissions, ServerView } from "../api/types.ts";
import type { PermissionEditor } from "../hooks/permission_editor.ts";
import { NO_EDITS, type Edits } from "../model/permission_edits.ts";
import { readyServer } from "../testing/fake_api.ts";
import { ApplyBar } from "./apply_bar.tsx";
import { ConfigureCard } from "./configure_card.tsx";
import { NewToolsSetting } from "./new_tools_setting.tsx";
import { AbsentNote, DroppedNote } from "./permission_notes.tsx";

const absentTools = (...names: string[]): Permissions => ({
  new_tools: "enabled",
  tools: Object.fromEntries(names.map((name): [string, Permission] => [name, "disabled"])),
});
const linear = (saved: Partial<ServerView> = {}): ServerView =>
  readyServer("linear", [{ name: "a" }], { permissions: absentTools("old_tool"), ...saved });
const ignore = (): void => {};

function absent(props: { server?: ServerView; edits?: Edits; filter?: string } = {}): string {
  const { container } = render(
    <AbsentNote
      server={props.server ?? linear()}
      edits={props.edits ?? NO_EDITS}
      onRemove={ignore}
      filter={props.filter ?? ""}
    />,
  );
  return container.textContent ?? "";
}

test("the absent note names the tools the server stopped offering and says they stay disabled", () => {
  expect(absent({ server: linear({ permissions: absentTools("old_tool", "older_tool") }) })).toBe(
    "linear doesn't offer old_tool and older_tool right now. Your configuration still lists " +
      "them as disabled, so they'll stay disabled if linear adds them back.Remove from configuration",
  );
  expect([...document.querySelectorAll(".absent code")].map((c) => c.textContent)).toEqual(["old_tool", "older_tool"]);
});

test("the absent note words one name in the singular, and an allow-list's names as enabled", () => {
  expect(absent()).toContain("still lists it as disabled, so it'll stay disabled if linear adds it back.");
  expect(
    absent({ server: linear({ permissions: { new_tools: "disabled", tools: { old_tool: "enabled" } } }) }),
  ).toContain("still lists it as enabled, so it'll be enabled if linear adds it back.");
});

test("the absent note hides while the filter matches none of its names and when every name is offered", () => {
  expect(absent({ filter: "issue" })).toBe("");
  expect(absent({ filter: " OLD " })).not.toBe("");
  expect(absent({ server: linear({ permissions: absentTools("A") }) })).toBe("");
});

test("the absent note keeps a staged removal in view when new tools are switched too", () => {
  const edits = { ...NO_EDITS, removed: new Set(["old_tool"]), newTools: "disabled" as const };
  expect(absent({ edits })).toContain("will be removed");
});

test("the dropped note names the tools whose staged change went, politely", () => {
  const { container } = render(<DroppedNote dropped={[]} />);
  expect(container.textContent).toBe("");
  render(<DroppedNote dropped={["a", "b"]} />);
  expect(screen.getByRole("status").textContent).toBe("a, b are no longer offered, so their changes were dropped.");
});

test("the new-tools setting explains what each state means, and a staged switch shows the state it will have", () => {
  const about = (server: ServerView, edits: Edits = NO_EDITS): string => {
    const { container } = render(<NewToolsSetting server={server} edits={edits} onFlip={ignore} />);
    return container.querySelector(".new-tools-about")?.textContent ?? "";
  };
  const off = "Tools linear adds later stay disabled until you enable them here. Tools enabled now stay enabled.";
  expect(about(linear())).toBe(
    "MCP servers update their tools regularly. We recommend leaving this on so your agents get new tools.",
  );
  expect(about(linear({ permissions: { new_tools: "disabled", tools: { old_tool: "enabled" } } }))).toBe(off);
  expect(about(linear(), { ...NO_EDITS, newTools: "disabled" })).toBe(off);
});

function applyBar(edits: Edits): void {
  const editor: ApplyBarEditor = {
    edits,
    phase: { kind: "idle" },
    drift: null,
    apply: ignore,
    discard: ignore,
    review: ignore,
  };
  render(<ApplyBar server={linear()} editor={editor} list={{ changesOnly: false, setChangesOnly: ignore }} />);
}
type ApplyBarEditor = Pick<PermissionEditor, "edits" | "phase" | "drift" | "apply" | "discard" | "review">;

test("the changes toggle counts only the tool rows it can show, not a staged removal or mode switch", () => {
  applyBar({ ...NO_EDITS, enabled: new Map([["a", false]]), removed: new Set(["old_tool"]) });
  expect(screen.getByRole("status").textContent).toBe(
    "Disable 1 tool, remove 1 tool linear no longer offers from your configuration",
  );
  expect(screen.getByRole("button", { name: "Show 1 tool change" })).toBeTruthy();
  cleanup();
  applyBar({ ...NO_EDITS, removed: new Set(["old_tool"]), newTools: null });
  expect(screen.queryByRole("button", { name: /tool change/ })).toBeNull();
});

test("a server with no tools has nothing to review or count", () => {
  const { container } = render(
    <ConfigureCard server={readyServer("linear", [])} open={false} onReview={ignore} onExpand={ignore} />,
  );
  expect(container.textContent).toBe("Configure toolsOptionallinear offers no tools.");
});
