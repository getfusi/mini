import type { JSX } from "preact";
import type { ToolKind } from "../model/tools.ts";

const MARKS: Record<ToolKind, JSX.Element> = {
  read: (
    <>
      <circle cx="10.5" cy="10.5" r="6" />
      <path d="M15 15l4.5 4.5" />
    </>
  ),
  write: (
    <>
      <path d="M4.5 19.5h4l11-11-4-4-11 11z" />
      <path d="M13.5 6.5l4 4" />
    </>
  ),
  destructive: <path d="M4 7h16M10 7V4h4v3M6.5 7l1 13h9l1-13" />,
  unlabelled: (
    <>
      <path d="M8.5 8.7a3.5 3.5 0 1 1 4.9 3.2c-.9.4-1.4 1.1-1.4 2v.6" />
      <path d="M12 18.7v.1" />
    </>
  ),
};

export function SectionMark({ kind }: { readonly kind: ToolKind }) {
  return (
    <span class={`cap-mark section-mark section-mark-${kind}`} aria-hidden="true">
      <svg
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="2.2"
        stroke-linecap="round"
        stroke-linejoin="round"
      >
        {MARKS[kind]}
      </svg>
    </span>
  );
}
