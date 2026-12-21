// Markdown rendered in a code review (ui-spec.md section 31) in headless Chromium, against a server of its own: a
// review whose branch changes docs/plan.md and shader.txt; View rendered on plan.md's card shows section 30's Compare of
// its two sides and keeps ?rendered= in the address; a passage note sent from its new side posts {kind, item, path,
// side, start, end, quote} and shows in Conversation as "docs/plan.md lines … (new) at …"; a reload keeps the file
// rendered with its note highlighted; View diff goes back to the diff table; shader.txt's card has no toggle.
// Screenshots at 1440 px in both themes and at 390 px go to page/tests/out/.
//   node page/tests/rendered.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
import { writeFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { launch, notOk, ok, seedCodeReview, shot, sleep, startServer } from "./harness.mjs";

// this test's ports (7926–7928), never the real 7531 and 7532; nothing listens on METRICS
const PORT = 7926;
const TUNNEL_PORT = 7927;
const METRICS = 7928;
const BASE = `http://127.0.0.1:${PORT}`;

// docs/plan.md on main, and on the branch with its second goal reworded and a section added
const PLAN = "# Plan\n\n## Goals\n\nThe first goal stays as it is.\n\nThe second goal is\nwritten over two lines.\n";
const PLAN_HEAD = "# Plan\n\n## Goals\n\nThe first goal stays as it is.\n\nThe second goal is\nwritten again over two lines.\n\n## Next\n\nA new section.\n";
// the passage noted: across the paragraph's two source lines
const PASSAGE = "goal is\nwritten again";

// in the page: window.sel(find) selects drawn text of the text root, as a person's drag would
const SELECT = `(() => {
  window.sel = (find) => {
    const root = document.querySelector("[data-text-root]");
    const nodes = [];
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    let text = "";
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      nodes.push([n, text.length]);
      text += n.data;
    }
    const at = text.indexOf(find);
    if (at < 0) throw new Error("not drawn: " + find);
    const point = (i, end) => {
      for (const [n, start] of nodes) if (end ? i <= start + n.data.length : i < start + n.data.length) return [n, i - start];
      throw new Error("no text node at " + i);
    };
    const range = document.createRange();
    range.setStart(...point(at, false));
    range.setEnd(...point(at + find.length, true));
    const s = getSelection();
    s.removeAllRanges();
    s.addRange(range);
  };
})()`;

let server;
let browser;
try {
  server = await startServer("rendered-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const inRepo = seedCodeReview(server);
  const repo = join(server.home, "game");
  // plan.md on main, the branch rebased on it, then its plan changed
  inRepo("git", "switch", "-q", "main");
  mkdirSync(join(repo, "docs"));
  writeFileSync(join(repo, "docs", "plan.md"), PLAN);
  inRepo("git", "add", "docs/plan.md");
  inRepo("git", "commit", "-q", "-m", "the plan");
  inRepo("git", "switch", "-q", "hero-shader");
  inRepo("git", "rebase", "-q", "main");
  writeFileSync(join(repo, "docs", "plan.md"), PLAN_HEAD);
  inRepo("git", "commit", "-q", "-am", "the plan reworded");
  const [code] = await server.owner("GET", "/api/assets?kind=code");
  const head = inRepo("git", "rev-parse", "HEAD").trim();

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: "block" });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  page.on("response", (r) => r.status() >= 400 && console.log(`# ${r.status()} ${r.url()}`));

  const card = (name) => page.locator("article[data-key]", { has: page.getByRole("heading", { name }) });
  const plan = card("docs/plan.md");
  const toggle = (name) => plan.getByRole("button", { name, exact: true });
  const summary = plan.locator("[data-compare-summary]");

  // Files changed of the review's newest version
  await page.goto(`${BASE}/a/${code.slug}`);
  await page.getByRole("tab", { name: /^Files changed/ }).click();
  await plan.locator("table.diff").waitFor();
  await toggle("View rendered").waitFor({ timeout: 5000 });
  if (await card("shader.txt").getByRole("button", { name: "View rendered" }).count()) throw new Error("shader.txt's card has View rendered");
  ok("a markdown file's card has View rendered; shader.txt's has no toggle");

  await toggle("View rendered").click();
  await summary.waitFor();
  const words = await summary.textContent();
  if (words.trim() !== "3 blocks changed · 5 words added · 0 removed") throw new Error(`the summary: ${words}`);
  if (new URL(page.url()).searchParams.get("rendered") !== "docs/plan.md") throw new Error(`the address: ${page.url()}`);
  if (await plan.locator("table.diff").count()) throw new Error("the diff table is still drawn");
  const sides = await plan.evaluate((el) => [el.querySelector("[data-compare-old]")?.textContent, el.querySelector("[data-text-root]")?.textContent]);
  if (!sides[0]?.includes("written over two lines") || !sides[1]?.includes("written again over two lines") || !sides[1].includes("A new section.")) {
    throw new Error(`the two sides: ${JSON.stringify(sides)}`);
  }
  ok(`View rendered shows the Compare of the base and the head ("${words.trim()}"), ?rendered=docs/plan.md in the address`);

  // a passage note on the new side
  await page.evaluate(SELECT);
  await page.evaluate((find) => window.sel(find), PASSAGE);
  await plan.getByRole("button", { name: "Comment", exact: true }).first().click();
  const composer = page.getByRole("region", { name: "New note" });
  await composer.getByRole("textbox", { name: "Note" }).fill("Which goal?");
  const posted = page.waitForRequest((r) => r.method() === "POST" && new URL(r.url()).pathname.endsWith(`/api/assets/${code.slug}/-/threads`));
  const answered = page.waitForResponse((r) => r.request().method() === "POST" && new URL(r.url()).pathname.endsWith(`/api/assets/${code.slug}/-/threads`));
  await composer.getByRole("button", { name: "Send" }).click();
  const { anchor } = (await posted).postDataJSON();
  if (!(await answered).ok()) throw new Error(`the Send answered ${(await answered).status()}`);
  if (Object.keys(anchor).join() !== "kind,item,path,side,start,end,quote" || anchor.path !== "docs/plan.md" || anchor.side !== "new" || anchor.item !== 0 || anchor.quote !== PASSAGE) {
    throw new Error(`posted ${JSON.stringify(anchor)}`);
  }
  if ([...PLAN_HEAD].slice(anchor.start, anchor.end).join("") !== PASSAGE) throw new Error(`its range ${anchor.start}–${anchor.end} is not the quote`);
  await composer.waitFor({ state: "detached" });
  await plan.locator('[data-passage-marker="1"]').waitFor();
  ok("a passage selected on the new side posts {kind, item, path, side: new, start, end, quote}, marker 1 at it");
  await shot(page, "rendered-1440-dark");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, "rendered-1440-light");
  await page.getByRole("radio", { name: "Dark" }).click();

  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const said = new RegExp(`docs/plan\\.md lines \\d+–\\d+ \\(new\\) at ${head.slice(0, 7)}`);
  await page.getByText(said).waitFor();
  await page.getByText("Which goal?").waitFor();
  ok(`the note is in Conversation as "docs/plan.md lines … (new) at ${head.slice(0, 7)}"`);

  // a reload keeps the file rendered, the note highlighted
  await page.reload();
  await page.getByRole("tab", { name: /^Files changed/ }).click();
  await summary.waitFor();
  await plan.locator('[data-passage-marker="1"]').waitFor();
  const painted = await page.evaluate(() => [...(CSS.highlights.get("spiffa-note") ?? [])].map((r) => r.toString()));
  if (painted.join() !== PASSAGE) throw new Error(`after a reload: ${JSON.stringify(painted)}`);
  ok("a reload keeps ?rendered=: the file rendered, its note highlighted");

  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(400);
  await plan.scrollIntoViewIfNeeded();
  await shot(page, "rendered-390-dark");
  await page.setViewportSize({ width: 1440, height: 900 });

  await toggle("View diff").click();
  await plan.locator("table.diff").waitFor();
  if (await summary.count()) throw new Error("the Compare is still drawn");
  if (new URL(page.url()).searchParams.has("rendered")) throw new Error(`the address: ${page.url()}`);
  await toggle("View rendered").waitFor();
  ok("View diff goes back to the diff table, without ?rendered=");

  if (problems.length) throw new Error(`page errors: ${problems.join(" | ")}`);
  ok("no page errors");
  await server.stop(false);
  server = null;
} catch (e) {
  notOk(e.stack ?? e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(true);
}
