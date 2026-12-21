// Passage notes on text (ui-spec.md section 30, "Passages" and "Conversation for text threads") in headless Chromium,
// against a server of its own: each edge.md passage selected, commented on and sent with only its range and quote, the
// server filling the rest; Comment opening the composer with the quote; the highlight and marker 1 at the passage,
// after a reload too; a later version that rewords it (moved: the highlight at its new place with the dashed ring,
// "Moved" and "Was: …" in Conversation) and one without it (outdated: only in Conversation, with the line under the
// text); N without a selection; the bottom Comment bar and the Drawer at 390 px; a retried Send making one thread.
// Screenshots at 1440 and 390 px in both themes go to page/tests/out/.
//   node page/tests/text-notes.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { SPIFFA, launch, notOk, ok, run, shot, sleep, startServer } from "./harness.mjs";

// this test's ports (7929–7931), never the real 7531 and 7532; nothing listens on METRICS
const PORT = 7929;
const TUNNEL_PORT = 7930;
const METRICS = 7931;
const BASE = `http://127.0.0.1:${PORT}`;
const EDGE = join(SPIFFA, "page", "tests", "fixtures", "text", "edge.md");

// edge.md's passages: `find`, text drawn on the page ([from, to) of it, when given), and `source`, its exact source
const CASES = [
  { find: "Heading with bold", source: "Heading with **bold" },
  { find: "bold words and a link text", source: "bold words** and a [link text" },
  { find: "* star", source: "\\* star" },
  { find: "Tom & Jerry", source: "Tom &amp; Jerry" },
  { find: "Tom & Jerry", from: 4, to: 5, source: "&amp;" },
  { find: "<b>raw</b>", source: "<b>raw</b>" },
  { find: "raw block", source: "raw block" },
  { find: "Second item", source: "Second item" },
  { find: "nested one", source: "nested one" },
  { find: "SM:ssä", source: "SM:ssä" },
  { find: "const x = 1;", source: "const x = 1;" },
  { find: "inline code", source: "inline code" },
  { find: "🎉 then", source: "🎉 then" },
  { find: "<script>window.ranScript = true</script>", source: "<script>window.ranScript = true</script>" },
];

// story.md: v1, v2 with a paragraph above the passage and the passage reworded, v3 without it
const PASSAGE = "Kalle ajoi SM:ssä 🎉 ja voitti kisan";
const REWORDED = "Kalle ajoi SM:ssä 🎉 ja voitti kisat";
const STORY = `# Story\n\n${PASSAGE}.\n\nToinen kappale <b>raakaa</b> HTML:ää.\n`;
const STORY_2 = `# Story\n\nUusi kappale ensin.\n\n${REWORDED}.\n\nToinen kappale <b>raakaa</b> HTML:ää.\n`;
const STORY_3 = "# Story\n\nUusi kappale ensin.\n\nToinen kappale <b>raakaa</b> HTML:ää.\n";

// in the page: window.sel(find, from, to) selects drawn text of the text's column, as a person's drag would
const SELECT = `(() => {
  window.sel = (find, from = 0, to = find.length) => {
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
    range.setStart(...point(at + from, false));
    range.setEnd(...point(at + to, true));
    const s = getSelection();
    s.removeAllRanges();
    s.addRange(range);
    return range.getBoundingClientRect().toJSON();
  };
})()`;

// the highlights on the page: how many ranges each entry holds, and their text
const highlights = (page) =>
  page.evaluate(() => {
    const of = (name) => [...(CSS.highlights.get(name) ?? [])].map((r) => r.toString());
    return { note: of("spiffa-note"), active: of("spiffa-note-active") };
  });

let server;
let browser;
try {
  server = await startServer("text-notes-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const cli = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });
  const edgeSource = readFileSync(EDGE, "utf8");
  const edge = join(server.files, "edge.md");
  const story = join(server.files, "story.md");
  writeFileSync(edge, edgeSource);
  writeFileSync(story, STORY);
  cli("publish", "edge", "--kind", "text", "--name", "Edge", "--as", "claude-code", "--file", `text=${edge}`);
  cli("publish", "story", "--kind", "text", "--name", "Story", "--as", "claude-code", "--file", `text=${story}`);
  const threadsOf = (slug, on) => server.owner("GET", `/api/assets/${slug}/-/threads${on ? `?on=${on}` : ""}`);

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: "block" });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  page.on("response", (r) => r.status() >= 400 && console.log(`# ${r.status()} ${r.url()}`));

  // the Review tab of a version, once its text is drawn
  const review = async (path) => {
    await page.goto(`${BASE}${path}`);
    const tab = page.getByRole("tab", { name: /^Review/ });
    await tab.waitFor();
    if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
    await page.locator("[data-text-root] [data-s]").first().waitFor({ timeout: 15_000 });
    await page.evaluate(SELECT);
  };
  // the text's own Comment (the general composer under it has one too)
  const comment = page.locator('section[aria-label="Text"]').getByRole("button", { name: "Comment", exact: true });
  const composer = page.getByRole("region", { name: "New note" });
  const send = composer.getByRole("button", { name: "Send" });

  // each edge.md passage: Send posts only its range and quote
  await review("/a/edge/v/1");
  for (const [i, c] of CASES.entries()) {
    await page.evaluate(({ find, from, to }) => window.sel(find, from, to), c);
    await comment.click();
    await composer.getByRole("textbox", { name: "Note" }).fill(`Note ${i + 1}`);
    const posted = page.waitForRequest((r) => r.method() === "POST" && new URL(r.url()).pathname.endsWith("/api/assets/edge/-/threads"));
    const answered = page.waitForResponse((r) => r.request().method() === "POST" && new URL(r.url()).pathname.endsWith("/api/assets/edge/-/threads"));
    await send.click();
    const { anchor, fileRole } = (await posted).postDataJSON();
    if (!(await answered).ok()) throw new Error(`${c.source}: the Send answered ${(await answered).status()}`);
    const keys = Object.keys(anchor).join(",");
    if (keys !== "kind,name,start,end,quote" || anchor.kind !== "text" || anchor.name !== "edge.md" || anchor.quote !== c.source || fileRole !== "text") {
      throw new Error(`${c.source}: posted ${JSON.stringify({ anchor, fileRole })}`);
    }
    if ([...edgeSource].slice(anchor.start, anchor.end).join("") !== c.source) throw new Error(`${c.source}: its range ${anchor.start}–${anchor.end} is not the quote`);
    await composer.waitFor({ state: "detached" });
  }
  const stored = (await threadsOf("edge")).filter((t) => t.anchor?.kind === "text");
  const unfilled = stored.filter(({ anchor: a }) => typeof a.prefix !== "string" || typeof a.suffix !== "string" || a.lines?.length !== 2 || !a.section);
  if (stored.length !== CASES.length || unfilled.length) throw new Error(`stored ${stored.length} threads, unfilled: ${JSON.stringify(unfilled.map((t) => t.anchor))}`);
  const drafts = await server.owner("GET", "/api/drafts?asset=edge");
  if (drafts.length) throw new Error(`drafts left behind: ${drafts.map((d) => d.key).join(", ")}`);
  console.log(`# e.g. ${JSON.stringify(stored[2].anchor)}`);
  ok(`each of the ${CASES.length} edge.md selections' Send posts only {kind, name, start, end, quote}; the server fills prefix, suffix, lines and section`);

  const painted = await highlights(page);
  if (painted.note.length + painted.active.length !== CASES.length) throw new Error(`painted: ${JSON.stringify(painted)}`);
  for (const raw of ["<b>raw</b>", "raw block", "<script>window.ranScript = true</script>"]) {
    if (![...painted.note, ...painted.active].includes(raw)) throw new Error(`the raw HTML passage ${raw} is not highlighted: ${JSON.stringify(painted)}`);
  }
  ok("notes on raw HTML text (inline, a block, a <script>) are sent and highlighted like any text");

  // Comment opens the composer with the quote, under the selection's end
  await review("/a/story/v/1");
  const selected = await page.evaluate((find) => window.sel(find), PASSAGE);
  await comment.waitFor();
  const button = await comment.boundingBox();
  if (button.y < selected.bottom || button.y > selected.bottom + 40) throw new Error(`Comment at ${JSON.stringify(button)}, the selection ${JSON.stringify(selected)}`);
  await comment.click();
  await composer.getByText(PASSAGE, { exact: true }).waitFor();
  await composer.getByRole("textbox", { name: "Note" }).fill("Mikä kisa?");
  const active = await highlights(page);
  if (active.active.join() !== PASSAGE) throw new Error(`while composing: ${JSON.stringify(active)}`);
  ok("Comment shows under the selection's end and opens the composer with the quote, the passage highlighted");

  await shot(page, "text-notes-composer-1440-dark");
  await send.click();
  await composer.waitFor({ state: "detached" });
  const marker = page.locator('[data-passage-marker="1"]');
  await marker.waitFor();
  const atPassage = async () => {
    const [m, line] = await Promise.all([
      marker.boundingBox(),
      page.evaluate(() => [...CSS.highlights.get("spiffa-note"), ...CSS.highlights.get("spiffa-note-active")][0].getClientRects()[0].toJSON()),
    ]);
    if (Math.abs(m.y + m.height / 2 - (line.top + line.height / 2)) > 4 || m.x < line.left) throw new Error(`marker 1 at ${JSON.stringify(m)}, the passage's first line ${JSON.stringify(line)}`);
  };
  await atPassage();
  await review("/a/story/v/1");
  await marker.waitFor();
  const reloaded = await page.evaluate(() => CSS.highlights.get("spiffa-note").size);
  if (reloaded !== 1) throw new Error(`after a reload, spiffa-note holds ${reloaded}`);
  if ((await highlights(page)).note.join() !== PASSAGE) throw new Error(`after a reload: ${JSON.stringify(await highlights(page))}`);
  await atPassage();
  // marker 1 opens its note beside the text, its passage the selected one
  await marker.click();
  await page.getByRole("complementary", { name: "Note" }).getByText("Mikä kisa?").waitFor();
  if ((await highlights(page)).active.join() !== PASSAGE) throw new Error(`with note 1 open: ${JSON.stringify(await highlights(page))}`);
  await shot(page, "text-notes-1440-dark");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, "text-notes-1440-light");
  await page.getByRole("radio", { name: "Dark" }).click();
  ok("Send paints the highlight, which survives a reload (CSS.highlights spiffa-note size 1), with marker 1 at the passage, which opens the note");

  // v2 rewords it: moved
  writeFileSync(story, STORY_2);
  cli("publish", "story", "--as", "claude-code", "--file", `text=${story}`);
  await review("/a/story/v/2");
  await marker.waitFor();
  if ((await highlights(page)).note.join() !== REWORDED) throw new Error(`on v2: ${JSON.stringify(await highlights(page))}`);
  await atPassage();
  if (!(await marker.locator("[data-moved-ring]").count())) throw new Error("marker 1 on v2 has no moved ring");
  await shot(page, "text-notes-moved-1440-dark");
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const card = page.locator("article[data-thread]").filter({ hasText: "Mikä kisa?" });
  await card.getByText("Moved", { exact: true }).waitFor();
  await card.getByText(`Was: “${PASSAGE}”`).waitFor();
  await card.getByText(REWORDED, { exact: true }).waitFor();
  ok('v2 with the passage reworded: the highlight at its new place with the moved ring; Conversation shows "Moved" with "Was: …"');

  // v3 drops it: outdated
  writeFileSync(story, STORY_3);
  cli("publish", "story", "--as", "claude-code", "--file", `text=${story}`);
  await review("/a/story/v/3");
  const line = page.getByRole("link", { name: "1 note no longer matches this version" });
  await line.waitFor();
  if ((await highlights(page)).note.length || (await page.locator("[data-passage-marker]").count())) throw new Error("the outdated note is drawn on v3");
  await shot(page, "text-notes-outdated-1440-dark");
  await line.click();
  await card.getByText("Outdated", { exact: true }).waitFor();
  await card.getByText(PASSAGE, { exact: true }).waitFor();
  ok('v3 without the passage: the note only in Conversation, Outdated with its old passage, and the "1 note no longer matches" line');

  // N with nothing selected
  await review("/a/story/v/3");
  await page.evaluate(() => getSelection().removeAllRanges());
  await page.keyboard.press("n");
  await page.getByText("Select a passage to comment on it").waitFor();
  await page.evaluate(() => window.sel("Toinen kappale"));
  await page.keyboard.press("n");
  await composer.getByText("Toinen kappale", { exact: true }).waitFor();
  await composer.getByRole("button", { name: "Cancel" }).click();
  await composer.waitFor({ state: "detached" });
  ok("N without a selection toasts; with one it opens the composer");

  // the phone: the bottom Comment bar, and the composer in the Drawer
  await review("/a/story/v/1");
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(300);
  await page.evaluate(() => window.sel("Toinen kappale"));
  const bar = page.locator("[data-comment-bar]");
  await bar.waitFor();
  const barBox = await bar.boundingBox();
  // across the screen at its bottom edge (headless Chromium keeps 15 px for its scroll bar; a phone's overlays)
  if (Math.abs(barBox.y + barBox.height - 844) > 1 || barBox.x !== 0 || barBox.width < 390 - 15) throw new Error(`the Comment bar at ${JSON.stringify(barBox)}`);
  await shot(page, "text-notes-bar-390-dark");
  await bar.getByRole("button", { name: "Comment" }).click();
  const drawer = page.getByRole("dialog", { name: "New note" });
  await drawer.getByText("Toinen kappale", { exact: true }).waitFor();
  await sleep(600);
  await shot(page, "text-notes-drawer-390-dark");
  await drawer.getByRole("button", { name: "Cancel" }).click();
  await drawer.waitFor({ state: "detached" });
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, "text-notes-390-light");
  await page.getByRole("radio", { name: "Dark" }).click();
  await sleep(600);
  await shot(page, "text-notes-390-dark");
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the text scrolls sideways at 390 px");
  await page.setViewportSize({ width: 1440, height: 900 });
  ok("at 390 px the bottom Comment bar and the Drawer show; nothing scrolls sideways");

  // a Send whose answer is lost, sent again: one thread
  await review("/a/story/v/1");
  await page.evaluate(() => window.sel("Toinen kappale"));
  await comment.click();
  await composer.getByRole("textbox", { name: "Note" }).fill("Kerran vain");
  let lost = 0;
  await page.route((url) => url.pathname === "/api/assets/story/-/threads", async (route) => {
    if (route.request().method() !== "POST" || lost++) return route.fallback();
    await route.fetch();
    await route.abort("connectionreset");
  });
  await send.click();
  await page.getByRole("button", { name: "Try again" }).click();
  await composer.waitFor({ state: "detached" });
  await page.unrouteAll();
  const once = (await threadsOf("story")).filter((t) => t.comments[0]?.body === "Kerran vain");
  if (lost < 2 || once.length !== 1) throw new Error(`${lost} Sends made ${once.length} threads`);
  ok("a Send whose answer was lost, sent again by Try again, makes one thread");

  // the lost answer is the one error the console may hold
  const left = problems.filter((p) => !/ERR_CONNECTION_RESET/.test(p));
  if (left.length) throw new Error(`the console: ${left.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
