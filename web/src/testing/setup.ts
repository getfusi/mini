import "preact/debug";
import { format } from "node:util";
import { cleanup } from "@testing-library/preact";
import { afterEach, beforeEach, vi, type MockInstance } from "vitest";

// happy-dom has no font loading; every browser the page supports does.
if (!("fonts" in document)) Object.defineProperty(document, "fonts", { value: { ready: Promise.resolve() } });

// preact/debug reports misuse only through console.error.
let consoleErrors: MockInstance<typeof console.error>;
beforeEach(() => {
  consoleErrors = vi.spyOn(console, "error");
});
afterEach(() => {
  cleanup();
  sessionStorage.clear();
  history.replaceState(null, "", "/");
  if (consoleErrors.mock.calls.length > 0) {
    throw new Error(
      `console.error was called: ${consoleErrors.mock.calls.map((c: unknown[]) => format(...c)).join("\n")}`,
    );
  }
});
