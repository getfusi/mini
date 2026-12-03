// Checks the built site's layout in a real browser, in light and dark:
// - the home page hero shows what each viewport must show above the fold;
// - on phones, no page scrolls sideways, sticks out past the right edge outside its own scroll box,
//   or has an image wider than its container;
// - on phones the docs open with the page's heading near the top, under a one-row page menu.
// Usage: node site/fold/check.mjs SITE_DIR
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { readdirSync, readFileSync, statSync } from "node:fs";
import path from "node:path";

// The repo pins one Playwright, in web/package.json, so this resolves it from there (npm ci --prefix web).
const { chromium } = createRequire(new URL("../../web/package.json", import.meta.url))("@playwright/test");

const HERO = {
  eyebrow: ".hero .eyebrow",
  headline: ".hero h1",
  lead: ".hero .sub",
  "install command": ".hero-command code",
  "Copy button": ".hero-command .copy",
  "other ways to install": ".hero .platforms a",
  diagram: ".hero-flow img",
};
const INSTALL = ["install command", "Copy button", "other ways to install"];
const HERO_VIEWPORTS = [
  { size: [1440, 900], aboveFold: Object.keys(HERO) },
  { size: [1280, 800], aboveFold: Object.keys(HERO) },
  { size: [1536, 864], aboveFold: Object.keys(HERO) },
  { size: [768, 1024], aboveFold: INSTALL },
  { size: [390, 844], aboveFold: INSTALL, hidden: ["diagram"] },
];
const PHONES = [[360, 740], [390, 844]];
const DOCS_HEADING_BY = 300;
const TAP_TARGET = 44;

const site = process.argv[2];
if (!site) throw new Error("usage: node site/fold/check.mjs SITE_DIR");
const pages = readdirSync(site, { recursive: true }).filter(f => f.endsWith(".html")).sort();

// The docs link their styles and images from the site root, so the pages are served over HTTP, as on the real site.
const TYPES = { ".html": "text/html", ".css": "text/css", ".svg": "image/svg+xml", ".webp": "image/webp", ".png": "image/png", ".ico": "image/x-icon", ".woff2": "font/woff2", ".json": "application/json" };
const server = createServer((req, res) => {
  let file = path.join(site, decodeURIComponent(new URL(req.url, "http://x").pathname));
  try {
    if (statSync(file).isDirectory()) file = path.join(file, "index.html");
    res.writeHead(200, { "content-type": TYPES[path.extname(file)] || "application/octet-stream" }).end(readFileSync(file));
  } catch {
    res.writeHead(404).end();
  }
});
await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
const url = file => `http://127.0.0.1:${server.address().port}/${file.split(path.sep).join("/")}`;

async function open(browser, file, [width, height], scheme) {
  const tab = await browser.newPage({ viewport: { width, height }, colorScheme: scheme });
  await tab.goto(url(file));
  await tab.evaluate(async () => {
    await document.fonts.ready;
    await Promise.all([...document.images].map(img => img.decode().catch(() => {})));
  });
  return tab;
}

async function heroProblems(tab, { size: [width, height], aboveFold, hidden = [] }) {
  const found = [];
  for (const name of aboveFold) {
    const box = await tab.locator(HERO[name]).boundingBox();
    if (!box) found.push(`${name} (${HERO[name]}) isn't shown`);
    else if (box.y + box.height > height) found.push(`${name} ends at ${Math.ceil(box.y + box.height)}px, below the ${height}px fold`);
    else if (box.x + box.width > width) found.push(`${name} ends at ${Math.ceil(box.x + box.width)}px, past the ${width}px edge`);
  }
  for (const name of hidden) {
    if (await tab.locator(HERO[name]).isVisible()) found.push(`${name} shows, but should be hidden`);
  }
  return found;
}

// An element may run past the edge only inside an ancestor that scrolls or clips it, like a pre.
function overflowProblems() {
  const width = document.documentElement.clientWidth;
  const found = [];
  if (document.documentElement.scrollWidth > width) found.push(`the page is ${document.documentElement.scrollWidth}px wide, so it scrolls sideways`);
  const clips = el => ["auto", "scroll", "hidden", "clip"].includes(getComputedStyle(el).overflowX);
  const insideScrollBox = el => { for (let a = el.parentElement; a && a !== document.body; a = a.parentElement) if (clips(a)) return true; return false; };
  const name = el => el.tagName.toLowerCase() + (el.className && typeof el.className === "string" ? "." + el.className.trim().split(/\s+/).join(".") : "") + ` "${(el.textContent || el.getAttribute("src") || "").trim().slice(0, 40)}"`;
  for (const el of document.body.querySelectorAll("*")) {
    const box = el.getBoundingClientRect();
    if (!box.width || box.right <= width + 0.5 || insideScrollBox(el)) continue;
    found.push(`${name(el)} ends at ${Math.ceil(box.right)}px, past the ${width}px edge`);
  }
  const block = el => { let a = el.parentElement; while (a && ["inline", "contents"].includes(getComputedStyle(a).display)) a = a.parentElement; return a; };
  for (const img of document.images) {
    if (!img.getBoundingClientRect().width) continue;
    const room = block(img).clientWidth;
    if (img.getBoundingClientRect().width > room + 0.5) found.push(`image ${img.getAttribute("src").slice(0, 40)} is ${Math.ceil(img.getBoundingClientRect().width)}px wide in a ${room}px container`);
  }
  return found;
}

async function docsProblems(tab, [width]) {
  const found = [];
  const h1 = await tab.locator(".prose h1").boundingBox();
  if (!h1 || h1.y > DOCS_HEADING_BY) found.push(`the page heading starts at ${h1 ? Math.round(h1.y) : "nowhere"}, not within the first ${DOCS_HEADING_BY}px`);
  if (await tab.locator(".docs-nav").isVisible()) found.push("the sidebar shows on a phone");
  if (!(await tab.locator(".docs-menu summary").count())) return [...found, "there's no page menu"];
  const summary = await tab.locator(".docs-menu summary").boundingBox();
  if (!summary || summary.height < TAP_TARGET) found.push(`the page menu is ${summary ? Math.round(summary.height) : 0}px tall, under ${TAP_TARGET}px`);
  await tab.locator(".docs-menu summary").click();
  for (const link of await tab.locator(".docs-menu a").all()) {
    const box = await link.boundingBox();
    if (!box || box.height < TAP_TARGET) found.push(`menu link "${await link.textContent()}" is ${box ? Math.round(box.height) : 0}px tall, under ${TAP_TARGET}px`);
    else if (box.x + box.width > width) found.push(`menu link "${await link.textContent()}" runs past the edge`);
  }
  if ((await tab.locator('.docs-menu a[aria-current="page"]').count()) !== 1) found.push("the open menu doesn't mark exactly one current page");
  return found;
}

async function desktopDocsProblems(tab) {
  const found = [];
  if (!(await tab.locator(".docs-nav").isVisible())) found.push("the sidebar is hidden on desktop");
  if (await tab.locator(".docs-menu").isVisible()) found.push("the phone page menu shows on desktop");
  return found;
}

const isDocs = file => file.split(path.sep)[0] === "docs";

const browser = await chromium.launch(process.env.CI ? { channel: "chrome" } : {}); // GitHub's Ubuntu runners ship Chrome.
const failures = [];
const record = (where, problems) => problems.forEach(p => failures.push(`${where}: ${p}`));
for (const scheme of ["light", "dark"]) {
  for (const viewport of HERO_VIEWPORTS) {
    const tab = await open(browser, "index.html", viewport.size, scheme);
    record(`index.html ${viewport.size.join("x")} ${scheme}`, [...await heroProblems(tab, viewport), ...await tab.evaluate(overflowProblems)]);
    await tab.close();
  }
  for (const file of pages) {
    for (const size of PHONES) {
      const tab = await open(browser, file, size, scheme);
      const problems = await tab.evaluate(overflowProblems);
      if (isDocs(file)) problems.push(...await docsProblems(tab, size));
      record(`${file} ${size.join("x")} ${scheme}`, problems);
      await tab.close();
    }
    if (isDocs(file)) {
      const tab = await open(browser, file, [1440, 900], scheme);
      record(`${file} 1440x900 ${scheme}`, await desktopDocsProblems(tab));
      await tab.close();
    }
  }
}
await browser.close();
server.close();

if (failures.length) {
  console.error(failures.join("\n"));
  process.exit(1);
}
console.log(`layout checks pass on ${pages.length} pages in light and dark`);
