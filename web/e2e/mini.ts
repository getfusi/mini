import { execFileSync } from "node:child_process";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { setTimeout as sleep } from "node:timers/promises";

export interface Mini {
  readonly serverFile: string;
  launcherLink(): Promise<string>;
  signedInLink(): Promise<string>;
  stop(): void;
}

export const SERVER = "notes";

interface Fixture {
  readonly result: unknown;
  readonly annotations?: Readonly<Record<string, boolean>>;
}

const FIXTURES: Readonly<Record<string, Fixture>> = {
  list_notes: { result: { notes: ["Buy milk"] } },
  delete_note: { result: { deleted: true } },
  count_notes: { result: { count: 1 }, annotations: { readOnlyHint: true } },
  clear_notes: { result: { cleared: 1 }, annotations: { destructiveHint: true } },
};

// Calls take as long as a real server's, so the page paints while one runs.
const SLOW_CALLS = { tool: "*", method: "tools/call", type: "delay", delay_ms: 300 };

interface Dirs {
  readonly root: string;
  readonly home: string;
  readonly config: string;
  readonly opened: string;
}

export function startMini(): Mini {
  const dirs = writeSetup(mkdtempSync("/tmp/mini-e2e-")); // macOS's temp dir is too long a path for mini's socket
  const mini = (...args: string[]): string =>
    execFileSync(binary("MINI_BIN"), ["--config", dirs.config, ...args], {
      env: { ...process.env, HOME: dirs.home },
      encoding: "utf8",
    });
  const launcherLink = async (): Promise<string> => {
    mini("config", SERVER);
    return await waitForFirstLine(dirs.opened);
  };
  return {
    serverFile: join(dirs.config, "servers", `${SERVER}.yaml`),
    launcherLink,
    signedInLink: async () => `${launcherContinueLink(await launcherLink())}&login=1`,
    stop: () => {
      try {
        mini("daemon", "stop");
      } finally {
        rmSync(dirs.root, { recursive: true, force: true });
      }
    },
  };
}

function launcherContinueLink(launcher: string): string {
  const href = /<a href="([^"]+)">/.exec(readFileSync(fileURLToPath(launcher), "utf8"))?.[1];
  if (!href) throw new Error(`the launcher ${launcher} has no Continue link`);
  return href.replaceAll("&amp;", "&");
}

function writeSetup(root: string): Dirs {
  const dirs = { root, home: join(root, "home"), config: join(root, "config"), opened: join(root, "opened") };
  const fixtures = join(root, "fixtures");
  for (const dir of [dirs.home, join(dirs.config, "servers"), fixtures]) mkdirSync(dir, { recursive: true });
  for (const [tool, { result, annotations }] of Object.entries(FIXTURES)) {
    writeFileSync(join(fixtures, `${tool}.json`), JSON.stringify(result));
    if (annotations) writeFileSync(join(fixtures, `${tool}.schema.json`), JSON.stringify({ annotations }));
  }
  const browser = writeRecordingBrowser(root, dirs.opened);
  writeFileSync(join(dirs.config, "config.yaml"), `browser_command: ${yamlString(browser)}\n`);
  writeFileSync(
    join(dirs.config, "servers", `${SERVER}.yaml`),
    `command: ${yamlString(binary("FAKEMCP_BIN"))}\nargs:\n  - --fixtures\n  - ${yamlString(fixtures)}\n` +
      `  - --initial-fault\n  - ${yamlString(JSON.stringify(SLOW_CALLS))}\n`,
  );
  return dirs;
}

function writeRecordingBrowser(root: string, opened: string): string {
  const browser = join(root, "browser");
  writeFileSync(browser, `#!/bin/sh\nprintf '%s\\n' "$1" >> '${opened}'\n`);
  chmodSync(browser, 0o755);
  return browser;
}

const yamlString = (s: string): string => `'${s.replaceAll("'", "''")}'`;

function binary(name: string): string {
  const path = process.env[name];
  if (!path) throw new Error(`${name} isn't set; run scripts/e2e.sh`);
  return path;
}

// mini exits without waiting for the browser command.
async function waitForFirstLine(path: string): Promise<string> {
  for (let tries = 0; tries < 100; tries++) {
    try {
      const line = readFileSync(path, "utf8").split("\n")[0];
      if (line) return line;
    } catch {}
    await sleep(50);
  }
  throw new Error(`mini config didn't run the browser command within 5s (no ${path})`);
}
