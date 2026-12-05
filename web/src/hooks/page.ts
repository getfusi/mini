import type { RefObject } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { touch, touchThrottle } from "../api/client.ts";
import { keepNameFitted } from "../../../internal/webtheme/fit_name.js";

export function useLeaveWarning(pending: boolean): void {
  useEffect(() => {
    if (!pending) return undefined;
    const warn = (e: Event): void => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [pending]);
}

export function useReviewing(name: string): readonly [boolean, () => void] {
  const key = `mini-reviewing-${name}`;
  const [reviewing, setReviewing] = useState(() => sessionStorage.getItem(key) === "1");
  const review = (): void => {
    // Review opens the tool list for good: a reload in the same tab keeps it open.
    sessionStorage.setItem(key, "1");
    setReviewing(true);
  };
  return [reviewing, review];
}

export type ToolsFade = false | "card" | "contents";

export interface ToolsAfterGreeting {
  readonly shown: boolean;
  readonly loading: boolean;
  /** The tools fade in after a sign-in: the whole card, or only what it holds when it replaces the loading card. */
  readonly fade: ToolsFade;
  readonly onGreetingPlayed: () => void;
}

// The greeting animates only when motion is welcome.
export function useToolsAfterGreeting({ greeted, ready }: { greeted: boolean; ready: boolean }): ToolsAfterGreeting {
  const [played, setPlayed] = useState(() => !matchMedia("(prefers-reduced-motion: no-preference)").matches);
  const [loadingShown, setLoadingShown] = useState(false);
  const shown = !greeted || played;
  const loading = greeted && shown && !ready;
  if (loading && !loadingShown) setLoadingShown(true);
  const fade = greeted && (loading || loadingShown ? "contents" : "card");
  return { shown, loading, fade, onGreetingPlayed: () => setPlayed(true) };
}

export function useFittedName(state: string | undefined, signedIn: boolean): void {
  useEffect(() => {
    const heading = document.getElementById("sign-in-heading");
    return heading ? keepNameFitted(heading) : undefined;
  }, [state, signedIn]);
}

interface FocusNote {
  target: Element;
  home: string | undefined;
}

// Chrome fires no blur when it removes the focused element, so the page remembers what had focus and,
// once that element is gone, moves focus to where its container points, else to the list's Tab stop.
export function useFocusRecovery(section: RefObject<HTMLElement | null>): (e: FocusEvent) => void {
  const lastRef = useRef<FocusNote | null>(null);
  useEffect(() => {
    const lost = lastRef.current;
    if (!lost || lost.target.isConnected || document.activeElement !== document.body) return;
    const home = lost.home === undefined ? null : document.getElementById(lost.home);
    const find = (selector: string): HTMLElement | null | undefined => section.current?.querySelector(selector);
    (home ?? find('.tool-row[tabindex="0"]') ?? find(".tool-count"))?.focus();
  });
  return (e) => {
    if (!(e.target instanceof HTMLElement)) return;
    const container = e.target.closest<HTMLElement>("[data-refocus]");
    lastRef.current = { target: e.target, home: container?.dataset["refocus"] };
  };
}

export function useSlashToFilter(): void {
  useEffect(() => {
    document.addEventListener("keydown", focusFilterOnSlash);
    return () => document.removeEventListener("keydown", focusFilterOnSlash);
  }, []);
}

function focusFilterOnSlash(e: KeyboardEvent): void {
  if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
  if (e.target instanceof Element && e.target.closest("input, textarea, select, [contenteditable]")) return;
  e.preventDefault();
  const filter = document.querySelector<HTMLElement>(".tool-filter");
  if (filter) {
    filter.focus();
    return;
  }
  // Focus before click, so focus recovery sees the button vanish and moves to the filter.
  const review = document.querySelector<HTMLElement>("[data-review]");
  review?.focus();
  review?.click();
}

export function useTouchOnInteraction(): void {
  useEffect(() => {
    // A failed touch needs no handling here: the next poll or Apply reports an ended session.
    const send = touchThrottle(() => touch().catch(() => {}));
    document.addEventListener("pointerdown", send);
    document.addEventListener("keydown", send);
    return () => {
      document.removeEventListener("pointerdown", send);
      document.removeEventListener("keydown", send);
    };
  }, []);
}
