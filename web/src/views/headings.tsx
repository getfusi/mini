import { createContext, type ComponentChildren } from "preact";
import { useContext } from "preact/hooks";

const TAGS = ["h1", "h2", "h3", "h4", "h5", "h6"] as const;

// Section headings sit under the page's h1 unless HeadingsAt says otherwise.
const HeadingLevel = createContext(2);

export function Heading({
  class: className,
  children,
}: {
  readonly class?: string;
  readonly children: ComponentChildren;
}) {
  const Tag = TAGS[useContext(HeadingLevel) - 1] ?? "h6";
  return <Tag class={className}>{children}</Tag>;
}

export function HeadingsAt({ level, children }: { readonly level: number; readonly children: ComponentChildren }) {
  return <HeadingLevel.Provider value={level}>{children}</HeadingLevel.Provider>;
}

export function Subheadings({ children }: { readonly children: ComponentChildren }) {
  return <HeadingsAt level={useContext(HeadingLevel) + 1}>{children}</HeadingsAt>;
}
