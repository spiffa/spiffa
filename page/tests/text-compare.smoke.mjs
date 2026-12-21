// Text compare (ui-spec.md section 30, "Compare") in headless Chromium, against a server of its own: two versions of
// edge.md compared at ?vs=1: the summary line's counts; the changed block side by side at 1440 px and stacked at 390
// px, the other version first; the changed word as one spiffa-ins and one spiffa-del range; 5 unchanged blocks folded into
// "Show 5 unchanged blocks", which opens them, a note on a passage in them highlighted then; Compare's Linked compared
// with another text asset (?vs=<slug>@<n>); a passage selected on the version on screen still opening its composer.
// Screenshots at 1440 and 390 px in both themes go to page/tests/out/.
//   node page/tests/text-compare.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { SPIFFA, launch, notOk, ok, run, shot, sleep, startServer } from "./harness.mjs";

// this test's ports (7923–7925), never the real 7531 and 7532; nothing listens on METRICS
const PORT = 7923;
const TUNNEL_PORT = 7924;
const METRICS = 7925;
const BASE = `http://127.0.0.1:${PORT}`;
const EDGE = join(SPIFFA, "page", "tests", "fixtures", "text", "edge.md");

// edge.md v2: a word added to its third block; then, after 5 unchanged blocks, "after" changed to "later"; and a
// paragraph added at its end. 3 blocks changed, 1 + 1 + 4 words added, 1 removed.
const edit = (source) =>
  source
    .replace("Tom &amp; Jerry.", "Tom &amp; Jerry again.")
    .replace("Emoji 🎉 then after.", "Emoji 🎉 then later.")
    .concat("\nA new closing line.\n");
const SUMMARY = "3 blocks changed · 6 words added · 1 removed";

// the comparison's painted ranges' text
const painted = (page) =>
  page.evaluate(() => {
    const of = (name) => [...(CSS.highlights.get(name) ?? [])].map((r) => r.toString());
    return { ins: of("spiffa-ins"), del: of("spiffa-del") };
  });

// in the page: window.sel(find) selects drawn text of the version on screen, as a person's drag would
const SELECT = `(() => {
  window.sel = (find) => {
    const root = document.querySelector("[data-text-root]");
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      const at = n.data.indexOf(find);
      if (at < 0) continue;
      const range = document.createRange();
      range.setStart(n, at);
      range.setEnd(n, at + find.length);
      getSelection().removeAllRanges();
      getSelection().addRange(range);
      return;
    }
    throw new Error("not drawn: " + find);
  };
})()`;

let server;
let browser;
try {
  server = await startServer("text-compare-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const cli = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });
  const source = readFileSync(EDGE, "utf8");
  const edge = join(server.files, "edge.md");
  const brief = join(server.files, "brief.md");
  writeFileSync(brief, edit(source).replace("then later.", "then soon."));
  cli("publish", "brief", "--kind", "text", "--name", "Brief", "--as", "claude-code", "--file", `text=${brief}`);
  writeFileSync(edge, source);
  cli("publish", "edge", "--kind", "text", "--name", "Edge", "--as", "claude-code", "--file", `text=${edge}`);
  writeFileSync(edge, edit(source));
  cli("publish", "edge", "--as", "claude-code", "--file", `text=${edge}`, "--link", "related=brief");

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: "block" });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));

  const summary = page.locator("[data-compare-summary]");
  // the changed block's two cells
  const oldCell = page.locator('[data-compare-old] [data-change="changed"]').filter({ hasText: "Emoji" });
  const newCell = page.locator('[data-text-root] [data-change="changed"]').filter({ hasText: "Emoji" });

  // a note on v2's passage "const x = 1;", which the comparison folds away
  await page.goto(`${BASE}/a/edge/v/2`);
  await page.locator("[data-text-root] [data-s]").first().waitFor({ timeout: 15_000 });
  await page.evaluate(SELECT);
  await page.evaluate(() => window.sel("const x = 1;"));
  await page.locator('section[aria-label="Text"]').getByRole("button", { name: "Comment", exact: true }).click();
  const noteComposer = page.getByRole("region", { name: "New note" });
  await noteComposer.getByRole("textbox", { name: "Note" }).fill("Folded note");
  await noteComposer.getByRole("button", { name: "Send" }).click();
  await noteComposer.waitFor({ state: "detached" });
  await page.goto(`${BASE}/a/edge/v/2`);
  await page.getByRole("button", { name: "Compare", exact: true }).click();
  await page.getByRole("option", { name: /^v1/ }).click();
  await page.waitForURL((url) => url.pathname.endsWith("/a/edge/v/2") && url.search === "?vs=1");
  await page.getByText("Comparing with v1").waitFor();
  await summary.waitFor({ timeout: 15_000 });
  if ((await summary.textContent()) !== SUMMARY) throw new Error(`the summary: ${await summary.textContent()}`);
  ok(`the summary line reads "${SUMMARY}"`);

  const [a, b] = [await oldCell.boundingBox(), await newCell.boundingBox()];
  if (Math.abs(a.y - b.y) > 1 || a.x + a.width > b.x) throw new Error(`at 1440 px the changed block's cells are at ${JSON.stringify({ a, b })}`);
  ok("at 1440 px the changed block shows side by side, the other version on the left");

  const words = await painted(page);
  const inEmoji = (texts) => texts.filter((t) => ["later", "after"].includes(t));
  if (inEmoji(words.ins).join() !== "later" || inEmoji(words.del).join() !== "after" || words.del.length !== 1) {
    throw new Error(`painted: ${JSON.stringify(words)}`);
  }
  if (!words.ins.includes("again") || !words.ins.includes("A new closing line.")) throw new Error(`painted: ${JSON.stringify(words)}`);
  ok("the changed word is one spiffa-ins range (later) and one spiffa-del range (after); a word added and a block added are painted too");

  const fold = page.getByRole("button", { name: "Show 5 unchanged blocks" });
  await fold.waitFor();
  if (await page.locator("[data-text-root]").getByText("const x = 1;").count()) throw new Error("the folded blocks are drawn");
  await shot(page, "text-compare-1440-dark");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, "text-compare-1440-light");
  await page.getByRole("radio", { name: "Dark" }).click();
  await fold.click();
  await page.locator("[data-text-root]").getByText("const x = 1;").waitFor();
  if (await fold.count()) throw new Error("the fold stays after it was opened");
  ok('5 unchanged blocks fold into "Show 5 unchanged blocks", which shows them');
  await page.waitForFunction(() =>
    ["spiffa-note", "spiffa-note-active"].some((name) => [...(CSS.highlights.get(name) ?? [])].some((r) => r.toString() === "const x = 1;")),
    null,
    { timeout: 5_000 },
  );
  ok("a note on a passage in the folded blocks is highlighted once the fold opens");

  // a passage of the version on screen still takes a note
  await page.evaluate(SELECT);
  await page.evaluate(() => window.sel("A new closing"));
  await page.locator('section[aria-label="Text"]').getByRole("button", { name: "Comment", exact: true }).click();
  const composer = page.getByRole("region", { name: "New note" });
  await composer.getByText("A new closing", { exact: true }).waitFor();
  await composer.getByRole("button", { name: "Cancel" }).click();
  await composer.waitFor({ state: "detached" });
  ok("a passage selected on the version on screen opens its composer with the passage");

  // the phone: stacked, the other version first
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(300);
  const [c, d] = [await oldCell.boundingBox(), await newCell.boundingBox()];
  if (c.y + c.height > d.y || Math.abs(c.x - d.x) > 1) throw new Error(`at 390 px the changed block's cells are at ${JSON.stringify({ c, d })}`);
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the comparison scrolls sideways at 390 px");
  await oldCell.scrollIntoViewIfNeeded();
  await shot(page, "text-compare-390-dark");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, "text-compare-390-light");
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 1440, height: 900 });
  ok("at 390 px the changed block's two sides stack, the other version first; nothing scrolls sideways");

  // Compare's Linked: another text asset
  await page.getByRole("button", { name: "Change", exact: true }).click();
  await page.getByRole("option", { name: /^brief/ }).click();
  await page.waitForURL((url) => url.searchParams.get("vs") === "brief@1");
  await page.getByText("Comparing with brief v1").waitFor();
  await page.locator('[data-compare-old] [data-change="changed"]').filter({ hasText: "soon" }).waitFor();
  await summary.filter({ hasText: "1 block changed · 1 word added · 1 removed" }).waitFor();
  const linked = await painted(page);
  if (linked.del.join() !== "soon" || linked.ins.join() !== "later") throw new Error(`with brief v1: ${JSON.stringify(linked)}`);
  ok("Compare with the linked brief (?vs=brief@1) compares the two texts: 1 block changed, soon → later");

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
