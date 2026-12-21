// Notes on pictures (ui-spec.md section 29, Notes and Conversation for picture threads) in headless Chromium against a
// server of its own: sheet (big.png, 4096 × 4096 on zoom tiles) and pair (v1.png, then v2.png with a red box):
//   - Pin mode and a click at big.png's pixel (1000, 2000): the composer "New note at 1000, 2000" and its server draft
//     before any typing, with no preview picture taken or uploaded;
//   - an ellipse drawn in the composer stays on the same picture pixels through a zoom (within 2 px);
//   - Send: one thread whose root has no preview attachment and data.shapes[0].space "image"; marker 1 within 2 px of
//     its point after a pan; Conversation shows the crop with the pin over it, "big.png at 1000,2000" and Go to note;
//   - a rectangle drawn in Pin mode makes a rectangle note, "New note on …", with the server's box words;
//   - N over the picture pins, N off it toasts "Click on the picture to pin a note";
//   - on pair v2 a note made on v1's ground where v2 has its red box is hidden and listed Outdated, one elsewhere
//     shows, and Notes shows the outdated and resolved ones;
//   - a pin made in compare panel B lands on B's version;
//   - a reload with an unsent composer opens it again with its ellipse; a Send whose answer is lost, then Try again,
//     makes one thread;
//   - at 390 px a marker opens its thread in the bottom Drawer; the console stays clean.
//   node page/tests/image-notes.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/image-notes.smoke.lock node page/tests/image-notes.smoke.mjs
// Screenshots go to page/tests/out/ (image-notes-*.png).
import { copyFileSync } from "node:fs";
import { join } from "node:path";
import { vrWords } from "../src/viewer/content/image.js";
import { draftSaved, dragFrom, fixtures, launch, notOk, ok, ownKey, run, shot, sleep, startServer } from "./harness.mjs";

const SERVER = { port: 7906, tunnelPort: 7907, metrics: 7908 };
const BIG = [4096, 4096];
const PAIR = [1024, 1024];
// the point of big.png a pin goes on, in pixels
const SPOT = [1000, 2000];
// pair's red box (100 × 100 at 700, 700 on v2) and a point of the ground away from it, in picture units
const ON_BOX = [750 / 1024, 750 / 1024];
const OFF_BOX = [300 / 1024, 300 / 1024];
const UNANSWERED = "Its Send got no answer: send it again as it is, or cancel it.";

let server;
let browser;
let context;
let page;
const problems = [];
// the pictures the pages uploaded (POST /api/blobs): a note on a picture takes none
const uploads = [];

async function until(check, ms, what) {
  const end = Date.now() + ms;
  let last;
  for (;;) {
    last = await check();
    if (last === true) return;
    if (Date.now() > end) throw new Error(`${what}${last !== false && last !== undefined ? `: ${last}` : ""}`);
    await sleep(100);
  }
}

async function newPage(of = context) {
  const p = await of.newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && !(m.text().includes("Failed to load resource") && p.aborted) && problems.push(m.text()));
  p.on("request", (r) => r.method() === "POST" && new URL(r.url()).pathname === "/api/blobs" && uploads.push(r.url()));
  return p;
}

// publishes version 1 of an image asset (or its next) as Claude Code: `files` is [[role, fixture]]
function publish(slug, files) {
  const args = ["publish", slug, "--kind", "image", "--name", slug, "--as", "claude-code"];
  for (const [role, fixture] of files) {
    copyFileSync(join(fixtures(), fixture), join(server.files, fixture));
    args.push("--file", `${role}=${join(server.files, fixture)}`);
  }
  run(server.bin, args, { cwd: server.home, env: server.env });
}

const owner = (...args) => server.owner(...args);
const threadsOf = (slug, on) => owner("GET", `/api/assets/${slug}/-/threads${on ? `?on=${on}` : ""}`);
const draftsOf = async (slug) => (await owner("GET", `/api/drafts?asset=${encodeURIComponent(slug)}`)).map((d) => ({ ...d, key: ownKey(d.key) }));
const noteDrafts = async (slug) => (await draftsOf(slug)).filter((d) => /^new:.+\/\d+:(pin|rectangle):[0-9a-f-]+$/.test(d.key));

// ---- the page

const viewerBox = (p) => p.locator('[role="application"][aria-label^="2D view"]');
const panelBox = (p, label = "A") => viewerBox(p).locator(`[data-panel="${label}"]`);
const toolbar = (p) => p.getByRole("toolbar", { name: "2D viewer" });
const composer = (p) => p.getByRole("region", { name: /^New note / });
const marker = (p, n, label = "A") => panelBox(p, label).locator(`[data-pin="${n}"]`);
const liveMarks = (p, label = "A") => panelBox(p, label).locator("[data-notes] [data-shape]");

// `path` on the page's Review tab (the page keeps the tab last shown)
async function review(p, path) {
  await p.goto(server.base + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
}

async function drawn(p) {
  await p.locator('[role="application"][aria-label^="2D view"][aria-busy="false"]').waitFor({ timeout: 60_000 });
  await sleep(500);
}

// the view panel `label` shows, [x, y, w] in picture units (its data-view)
const viewOf = async (p, label = "A") => (await panelBox(p, label).getAttribute("data-view")).split(",").map(Number);

// where the point `at` ([x, y] in picture units) of a picture `pixels` ([w, h]) is on the page, as panel `label` shows
// it now
async function onPage(p, at, pixels, label = "A") {
  const [[vx, vy, vw], b] = await Promise.all([viewOf(p, label), panelBox(p, label).boundingBox()]);
  const scale = b.width / (vw * pixels[0]);
  return { x: b.x + (at[0] - vx) * pixels[0] * scale, y: b.y + (at[1] - vy) * pixels[1] * scale };
}
const middleOf = (b) => ({ x: b.x + b.width / 2, y: b.y + b.height / 2 });

// the address of `path` in a view `across` pixels of a picture `pixels` wide, centred on the pixel `at`
async function centredOn(p, path, at, pixels, across) {
  await review(p, path);
  await drawn(p);
  const b = await panelBox(p).boundingBox();
  const vw = across / pixels[0];
  const vh = (across * b.height) / b.width / pixels[1];
  const url = new URL(p.url());
  url.searchParams.set("vr", vrWords([(at[0] + 0.5) / pixels[0] - vw / 2, (at[1] + 0.5) / pixels[1] - vh / 2, vw]));
  await p.goto(url.href);
  await drawn(p);
}

// the view once a move of it has ended: OpenSeadragon eases each move in 0.4 s
const settled = () => sleep(900);

// ---- sheet: a pin, an ellipse through a zoom, Send, the marker through a pan, Conversation

async function pinAndSend() {
  await centredOn(page, "/a/sheet/v/1", SPOT, BIG, 1024);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await page.mouse.click(...Object.values(middleOf(await panelBox(page).boundingBox())));
  await composer(page).waitFor({ timeout: 5000 });
  const title = await composer(page).getByRole("heading").innerText();
  if (title !== "New note at 1000, 2000") throw new Error(`the composer's title: ${title}`);
  let draft;
  await until(
    async () => {
      [draft] = await noteDrafts("sheet");
      return Boolean(draft) || "none";
    },
    5000,
    "no pin draft on the server before typing",
  );
  const { anchor } = draft;
  const px = anchor.point.map((v, i) => Math.floor(v * BIG[i]));
  if (!draft.key.startsWith("new:sheet/1:pin:") || anchor.kind !== "image" || anchor.name !== "big.png" || px[0] !== SPOT[0] || px[1] !== SPOT[1] || draft.attachments?.length)
    throw new Error(`the pin draft: ${JSON.stringify(draft)}`);
  if (await composer(page).getByRole("img").count()) throw new Error("the composer of a note on a picture shows a picture");
  ok('Pin, then a click at big.png\'s pixel (1000, 2000): the composer "New note at 1000, 2000" and its server draft with the image anchor, before any typing, with no picture');

  // an ellipse, then a zoom: it stays on the same picture pixels
  await composer(page).getByRole("radio", { name: "Ellipse" }).click();
  const mid = middleOf(await panelBox(page).boundingBox());
  await dragFrom(page, { x: mid.x - 80, y: mid.y - 50 }, { x: mid.x + 80, y: mid.y + 50 });
  await composer(page).getByRole("radio", { name: "Ellipse" }).click();
  await until(
    async () => {
      [draft] = await noteDrafts("sheet");
      return draft?.data?.shapes?.length === 1 || JSON.stringify(draft?.data);
    },
    5000,
    "the ellipse is not in the draft",
  );
  const [shape] = draft.data.shapes;
  if (shape.type !== "ellipse" || shape.space !== "image") throw new Error(`the ellipse: ${JSON.stringify(shape)}`);
  // how far the drawn ellipse's middle is from its picture points' middle, and its width over theirs (the strokes'
  // own width round it)
  const offBy = async () => {
    const [b, from, to] = await Promise.all([liveMarks(page).first().boundingBox(), onPage(page, shape.points[0], [1, 1]), onPage(page, shape.points[1], [1, 1])]);
    const off = Math.hypot(b.x + b.width / 2 - (from.x + to.x) / 2, b.y + b.height / 2 - (from.y + to.y) / 2);
    return { off, wider: b.width - Math.abs(to.x - from.x), width: b.width };
  };
  const before = await offBy();
  await viewerBox(page).focus();
  await page.keyboard.press("1");
  await settled();
  const after = await offBy();
  if (before.off > 2 || after.off > 2 || Math.abs(before.wider) > 8 || Math.abs(after.wider) > 8)
    throw new Error(`the ellipse is off its pixels: before the zoom ${JSON.stringify(before)}, after it ${JSON.stringify(after)}`);
  if (!(after.width > before.width * 1.2)) throw new Error(`the zoom to 1:1 did not zoom in: the ellipse ${before.width} px wide, then ${after.width}`);
  ok(`an ellipse drawn in the composer is kept in picture units (space "image") and stays on its pixels through a zoom to 1:1 (its middle ${after.off.toFixed(2)} px off)`);

  // Send
  await composer(page).getByRole("textbox", { name: "Note" }).fill("A seam here");
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const [t] = await threadsOf("sheet");
  const root = t?.comments[0];
  if (!t || root.body !== "A seam here" || root.attachments.length || root.data?.shapes?.[0]?.space !== "image" || t.words !== "big.png at 1000,2000")
    throw new Error(`the thread: ${JSON.stringify(t)}`);
  if (uploads.length) throw new Error(`a note on a picture uploaded ${uploads.length} pictures`);
  await until(async () => (await noteDrafts("sheet")).length === 0, 5000, "the pin's draft stayed after Send");
  ok('Send: one thread "A seam here" with the ellipse in data.shapes (space "image"), no preview uploaded or attached, words "big.png at 1000,2000"; the draft is gone');

  // the marker through a pan
  const b = await panelBox(page).boundingBox();
  await dragFrom(page, { x: b.x + b.width / 2, y: b.y + b.height / 2 }, { x: b.x + b.width / 2 - 150, y: b.y + b.height / 2 + 90 });
  await settled();
  const [m, want] = await Promise.all([marker(page, 1).boundingBox(), onPage(page, t.anchor.point, [1, 1])]);
  const off = Math.hypot(m.x + m.width / 2 - want.x, m.y + m.height / 2 - want.y);
  if (off > 2) throw new Error(`after a pan marker 1 is ${off.toFixed(1)} px from its point`);
  await shot(page, "image-notes-pin-1440-dark");
  ok(`after a pan marker 1 is ${off.toFixed(2)} px from its point`);
  return t;
}

async function conversation(t) {
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const article = page.locator(`article[data-thread="${t.id}"]`);
  await article.waitFor();
  const crop = article.getByRole("img", { name: /crop/ });
  await until(() => crop.evaluate((img) => img.complete && img.naturalWidth > 0).catch(() => false), 30_000, "the crop did not load");
  const width = (await crop.boundingBox()).width;
  await article.locator("[data-crop-pin]").waitFor();
  await article.getByText("big.png at 1000,2000").waitFor();
  if (width > 320) throw new Error(`the crop is ${width} px wide`);
  // the pin is at the point in the crop
  const { px } = await owner("GET", `/api/threads/${t.id}/preview`);
  const [cb, pin] = await Promise.all([crop.boundingBox(), article.locator("[data-crop-pin]").boundingBox()]);
  const want = [cb.x + ((t.anchor.point[0] * BIG[0] - px[0]) / px[2]) * cb.width, cb.y + ((t.anchor.point[1] * BIG[1] - px[1]) / px[3]) * cb.height];
  const off = Math.hypot(pin.x + pin.width / 2 - want[0], pin.y + pin.height / 2 - want[1]);
  if (off > 2) throw new Error(`the crop's pin is ${off.toFixed(1)} px from its point`);
  await shot(page, "image-notes-conversation-1440-dark");
  // Go to note: Review, the note beside the viewer, at its view
  await article.getByRole("link", { name: "Go to note" }).click();
  await panelBox(page).waitFor();
  await drawn(page);
  await settled();
  await page.getByRole("complementary", { name: "Details" }).getByText("A seam here").first().waitFor({ timeout: 10_000 });
  ok(`Conversation: the crop (${Math.round(width)} px wide) with the pin over its point (${off.toFixed(1)} px), "big.png at 1000,2000"; Go to note opens it beside the viewer`);
}

async function rectangle() {
  await centredOn(page, "/a/sheet/v/1", SPOT, BIG, 1024);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  const mid = middleOf(await panelBox(page).boundingBox());
  await dragFrom(page, { x: mid.x - 100, y: mid.y - 60 }, { x: mid.x + 60, y: mid.y + 40 });
  await composer(page).waitFor({ timeout: 5000 });
  const title = await composer(page).getByRole("heading").innerText();
  if (!/^New note on \d+, \d+ – \d+, \d+$/.test(title)) throw new Error(`the rectangle's composer: ${title}`);
  await until(
    async () => {
      const [draft] = await noteDrafts("sheet");
      return (draft?.key.startsWith("new:sheet/1:rectangle:") && draft.anchor.rect?.length === 4) || JSON.stringify(draft);
    },
    5000,
    "the rectangle's draft",
  );
  await composer(page).getByRole("textbox", { name: "Note" }).fill("This patch");
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const t = (await threadsOf("sheet")).find((x) => x.comments[0].body === "This patch");
  if (!t || !/^big\.png box \d+,\d+–\d+,\d+ \(\d+×\d+ px\)$/.test(t.words)) throw new Error(`the rectangle's thread: ${JSON.stringify(t)}`);
  await panelBox(page).locator("[data-pin-layer] [data-rect-note]").first().waitFor({ timeout: 5000 });
  await shot(page, "image-notes-rectangle-1440-dark");
  ok(`a rectangle drawn in Pin mode makes a rectangle note: "${title}", words "${t.words}", its outline in the pin layer`);
}

async function keyN() {
  await centredOn(page, "/a/sheet/v/1", SPOT, BIG, 1024);
  const mid = middleOf(await panelBox(page).boundingBox());
  await page.mouse.move(mid.x + 10, mid.y + 10);
  await viewerBox(page).focus();
  await page.keyboard.press("n");
  await composer(page).waitFor({ timeout: 5000 });
  await composer(page).getByRole("button", { name: "Cancel" }).click();
  await composer(page).waitFor({ state: "detached" });
  await until(async () => (await noteDrafts("sheet")).length === 0, 5000, "Cancel left the pin's draft");
  // big.png at half the panel's width, in its middle: the panel's left edge has no picture
  await review(page, `/a/sheet/v/1?vr=${vrWords([-0.5, -0.5, 2])}`);
  await drawn(page);
  const b = await panelBox(page).boundingBox();
  await page.mouse.move(b.x + 8, b.y + b.height / 2);
  await viewerBox(page).focus();
  await page.keyboard.press("n");
  await page.getByText("Click on the picture to pin a note").waitFor({ timeout: 3000 });
  if (await composer(page).count()) throw new Error("N off the picture opened a composer");
  ok('N over the picture makes a pin (Cancel drops its draft); N off it toasts "Click on the picture to pin a note"');
}

async function reloadRestores() {
  await centredOn(page, "/a/sheet/v/1", SPOT, BIG, 1024);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  const mid = middleOf(await panelBox(page).boundingBox());
  await page.mouse.click(mid.x + 30, mid.y + 30);
  await composer(page).waitFor();
  await composer(page).getByRole("radio", { name: "Ellipse" }).click();
  await dragFrom(page, { x: mid.x - 40, y: mid.y - 40 }, { x: mid.x + 40, y: mid.y + 20 });
  await composer(page).getByRole("radio", { name: "Ellipse" }).click();
  await until(async () => (await noteDrafts("sheet"))[0]?.data?.shapes?.length === 1, 5000, "the ellipse is not in the draft");
  await page.reload();
  await composer(page).waitFor({ timeout: 15_000 });
  await drawn(page);
  await liveMarks(page).first().waitFor({ timeout: 5000 });
  if ((await liveMarks(page).first().getAttribute("data-shape")) !== "ellipse") throw new Error("the restored mark is no ellipse");
  ok("a reload with an unsent composer opens it again from the server draft, with its ellipse on the picture");
}

async function abortedSend() {
  const THREADS = (url) => url.pathname === `/api/assets/sheet/-/threads`;
  page.aborted = true;
  let sends = 0;
  await page.route(THREADS, async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    await route.fetch();
    sends++;
    return route.abort("failed");
  });
  const unanswered = draftSaved(page, (d) => d.data?.unanswered === true);
  await composer(page).getByRole("button", { name: "Send" }).click();
  await page.getByText("Couldn't send the note").waitFor({ timeout: 10_000 });
  await composer(page).getByText(UNANSWERED).waitFor({ timeout: 5000 });
  if (!(await unanswered).ok()) throw new Error("the page's save of the unanswered mark failed");
  await page.unroute(THREADS);
  page.aborted = false;
  await page.getByRole("button", { name: "Try again" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const sent = (await threadsOf("sheet")).filter((t) => /^Marks at \d+, \d+$/.test(t.comments[0].body));
  if (sends !== 1 || sent.length !== 1) throw new Error(`a Send whose answer was lost, then Try again: ${sends} sends, ${JSON.stringify(sent)}`);
  if (sent[0].comments[0].attachments.some((f) => f.role === "preview")) throw new Error("the sent note has a preview attachment");
  // the composer was restored by a reload (reloadRestores): its file role comes from its anchor, not the page's memory
  if (sent[0].fileRole !== "image" || sent[0].anchor.view?.role !== "image")
    throw new Error(`the restored note's file role: ${sent[0].fileRole}, its view's ${sent[0].anchor.view?.role}`);
  ok(`a Send whose answer is lost, then Try again, makes one thread, "${sent[0].comments[0].body}", on the file role image after a reload, with no preview`);
}

// ---- pair: Outdated, Notes, panel B

async function outdated() {
  const note = (point, body) => owner("POST", "/api/assets/pair/-/threads", { version: 1, fileRole: "image", anchor: { kind: "image", name: "v1.png", point }, body });
  const onBox = await note(ON_BOX, "On the box's place");
  const elsewhere = await note(OFF_BOX, "Elsewhere");
  const resolved = await note([0.1, 0.9], "Resolved one");
  await owner("PATCH", `/api/threads/${resolved.id}`, { resolved: true });
  await until(
    async () => {
      const list = await threadsOf("pair", 2);
      const of = (id) => list.find((t) => t.id === id)?.placement;
      return (of(onBox.id) === "outdated" && of(elsewhere.id) === "current") || JSON.stringify(list.map((t) => t.placement));
    },
    120_000,
    "the notes are not placed on v2",
  );
  await review(page, "/a/pair/v/2");
  await drawn(page);
  await marker(page, 2).waitFor({ timeout: 5000 });
  if ((await marker(page, 1).count()) || (await marker(page, 3).count())) throw new Error("an outdated or resolved pin shows with Notes off");
  await toolbar(page).getByRole("button", { name: "Notes" }).click();
  await marker(page, 1).waitFor({ timeout: 5000 });
  await marker(page, 3).waitFor({ timeout: 5000 });
  await shot(page, "image-notes-outdated-1440-dark");
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const article = page.locator(`article[data-thread="${onBox.id}"]`);
  await article.getByText("Outdated").waitFor({ timeout: 5000 });
  if (await page.locator(`article[data-thread="${elsewhere.id}"]`).getByText("Outdated").count()) throw new Error("the note elsewhere is listed Outdated");
  ok("on pair v2 the note on the box's place is hidden and listed Outdated, the one elsewhere shows; Notes shows the outdated and the resolved ones");
}

async function panelB() {
  await review(page, "/a/pair/v/2?panels=2&p2=pair~1~image~~v1.png");
  await drawn(page);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  const at = await onPage(page, [0.6, 0.2], [1, 1], "B");
  await page.mouse.click(at.x, at.y);
  await composer(page).waitFor({ timeout: 5000 });
  await composer(page).getByRole("textbox", { name: "Note" }).fill("On B");
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const t = (await threadsOf("pair")).find((x) => x.comments[0].body === "On B");
  if (t?.version !== 1 || t.anchor.name !== "v1.png" || t.anchor.page?.version !== 2) throw new Error(`the pin made in panel B: ${JSON.stringify(t)}`);
  ok("a pin made in compare panel B lands on B's version (v1), its anchor naming the page's version");
}

async function phone() {
  const phoneContext = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true });
  const p = await newPage(phoneContext);
  // zoomed in on the note, so the notes near it stand apart
  await centredOn(p, "/a/sheet/v/1", SPOT, BIG, 256);
  // the marker where the page shows it, at the top of the page (a click that scrolls it in puts it under the sticky
  // header)
  await p.evaluate(() => scrollTo(0, 0));
  const m = await marker(p, 1).boundingBox();
  await p.mouse.click(m.x + m.width / 2, m.y + m.height / 2);
  const drawer = p.getByRole("dialog");
  await drawer.waitFor({ timeout: 5000 });
  await drawer.getByText("A seam here").waitFor();
  await sleep(600);
  const b = await drawer.boundingBox();
  if (Math.abs(b.y + b.height - 844) > 1 || !(b.y > 100)) throw new Error(`the drawer is at ${JSON.stringify(b)}`);
  if (await p.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  await shot(p, "image-notes-drawer-390-dark");
  await phoneContext.close();
  ok("at 390 px a marker opens its thread in the bottom Drawer");
}

try {
  server = await startServer("image-notes", SERVER);
  publish("sheet", [["image", "big.png"]]);
  publish("pair", [["image", "v1.png"]]);
  publish("pair", [["image", "v2.png"]]);
  for (let until = Date.now() + 120_000; ; await sleep(500)) {
    const { files } = await owner("GET", "/api/assets/sheet/-/versions/1");
    if (files[0].tiles?.state === "done") break;
    if (Date.now() > until) throw new Error(`big.png's tiles: ${JSON.stringify(files[0].tiles)}`);
  }
  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();
  const t = await pinAndSend();
  await conversation(t);
  await rectangle();
  await keyN();
  await reloadRestores();
  await abortedSend();
  await outdated();
  await panelB();
  await phone();
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(`${e.message}${problems.length ? ` (the console: ${problems.join(" | ")})` : ""}`);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
