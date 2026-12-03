import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: ".",
  fullyParallel: true,
  forbidOnly: !!process.env["CI"],
  timeout: 30_000,
  reporter: process.env["CI"] ? [["list"], ["github"]] : "list",
  use: {
    ...(process.env["CI"] ? { channel: "chrome" } : {}), // GitHub's Ubuntu runners ship Chrome
    trace: "retain-on-failure",
  },
});
