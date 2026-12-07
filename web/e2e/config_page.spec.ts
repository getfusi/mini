import { readFileSync } from "node:fs";
import { expect, test as base, type Page } from "@playwright/test";
import { SERVER, startMini, type Mini } from "./mini.ts";

const test = base.extend<{ mini: Mini; problems: string[] }>({
  // oxlint-disable-next-line no-empty-pattern -- Playwright reads a fixture's dependencies from this destructuring
  mini: async ({}, use) => {
    const mini = startMini();
    await use(mini);
    mini.stop();
  },
  problems: [
    async ({ page, mini: _mini }, use) => {
      const problems = await watchForProblems(page);
      await use(problems);
      expect(problems, "the page reported problems").toEqual([]); // check before mini stops, or the page's polling fails
    },
    { auto: true },
  ],
});

async function watchForProblems(page: Page): Promise<string[]> {
  const problems: string[] = [];
  await page.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", (e) => {
      console.error(`CSP blocked ${e.blockedURI} (${e.violatedDirective})`);
    });
  });
  page.on("console", (m) => {
    if (m.type() === "error") problems.push(`console: ${m.text()}`);
  });
  page.on("pageerror", (e) => problems.push(`page error: ${e.message}`));
  page.on("requestfailed", (r) => problems.push(`${r.method()} ${r.url()} failed: ${r.failure()?.errorText}`));
  page.on("response", (r) => {
    if (r.status() >= 400) problems.push(`${r.request().method()} ${r.url()}: HTTP ${r.status()}`);
  });
  return problems;
}

async function openConfigPage(page: Page, mini: Mini): Promise<void> {
  await page.goto(await mini.launcherLink());
  await expect(page.getByRole("heading", { level: 1, name: SERVER })).toBeVisible();
  await page.getByRole("button", { name: /^Not labelled/ }).click();
}

test("disabling a tool and applying writes it to the server's file", async ({ page, mini }) => {
  await openConfigPage(page, mini);

  await page.getByRole("switch", { name: "Enable delete_note" }).click();
  await page.getByRole("button", { name: `Apply changes to ${SERVER}` }).click();

  await expect(page.getByRole("status")).toHaveText("Saved. Agents see the change now.");
  expect(readFileSync(mini.serverFile, "utf8")).toMatch(/^permissions:\n\s+hidden:\n\s+- delete_note\n/m);
  await expect(page.getByRole("switch", { name: "Enable delete_note" })).not.toBeChecked();
});

test("Try it runs a tool through mini and shows its result", async ({ page, mini }) => {
  await openConfigPage(page, mini);

  await page.getByRole("button", { name: "list_notes" }).click();
  await page.getByText("Try it").click();
  await page.getByRole("button", { name: "Run list_notes" }).click();
  await page.getByRole("button", { name: "Run it" }).click();

  await expect(page.getByRole("heading", { name: "What an agent gets" })).toBeVisible();
  await expect(page.getByText("Buy milk").filter({ visible: true })).toBeVisible();
});

declare global {
  interface Window {
    scrollMoves?: number[];
  }
}

// A phone's window, where a few open sections make the page scroll.
async function openOnPhone(page: Page, { mini, sections }: { mini: Mini; sections: string[] }): Promise<void> {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(await mini.launcherLink());
  await expect(page.getByRole("heading", { level: 1, name: SERVER })).toBeVisible();
  for (const section of sections) await page.getByRole("button", { name: new RegExp(`^${section}`) }).click();
}

// Scrolls the page and records every position it moves to from there, even for an instant.
async function scrollAndWatch(page: Page, to: number | "end"): Promise<() => Promise<number[]>> {
  const at = await page.evaluate((y) => {
    window.scrollTo(0, y === "end" ? document.documentElement.scrollHeight : y);
    return window.scrollY;
  }, to);
  if (to === "end") expect(at, "the page is too short to scroll").toBeGreaterThan(0);
  else expect(at, "the page is too short to scroll there").toBe(to);
  await page.evaluate((y) => {
    const moves: number[] = [];
    window.scrollMoves = moves;
    addEventListener("scroll", () => window.scrollY !== y && moves.push(window.scrollY));
  }, at);
  // Scroll events fire with the next frame, so a jump the last render caused shows up two frames on.
  return () =>
    page.evaluate(async () => {
      for (let i = 0; i < 2; i++) await new Promise(requestAnimationFrame);
      return window.scrollMoves ?? [];
    });
}

test("confirming a destructive run at the end of the page keeps the page where it was", async ({ page, mini }) => {
  await openOnPhone(page, { mini, sections: ["Destructive"] });
  await page.getByRole("button", { name: "clear_notes" }).click();
  await page.getByText("Try it").click();
  await page.getByRole("button", { name: "Run clear_notes" }).click();
  const scrollMoves = await scrollAndWatch(page, "end");

  await expect(page.getByRole("button", { name: "Run it" })).toBeInViewport();
  await page.getByRole("button", { name: "Run it" }).click();

  await expect(page.getByRole("heading", { name: "What an agent gets" })).toBeVisible();
  expect(await scrollMoves(), "the page scrolled away from its end").toEqual([]);
});

test("running a read-only tool again at the end of the page keeps the page where it was", async ({ page, mini }) => {
  await openOnPhone(page, { mini, sections: ["Read only"] });
  await page.getByRole("button", { name: "count_notes" }).click();
  await page.getByText("Try it").click();
  await page.getByRole("button", { name: "Run count_notes" }).click();
  await expect(page.getByRole("heading", { name: "What an agent gets" })).toBeVisible();
  const scrollMoves = await scrollAndWatch(page, "end");

  await expect(page.getByRole("button", { name: "Run count_notes" })).toBeInViewport();
  await page.getByRole("button", { name: "Run count_notes" }).click();

  await expect(page.getByRole("button", { name: "Running…" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Run count_notes" })).toBeVisible();
  expect(await scrollMoves(), "the page scrolled away from its end").toEqual([]);
});

test("switching Try it between form and JSON at the end of the page keeps the page and focus there", async ({
  page,
  mini,
}) => {
  await openOnPhone(page, { mini, sections: ["Read only", "Not labelled"] });
  await page.getByRole("button", { name: "delete_note" }).click();
  await page.getByText("Try it").click();
  const scrollMoves = await scrollAndWatch(page, "end");

  await page.getByRole("button", { name: "Edit as JSON" }).click();
  await expect(page.getByRole("button", { name: "Edit as a form" })).toBeFocused();
  await page.getByRole("button", { name: "Edit as a form" }).click();

  await expect(page.getByRole("button", { name: "Edit as JSON" })).toBeFocused();
  expect(await scrollMoves(), "the page scrolled away from its end").toEqual([]);
});

test("Apply from the keyboard partway down the page keeps the page where it was", async ({ page, mini }) => {
  await openOnPhone(page, { mini, sections: ["Read only", "Destructive", "Not labelled"] });
  await page.getByRole("button", { name: "delete_note" }).click();
  await page.getByRole("switch", { name: "Enable delete_note" }).click();
  const scrollMoves = await scrollAndWatch(page, 300);

  await page
    .getByRole("button", { name: `Apply changes to ${SERVER}` })
    .evaluate((b) => b.focus({ preventScroll: true }));
  await page.keyboard.press("Enter");

  await expect(page.getByRole("status")).toHaveText("Saved. Agents see the change now.");
  expect(await scrollMoves(), "the page scrolled away").toEqual([]);
});

test("after a sign-in the page greets the server and loads the fusi credit's logo", async ({ page, mini }) => {
  await page.goto(await mini.signedInLink());

  await expect(page.getByText(`${SERVER} is now connected to mini.`)).toBeVisible();
  const logo = page.getByRole("link", { name: "mini is by fusi" }).locator("img");
  await expect.poll(() => logo.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
});
