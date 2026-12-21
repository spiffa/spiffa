// The text viewer (ui-spec.md section 30) in headless Chromium, against a server of its own: edge.md drawn as markdown,
// each passage of its cases selected on the page and mapped to its source range and back (text/sourcemap.js); a
// selection from a list's number starting at the item's text; raw HTML, a <script> too, shown as text, and a passage
// in it mapping exactly; images never requested; external links in a new tab, relative ones plain text; a text/plain
// file in one <pre>; a text over 2 MB not drawn; a text in git with its git line and no size in its Files pair, then
// the Alert once its file is deleted on its branch, its versions still open. Screenshots at 1440 and 390 px in both
// themes go to page/tests/out/.
//   node page/tests/text.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { SPIFFA, launch, notOk, ok, run, shot, sleep, startServer } from "./harness.mjs";

// this test's ports (7920–7922), never the real 7531 and 7532; nothing listens on METRICS
const PORT = 7920;
const TUNNEL_PORT = 7921;
const METRICS = 7922;
const BASE = `http://127.0.0.1:${PORT}`;
const EDGE = join(SPIFFA, "page", "tests", "fixtures", "text", "edge.md");
const SOURCEMAP = join(SPIFFA, "page", "src", "text", "sourcemap.js");

// Each passage of edge.md: `find`, text drawn on the page (and [from, to) of it, when given), and `source`, the
// exact source slice its selection must map to.
const CASES = [
  { name: "a heading across bold", find: "Heading with bold", source: "Heading with **bold" },
  { name: "bold and a link", find: "bold words and a link text", source: "bold words** and a [link text" },
  { name: "an escaped \\*", find: "* star", source: "\\* star" },
  { name: "across &amp;", find: "Tom & Jerry", source: "Tom &amp; Jerry" },
  { name: "&amp; alone", find: "Tom & Jerry", from: 4, to: 5, source: "&amp;" },
  { name: "inline raw HTML", find: "<b>raw</b>", source: "<b>raw</b>" },
  { name: "inside a raw <div> block", find: "raw block", source: "raw block" },
  { name: "a list item", find: "Second item", source: "Second item" },
  { name: "a nested list item", find: "nested one", source: "nested one" },
  { name: "a table cell", find: "SM:ssä", source: "SM:ssä" },
  { name: "a fenced code block", find: "const x = 1;", source: "const x = 1;" },
  { name: "inline code", find: "inline code", source: "inline code" },
  { name: "an emoji", find: "🎉 then", source: "🎉 then" },
  { name: "a raw <script>", find: "<script>window.ranScript = true</script>", source: "<script>window.ranScript = true</script>" },
];

// in the page: the text section, a range over drawn text, and sourcemap.js's functions on window.sm
function pageHelpers(sourcemap) {
  return `(() => {
    ${sourcemap.replace(/^export /gm, "")}
    const root = () => document.querySelector('section[aria-label="Text"]');
    // the DOM range of the drawn text find (its [from, to) when given), over the section's text nodes
    const rangeOf = (find, from = 0, to = find.length) => {
      const nodes = [];
      const walker = document.createTreeWalker(root(), NodeFilter.SHOW_TEXT);
      let text = "";
      for (let n = walker.nextNode(); n; n = walker.nextNode()) {
        nodes.push([n, text.length]);
        text += n.data;
      }
      const at = text.indexOf(find);
      if (at < 0) throw new Error("not drawn: " + find);
      const point = (i, end) => {
        for (const [n, start] of nodes) {
          if (end ? i <= start + n.data.length : i < start + n.data.length) return [n, i - start];
        }
        throw new Error("no text node at " + i);
      };
      const range = document.createRange();
      range.setStart(...point(at + from, false));
      range.setEnd(...point(at + to, true));
      return range;
    };
    window.sm = { rangeToSource, sourceToRange, root, rangeOf };
  })()`;
}

// a code-point slice of s
const slice = (s, start, end) => [...s].slice(start, end).join("");

let server;
let browser;
try {
  server = await startServer("text-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const cli = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });
  const source = readFileSync(EDGE, "utf8");
  const edge = join(server.files, "edge.md");
  const plain = join(server.files, "plain.txt");
  const big = join(server.files, "big.md");
  writeFileSync(edge, source);
  writeFileSync(plain, "Plain line one\n    indented line, SM:ssä 🎉\n");
  writeFileSync(big, "x".repeat((2 << 20) + 1));
  cli("publish", "edge", "--kind", "text", "--name", "Edge", "--as", "claude-code", "--file", `text=${edge}`, "--file", `text=${plain}`);
  cli("publish", "big", "--kind", "text", "--name", "Big", "--as", "claude-code", "--file", `text=${big}`);

  // a text in git: docs/plan.md on main of a repository the test makes
  const repo = join(server.files, "repo");
  mkdirSync(join(repo, "docs"), { recursive: true });
  const inRepo = (...args) => run("git", args, { cwd: repo, env: server.env });
  inRepo("init", "-q", "-b", "main");
  writeFileSync(join(repo, "docs", "plan.md"), "# The plan\n\nFirst we build it.\n");
  inRepo("add", "docs/plan.md");
  inRepo("commit", "-q", "-m", "the plan");
  const head = inRepo("rev-parse", "HEAD").trim();
  run(server.bin, ["publish", "plan", "--git", join(repo, "docs", "plan.md"), "--name", "Plan", "--as", "claude-code"], { cwd: repo, env: server.env });

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: "block" });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  const requested = [];
  page.on("request", (r) => requested.push(r.url()));
  // a failed request is named here, as the console says only its status
  page.on("response", (r) => r.status() >= 400 && console.log(`# ${r.status()} ${r.url()}`));

  // the Review tab of a version, once its text is drawn (or its state card shows)
  const review = async (path, drawn) => {
    await page.goto(`${BASE}${path}`);
    const tab = page.getByRole("tab", { name: /^Review/ });
    await tab.waitFor();
    if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
    await drawn.waitFor({ timeout: 15_000 });
  };
  const textSection = page.locator('section[aria-label="Text"]');

  await review("/a/edge/v/1", textSection.locator("[data-s]").first());
  await page.evaluate(pageHelpers(readFileSync(SOURCEMAP, "utf8")));

  // each case selected on the page, mapped to its source range and back
  const results = [];
  for (const c of CASES) {
    const got = await page.evaluate(({ find, from, to }) => {
      const range = window.sm.rangeOf(find, from, to);
      const mapped = window.sm.rangeToSource(window.sm.root(), range);
      if (!mapped) return { mapped };
      const back = window.sm.sourceToRange(window.sm.root(), mapped.start, mapped.end);
      const same =
        back &&
        back.startContainer === range.startContainer &&
        back.startOffset === range.startOffset &&
        back.endContainer === range.endContainer &&
        back.endOffset === range.endOffset;
      return { mapped, same, back: back?.toString() };
    }, c);
    const sliced = got.mapped && slice(source, got.mapped.start, got.mapped.end);
    const exact = sliced === c.source && got.same;
    results.push(`${exact ? "exact" : "NOT EXACT"}: ${c.name} → ${JSON.stringify(sliced)}${got.same ? "" : ` (back: ${JSON.stringify(got.back)})`}`);
    if (!exact) throw new Error(`${c.name}: mapped to ${JSON.stringify(got.mapped)} = ${JSON.stringify(sliced)}, want ${JSON.stringify(c.source)}; back ${JSON.stringify(got.back)}`);
  }
  for (const line of results) console.log(`# ${line}`);
  ok(`each of the ${CASES.length} edge.md passages maps to its exact source slice in code points and back to the same DOM range`);

  const fromNumber = await page.evaluate(() => {
    const li = window.sm.root().querySelector("ol > li");
    const range = window.sm.rangeOf("First item");
    range.setStart(li, 0);
    return window.sm.rangeToSource(window.sm.root(), range);
  });
  if (slice(source, fromNumber.start, fromNumber.end) !== "First item") throw new Error(`from the list number: ${JSON.stringify(fromNumber)}`);
  ok("a selection starting at a list's number starts at the item's text");

  const raw = await page.evaluate(() => ({ ran: window.ranScript === true, scripts: window.sm.root().querySelectorAll("script, b, div.box").length }));
  if (raw.ran || raw.scripts) throw new Error(`raw HTML ran or was drawn as HTML: ${JSON.stringify(raw)}`);
  await textSection.getByText("<script>window.ranScript = true</script>").waitFor();
  ok("raw HTML, a <script> too, shows as text, and its passages map exactly");

  if (requested.some((u) => /pic\.png|example\.invalid/.test(u))) throw new Error(`an image was requested: ${requested.filter((u) => /png/.test(u)).join(", ")}`);
  await textSection.getByText("[image: alt text]").waitFor();
  const links = await page.evaluate(() =>
    [...window.sm.root().querySelectorAll("a")].map((a) => ({ href: a.getAttribute("href"), target: a.target, rel: a.rel, text: a.textContent })),
  );
  if (links.length !== 1 || links[0].href !== "https://example.com/" || links[0].target !== "_blank" || links[0].rel !== "noreferrer") {
    throw new Error(`the links: ${JSON.stringify(links)}`);
  }
  await textSection.getByText("relative", { exact: true }).waitFor();
  ok("a markdown image is never requested; an external link opens in a new tab with rel=noreferrer, a relative one is plain text");

  await shot(page, "text-1440-dark");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, "text-1440-light");
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(600);
  await shot(page, "text-390-light");
  await page.getByRole("radio", { name: "Dark" }).click();
  await sleep(600);
  await shot(page, "text-390-dark");
  const sideways = await page.evaluate(() => document.documentElement.scrollWidth > innerWidth);
  if (sideways) throw new Error("the text viewer scrolls sideways at 390 px");
  await page.setViewportSize({ width: 1440, height: 900 });
  ok("screenshots at 1440 and 390 px in both themes; nothing scrolls sideways at 390 px");

  // the File Select: the version's other text file, a text/plain one, in one <pre>
  await textSection.getByRole("button", { name: /File/ }).click();
  await page.getByRole("option", { name: "plain.txt", exact: true }).click();
  await page.waitForURL(/[?&]file=text%3Aplain\.txt/);
  const pre = textSection.locator("pre");
  await pre.waitFor();
  const plainDrawn = await page.evaluate(() => {
    const pres = window.sm.root().querySelectorAll("pre");
    const spans = pres[0]?.querySelectorAll("[data-s]") ?? [];
    return { pres: pres.length, spans: spans.length, s: spans[0]?.dataset.s, e: spans[0]?.dataset.e, text: spans[0]?.textContent };
  });
  const plainText = readFileSync(plain, "utf8");
  if (plainDrawn.pres !== 1 || plainDrawn.spans !== 1 || plainDrawn.s !== "0" || Number(plainDrawn.e) !== [...plainText].length || plainDrawn.text !== plainText) {
    throw new Error(`the text/plain file: ${JSON.stringify(plainDrawn)}`);
  }
  await shot(page, "text-plain-1440-dark");
  ok("the File Select opens a text/plain file, drawn in one <pre> as one stamped span of its whole source");

  await review("/a/big/v/1", page.getByText("Too large to show here"));
  if (!(await page.getByRole("link", { name: "Download" }).isVisible())) throw new Error("no Download on the text over 2 MB");
  if (requested.some((u) => u.includes("/api/assets/big/-/versions/1/text"))) throw new Error("the text over 2 MB was read");
  await shot(page, "text-too-large-1440-dark");
  ok('a text of 2 MB + 1 byte shows "Too large to show here" with Download, and is not read');

  await review("/a/plan", textSection.getByText("First we build it."));
  const line = `From git · main · ${head.slice(0, 7)} · docs/plan.md`;
  await textSection.getByText(line, { exact: true }).waitFor();
  // its file's bytes live in git, not in Spiffa: the Files pair counts it with no size
  const files = (await page.locator("dl > div", { hasText: "Files" }).locator("dd").innerText()).trim();
  if (files !== "1 file") throw new Error(`the text in git's Files pair reads ${files}`);
  await shot(page, "text-git-1440-dark");
  ok(`a text in git shows "${line}", and its Files pair "1 file", with no size`);

  inRepo("rm", "-q", "docs/plan.md");
  inRepo("commit", "-q", "-m", "drop the plan");
  await review("/a/plan", textSection.getByText("No longer on main at docs/plan.md"));
  await textSection.getByText("Spiffa keeps the versions it saw.").waitFor();
  await textSection.getByText("First we build it.").waitFor();
  await shot(page, "text-git-gone-1440-dark");
  await review("/a/plan/v/1", textSection.getByText("First we build it."));
  ok('once its file is deleted on its branch, the text in git shows the "No longer on main at docs/plan.md" Alert and still opens its versions');

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
