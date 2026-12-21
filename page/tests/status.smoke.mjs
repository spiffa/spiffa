// The asset list's status filter in headless Chromium against a seeded server of its own (ui-spec.md section 38): the
// options, each status keeping exactly the rows whose chip says it, in every tab with the tabs' counts, together with
// the category filter and the search, ?status= in the address, a drafts-only asset under All statuses alone, Archived
// as the one way to the archived assets with Bring back, the empty states, and the filters on a phone. Screenshots in
// light and dark.
//   node page/tests/status.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// PLAYWRIGHT_CORE names playwright-core (else derive/'s pinned copy), SPIFFA_CHROMIUM the browser. Screenshots go to
// page/tests/out/, to be looked at against the spec.
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { CHROMIUM, notOk, ok, playwright, run, shot, startServer } from "./harness.mjs";

// this test's ports (8156-8157); nothing listens on port 1, cloudflared's metrics
const PORT = 8156;
const BASE = `http://127.0.0.1:${PORT}`;

let server;
let browser;
// the tools' caches of this server alone
const cache = mkdtempSync(join(tmpdir(), "spiffa-status-cache-"));
try {
  server = await startServer("status-smoke", { port: PORT, tunnelPort: 8157, metrics: 1, env: { SPIFFA_CACHE: cache } });
  const { bin, env, files, home, owner } = server;

  const work = join(home, "work");
  mkdirSync(work);
  const inWork = (cmd, ...args) => run(cmd, args, { cwd: work, env });
  inWork("git", "init", "-q", "-b", "main");
  // a 1×1 PNG
  const png = join(files, "one.png");
  writeFileSync(png, Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==", "base64"));
  const publish = (slug, ...args) => inWork(bin, "publish", slug, "--file", `image=${png}`, "--as", "claude-code", ...args);
  // [slug, name, category, the owner's verdict on v1 (none: in review), a draft only]
  const seeds = [
    ["lamp", "Lamp", "environment/props", "approved"],
    ["tree", "Tree", "environment/trees"],
    ["rock", "Rock", "environment/props", "changes_requested"],
    ["sign", "Sign", "", "declined"],
    ["sketch", "Sketch", "", null, true],
    ["crate", "Crate", "environment/props", "approved"],
  ];
  for (const [slug, name, category, verdict, draft] of seeds) {
    publish(slug, "--kind", "image", "--name", name, ...(category ? ["--category", category] : []), ...(draft ? ["--draft"] : []));
    if (verdict) await owner("POST", `/api/assets/${slug}/-/versions/1/verdict`, { value: verdict });
  }
  // lamp's v1 is approved, its newer v2 not judged yet: its chip, and so the filter, says In review
  publish("lamp", "--note", "brighter");
  await owner("POST", "/api/assets/crate/-/archive", {});

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: "light" });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));

  const panel = page.getByRole("tabpanel");
  const check = (cond, what) => {
    if (!cond) throw new Error(what);
  };
  const tabCount = (name) => page.getByRole("tab", { name: new RegExp(`^${name}`) }).locator(".tabular-nums").textContent();
  // the shown tab's rows, as "name:chip" with "" for none, sorted
  const rows = async () =>
    (
      await panel.locator("tbody tr").evaluateAll((trs) =>
        trs.map((tr) => `${tr.querySelector("a")?.textContent ?? ""}:${tr.querySelectorAll("td")[2]?.innerText.trim() ?? ""}`),
      )
    ).sort();
  const statusFilter = () => page.getByRole("button", { name: /Status/ });
  const choose = async (option) => {
    await statusFilter().click();
    await page.getByRole("option", { name: option, exact: true }).click();
  };
  const waitParam = (name, value) => page.waitForFunction(([n, v]) => new URL(location.href).searchParams.get(n) === v, [name, value]);

  // the popover gone, before a screenshot
  const closed = (p = page) => p.getByRole("listbox").waitFor({ state: "detached" });

  // (1) the options, and All statuses lists every row, the drafts-only one without a chip (in the light theme)
  // the list of the checkout's project
  const LIST = `${BASE}/p/${await server.handle(work)}/`;
  await page.goto(`${LIST}?tab=all`);
  await page.getByRole("radio", { name: "Light" }).click();
  await panel.getByRole("link", { name: "Sketch", exact: true }).waitFor();
  await statusFilter().click();
  const options = (await page.getByRole("option").allInnerTexts()).map((t) => t.trim());
  check(options.join("|") === "All statuses|In review|Approved|Changes requested|Declined|Archived", `the options: ${options}`);
  await page.keyboard.press("Escape");
  await closed();
  const title = await page.getByRole("heading", { level: 1, name: "Assets" }).boundingBox();
  check(title.height < 60 && title.width >= 200, `the title is squeezed to ${title.width}×${title.height}`);
  let shown = await rows();
  check(shown.join("|") === "Lamp:In review|Rock:Changes requested|Sign:Declined|Sketch:|Tree:In review", `All statuses: ${shown}`);
  check((await page.getByRole("button", { name: /^Archived/ }).count()) === 0, "a separate Archived control shows");
  await shot(page, "status-1-all-light");
  ok("Status offers All statuses, In review, Approved, Changes requested, Declined and Archived; All lists every row, Sketch (drafts only) without a chip");

  // (2) each status keeps exactly the rows whose chip says it, ?status= in the address, the counts after it
  const expected = {
    "In review": ["Lamp:In review", "Tree:In review"],
    Approved: [],
    "Changes requested": ["Rock:Changes requested"],
    Declined: ["Sign:Declined"],
  };
  for (const [label, want] of Object.entries(expected)) {
    await choose(label);
    await waitParam("status", { "In review": "in_review", Approved: "approved", "Changes requested": "changes_requested", Declined: "declined" }[label]);
    if (want.length) await page.waitForFunction((n) => document.querySelectorAll("[role=tabpanel] tbody tr").length === n, want.length);
    else {
      await page.getByRole("heading", { name: `No assets with status ${label}` }).waitFor();
      await panel.getByText("Try another status.").waitFor();
    }
    shown = await rows();
    check(shown.join("|") === want.join("|"), `${label}: ${shown}`);
    check((await tabCount("All")) === String(want.length), `the All count under ${label}: ${await tabCount("All")}`);
    check((await tabCount("2D")) === String(want.length), `the 2D count under ${label}: ${await tabCount("2D")}`);
  }
  ok("each status keeps exactly the rows whose chip says it (Lamp's newer v2 is In review), in ?status=, the counts after it; Approved shows its empty state");

  // (3) Waiting for you under the filter, and a reload keeps the choice
  await page.goto(`${LIST}?tab=waiting&status=in_review`);
  await panel.getByRole("link", { name: "Tree", exact: true }).waitFor();
  shown = await rows();
  check(shown.join("|") === "Lamp:In review|Tree:In review", `Waiting for you in review: ${shown}`);
  check((await statusFilter().innerText()).includes("In review"), "the filter does not read In review after a load");
  await page.goto(`${LIST}?tab=waiting&status=declined`);
  await page.getByRole("heading", { name: "No assets with status Declined" }).waitFor();
  check((await tabCount("Waiting for you")) === "0", "the Waiting for you count under Declined");
  ok("?status=in_review keeps Waiting for you's rows in review; Declined leaves it empty with its count 0");

  // (4) together with the category and the search
  await page.goto(`${LIST}?tab=all&status=in_review&category=environment`);
  await panel.getByRole("link", { name: "Tree", exact: true }).waitFor();
  shown = await rows();
  check(shown.join("|") === "Lamp:In review|Tree:In review", `in review in environment: ${shown}`);
  await page.goto(`${LIST}?tab=all&status=declined&category=environment`);
  await page.getByRole("heading", { name: "No assets in environment with status Declined" }).waitFor();
  await page.getByText("Try another category or status.").waitFor();
  await page.goto(`${LIST}?tab=all&status=in_review&q=tree`);
  await panel.getByRole("link", { name: "Tree", exact: true }).waitFor();
  await page.waitForFunction(() => document.querySelectorAll("[role=tabpanel] tbody tr").length === 1);
  check((await tabCount("All")) === "1", "the All count in review searching tree");
  ok("the status filter works with the category (and its empty state names both) and with the search");

  // (5) Archived: the archived list in place of the rows, none waiting, Bring back; the one way to it
  await page.goto(`${LIST}?tab=all`);
  await panel.getByRole("link", { name: "Sketch", exact: true }).waitFor();
  await choose("Archived");
  await waitParam("status", "archived");
  const archivedList = panel.getByRole("list", { name: "Archived assets" });
  await archivedList.getByText("Crate").waitFor();
  check((await tabCount("All")) === "1" && (await tabCount("Waiting for you")) === "0", "the counts under Archived");
  await page.getByText("Archived just now").waitFor();
  await closed();
  await shot(page, "status-2-archived-light");
  await page.getByRole("button", { name: "Bring back Crate", exact: true }).click();
  await page.getByRole("heading", { name: "No assets with status Archived" }).waitFor({ timeout: 3000 });
  await choose("Approved");
  await panel.getByRole("link", { name: "Crate", exact: true }).waitFor({ timeout: 3000 });
  ok("Archived lists Crate with Bring back, counts 1 in All and 0 waiting; Bring back returns it, Approved");

  // (6) dark, with a status chosen
  const dark = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: "dark" });
  const darkPage = await dark.newPage();
  await darkPage.goto(`${LIST}?tab=all&status=changes_requested`);
  await darkPage.getByRole("tabpanel").getByRole("link", { name: "Rock", exact: true }).waitFor();
  await darkPage.getByRole("radio", { name: "Dark" }).click();
  await shot(darkPage, "status-3-changes-dark");
  await darkPage.getByRole("button", { name: /Status/ }).click();
  await darkPage.getByRole("option", { name: "Declined", exact: true }).waitFor();
  await shot(darkPage, "status-4-options-dark");
  await darkPage.keyboard.press("Escape");
  await closed(darkPage);
  await darkPage.goto(`${LIST}?tab=all&status=archived`);
  await darkPage.getByRole("heading", { name: "No assets with status Archived" }).waitFor();
  await shot(darkPage, "status-5-empty-dark");
  await dark.close();
  ok("dark: Changes requested, the options and Archived's empty state drawn");

  // (7) on a phone both filters take the whole width, under the search
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`${LIST}?tab=all&status=in_review`);
  await panel.getByRole("link", { name: "Tree", exact: true }).waitFor();
  const search = await page.getByRole("searchbox", { name: "Search assets" }).boundingBox();
  const category = await page.getByRole("button", { name: /All categories/ }).boundingBox();
  const status = await statusFilter().boundingBox();
  const main = await page.locator("main").boundingBox();
  check(category.width > main.width - 64 && status.width > main.width - 64, `the filters are ${category.width} and ${status.width} px wide in ${main.width}`);
  check(category.y >= search.y + search.height && status.y >= category.y + category.height, "the filters do not stack under the search");
  await shot(page, "status-6-phone-light");
  ok("at 390 px the category and status filters take the whole width, one under the other, under the search");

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
