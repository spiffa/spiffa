// The asset list's categories in headless Chromium against a seeded server of its own (ui-spec.md section 37): a group
// per category with "No category" last and parts under their asset, a closed group that stays closed across a live
// update, the category filter in the address and the tabs' counts, a category no row has, a list with no categories,
// and the filter on a phone.
//   node page/tests/categories.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// PLAYWRIGHT_CORE names playwright-core (else derive/'s pinned copy), SPIFFA_CHROMIUM the browser. Screenshots go to
// page/tests/out/, to be looked at against the spec.
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { CHROMIUM, notOk, ok, playwright, run, shot, startServer } from "./harness.mjs";

// this test's ports (8150-8152); nothing listens on port 1, cloudflared's metrics
const PORT = 8150;
const BASE = `http://127.0.0.1:${PORT}`;

let server;
let browser;
// the tools' caches of this server alone
const cache = mkdtempSync(join(tmpdir(), "spiffa-categories-cache-"));
try {
  server = await startServer("categories-smoke", { port: PORT, tunnelPort: 8151, metrics: 1, env: { SPIFFA_CACHE: cache } });
  const { bin, env, files, home, owner } = server;

  // a checkout whose agent publishes: char-06 with its part, lamp, rock with no category, and tree waiting for a verdict
  const work = join(home, "work");
  mkdirSync(work);
  const inWork = (cmd, ...args) => run(cmd, args, { cwd: work, env });
  inWork("git", "init", "-q", "-b", "main");
  // a 1×1 PNG
  const png = join(files, "one.png");
  writeFileSync(png, Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==", "base64"));
  const publish = (slug, ...args) => inWork(bin, "publish", slug, "--file", `image=${png}`, "--as", "claude-code", ...args);
  const seeds = [
    ["char-06", "Char 06", "characters/heroes"],
    ["char-06/head", "Char 06 head"],
    ["lamp", "Lamp", "environment/props"],
    ["rock", "Rock"],
    ["tree", "Tree", "environment/trees"],
  ];
  for (const [slug, name, category] of seeds) {
    publish(slug, "--kind", "image", "--name", name, ...(category ? ["--category", category] : []));
    if (slug !== "tree") await owner("POST", `/api/assets/${slug}/-/versions/1/verdict`, { value: "approved" });
  }

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));

  const panel = page.getByRole("tabpanel");
  // the shown tab's groups, as their triggers read: "characters / heroes 2"
  const groups = async () => (await panel.locator("button[aria-expanded]").allInnerTexts()).map((t) => t.replace(/\s+/g, " ").trim());
  const group = (label) => panel.locator("button[aria-expanded]", { hasText: label });
  const row = (name) => panel.locator("tbody tr", { has: page.getByRole("link", { name, exact: true }) });
  const tableOf = (label) => panel.locator(`table[aria-label="${label}"]`);
  const names = (table) => table.locator("tbody tr a").allTextContents();
  const tabCount = (name) => page.getByRole("tab", { name: new RegExp(`^${name}`) }).locator(".tabular-nums").textContent();
  const check = (cond, what) => {
    if (!cond) throw new Error(what);
  };

  // (1) All: a group per category, sorted, "No category" last, the part under its asset
  // the list of the checkout's project
  const LIST = `${BASE}/p/${await server.handle(work)}/`;
  await page.goto(`${LIST}?tab=all`);
  await row("Tree").waitFor();
  let shown = await groups();
  check(shown.join("|") === "characters / heroes 2|environment / props 1|environment / trees 1|No category 1", `the groups: ${shown}`);
  check((await names(tableOf("characters / heroes"))).join("|") === "Char 06|Char 06 head", "char-06's group");
  check((await row("Char 06 head").locator("td div").first().getAttribute("class")).split(" ").includes("ps-7"), "char-06/head is not indented");
  check((await names(tableOf("No category"))).join("|") === "Rock", "the No category group");
  await shot(page, "categories-1-groups");
  ok("All shows a group per category, sorted, No category last, char-06/head indented under char-06");

  // (2) a closed group stays closed when a live event reloads the list
  await group("environment / props").click();
  await page.waitForFunction(() => [...document.querySelectorAll("[role=tabpanel] button[aria-expanded=false]")].some((b) => b.textContent.includes("environment / props")));
  publish("rock", "--note", "moss");
  await page.waitForFunction(() => [...document.querySelectorAll("[role=tabpanel] tbody tr")].some((r) => r.textContent.includes("Rock") && r.textContent.includes("v2")));
  check((await group("environment / props").getAttribute("aria-expanded")) === "false", "environment / props opened again on the live update");
  check((await group("environment / trees").getAttribute("aria-expanded")) === "true", "environment / trees closed");
  await shot(page, "categories-2-closed");
  ok("a closed group stays closed while a new version of rock comes in live");

  // (3) the filter: ?category=, the tabs' counts after it, Waiting for you kept to it
  await page.getByRole("button", { name: /All categories/ }).click();
  check((await page.getByRole("option").allInnerTexts()).map((t) => t.trim()).join("|") === "All categories|characters|heroes|environment|props|trees", "the options");
  await page.getByRole("option", { name: "environment", exact: true }).click();
  await page.waitForFunction(() => new URL(location.href).searchParams.get("category") === "environment");
  await page.waitForFunction(() => document.querySelectorAll("[role=tabpanel] button[aria-expanded]").length === 2);
  check((await tabCount("All")) === "2", `the All count ${await tabCount("All")}`);
  shown = await groups();
  check(shown.join("|") === "environment / props 1|environment / trees 1", `the groups in environment: ${shown}`);
  await page.getByRole("tab", { name: /^Waiting for you/ }).click();
  await page.waitForFunction(() => document.querySelectorAll("[role=tabpanel] button[aria-expanded]").length === 1);
  shown = await groups();
  check(shown.join("|") === "environment / trees 1", `Waiting for you in environment: ${shown}`);
  check((await names(tableOf("environment / trees"))).join("|") === "Tree", "Waiting for you's tree");
  check((await tabCount("Waiting for you")) === "1", `the Waiting for you count ${await tabCount("Waiting for you")}`);
  await shot(page, "categories-3-filter");
  ok("choosing environment keeps ?category=environment, counts 2 in All, and Waiting for you shows environment / trees only");

  // (4) a category no row has stays chosen, with its empty state
  await page.goto(`${LIST}?tab=all&category=gone`);
  await page.getByRole("heading", { name: "No assets in gone" }).waitFor();
  await page.getByText("Try another category.").waitFor();
  check((await tabCount("All")) === "0", "the All count in gone");
  check(await page.getByRole("button", { name: /^gone/ }).isVisible(), "the filter does not show gone");
  await shot(page, "categories-4-gone");
  ok("?category=gone shows No assets in gone, the filter still on gone");

  // (5) with no category on any row: no filter, no groups, the one table
  for (const slug of ["char-06", "lamp", "tree"]) await owner("PUT", `/api/assets/${slug}/-/category`, { category: "" });
  await page.goto(`${LIST}?tab=all`);
  await row("Tree").waitFor();
  check((await panel.locator("button[aria-expanded]").count()) === 0, "groups with no categories");
  check((await page.getByRole("button", { name: /All categories/ }).count()) === 0, "the filter with no categories");
  check((await panel.locator("table").count()) === 1, "more than one table");
  check((await names(panel.locator("table"))).join("|") === "Rock|Tree|Lamp|Char 06|Char 06 head", `the table: ${await names(panel.locator("table"))}`);
  await shot(page, "categories-5-none");
  ok("with no categories the list shows no filter and no groups, the one table as before");

  // (6) on a phone the filter takes the whole width under the search
  await owner("PUT", "/api/assets/lamp/-/category", { category: "environment/props" });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`${LIST}?tab=all`);
  const filter = page.getByRole("button", { name: /All categories/ });
  await filter.waitFor();
  const search = await page.getByRole("searchbox", { name: "Search assets" }).boundingBox();
  const box = await filter.boundingBox();
  const main = await page.locator("main").boundingBox();
  check(box.width > main.width - 64, `the filter is ${box.width} px wide in ${main.width}`);
  check(box.y >= search.y + search.height, "the filter is not under the search");
  await shot(page, "categories-6-phone");
  ok("at 390 px the filter takes the whole width under the search");

  check(problems.length === 0, `the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode);
  rmSync(cache, { recursive: true, force: true });
}
