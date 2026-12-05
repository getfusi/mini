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

test("after a sign-in the page greets the server and loads the fusi credit's logo", async ({ page, mini }) => {
  await page.goto(await mini.signedInLink());

  await expect(page.getByText(`${SERVER} is now connected to mini.`)).toBeVisible();
  const logo = page.getByRole("link", { name: "mini is by fusi" }).locator("img");
  await expect.poll(() => logo.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
});
