import type { RefObject } from "preact";
import { useCallback, useEffect, useRef, useState } from "preact/hooks";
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

export type ToolsFade = "none" | "card" | "contents";

export interface ToolsAfterGreeting {
  readonly shown: boolean;
  readonly loading: boolean;
  readonly fade: ToolsFade;
  readonly onGreetingPlayed: () => void;
}

export function useToolsAfterGreeting({ greeted, ready }: { greeted: boolean; ready: boolean }): ToolsAfterGreeting {
  const [played, setPlayed] = useState(() => !greetingAnimates());
  const onGreetingPlayed = useCallback(() => setPlayed(true), []);
  const shown = !greeted || played;
  const loading = greeted && shown && !ready;
  const fade = useFirstRevealFade({ revealing: greeted && shown, loading });
  return { shown, loading, fade, onGreetingPlayed };
}

function greetingAnimates(): boolean {
  return matchMedia("(prefers-reduced-motion: no-preference)").matches;
}

// Outlasts the 0.3s fade-in in style.css, so dropping its class changes nothing on screen.
const FADE_MS = 400;

function useFirstRevealFade({ revealing, loading }: { revealing: boolean; loading: boolean }): ToolsFade {
  const [loadingShown, setLoadingShown] = useState(false);
  const [done, setDone] = useState(false);
  if (loading && !loadingShown) setLoadingShown(true);
  const revealed = revealing && !loading;
  useEffect(() => {
    if (!revealed) return undefined;
    const timer = setTimeout(() => setDone(true), FADE_MS);
    return () => clearTimeout(timer);
  }, [revealed]);
  if (!revealing || done) return "none";
  return loading || loadingShown ? "contents" : "card";
}

// Outlasts the greeting's last animation, the rule's, which ends 1.7s in (theme.css).
const GREETING_FALLBACK_MS = 2000;

export function useGreetingEndFallbacks(rule: RefObject<HTMLElement | null>, onPlayed: () => void): void {
  useEffect(() => {
    const el = rule.current;
    if (!el) return undefined;
    const timer = setTimeout(onPlayed, GREETING_FALLBACK_MS);
    el.addEventListener("animationcancel", onPlayed);
    return () => {
      clearTimeout(timer);
      el.removeEventListener("animationcancel", onPlayed);
    };
  }, [rule, onPlayed]);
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
    // Losing the focused element is no reason to move the page, even when focus lands off screen.
    (home ?? find('.tool-row[tabindex="0"]') ?? find(".tool-count"))?.focus({ preventScroll: true });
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
