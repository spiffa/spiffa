// Screenshot with marks in the 3D viewer (ui-spec.md section 18, "Screenshot" and "Pins") in headless Chromium, drawing
// WebGL2 on SwiftShader, against a seeded server of its own: box (v1 and v2, both box.glb).
//   node page/tests/screenshot.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/screenshot.smoke.lock node page/tests/screenshot.smoke.mjs
// Screenshots go to page/tests/out/.
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { BLANK, draftSaved, dragFrom, dropDraftDeletes, fixtures, launch, notOk, OUT, ok, ownKey, pngInfo, project, seedModel, sharp, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, so there is no tunnel
const PORT = 7775;
const TUNNEL_PORT = 7776;
const METRICS = 7777;
const BASE = `http://127.0.0.1:${PORT}`;

let server;
let browser;
let context;
let page;
const problems = [];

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

async function newPage(options = {}) {
  const p = await (options.context ?? context).newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && !(m.text().includes("Failed to load resource") && p.aborted) && problems.push(m.text()));
  return p;
}

const owner = (...args) => server.owner(...args);
const threadsOf = (slug) => owner("GET", `/api/assets/${slug}/-/threads`);
const shotDrafts = async (slug) => (await owner("GET", `/api/drafts?asset=${slug}`)).map((d) => ({ ...d, key: ownKey(d.key) })).filter((d) => /^new:.+\/\d+:screenshot:[0-9a-f-]+$/.test(d.key));
const blob = async (hash) => Buffer.from(await (await fetch(`${BASE}/api/blobs/${hash}`)).arrayBuffer());

// the viewer's canvas box, a panel and its canvas, the toolbar; the Screenshot overlay, its picture, its tools, the
// marks it shows
const viewerBox = (p) => p.getByRole("application", { name: /^3D view/ });
const panel = (p, label = "A") => viewerBox(p).locator(`[data-panel="${label}"]`);
const canvasOf = (p, label = "A") => panel(p, label).locator("canvas").first();
const toolbar = (p) => p.getByRole("toolbar", { name: "3D viewer" });
const overlay = (p) => p.getByRole("dialog", { name: "Screenshot" });
const picture = (p) => overlay(p).getByRole("img", { name: "The screenshot" });
const tool = (p, name) => overlay(p).getByRole("radio", { name });
const shotPin = (p, n) => overlay(p).locator(`[data-shot-pin="${n}"]`);
const marker = (p, n, label = "A") => panel(p, label).locator(`[data-pin="${n}"]`);

async function review(p, path) {
  await p.goto(BASE + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
}

async function drawn(p, what = p.url()) {
  await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await p.evaluate(() => window.spiffaViewer.ready());
  const { spread } = await pngInfo(await viewerBox(p).screenshot());
  if (!(spread > BLANK)) throw new Error(`${what}: the viewer is blank (grey levels spread ${spread.toFixed(2)})`);
}

// Screenshot, then the overlay with its picture loaded: answers the picture's natural size
async function openShot(p) {
  await toolbar(p).getByRole("button", { name: "Screenshot" }).click();
  await overlay(p).waitFor({ timeout: 10_000 });
  return loaded(p);
}
async function loaded(p) {
  await until(() => picture(p).evaluate((img) => img.complete && img.naturalWidth > 0), 20_000, "the Screenshot's picture did not load");
  return picture(p).evaluate((img) => [img.naturalWidth, img.naturalHeight]);
}

// a point of the overlay's picture, as fractions of its width and height, on the page
async function onPicture(p, fx, fy) {
  const b = await picture(p).boundingBox();
  return { x: b.x + b.width * fx, y: b.y + b.height * fy };
}

// the one Screenshot draft of an asset on the server, once `check(draft)` holds; with `before` (the keys of the drafts
// there before the case took its Screenshot), the one made since
async function draftWhen(slug, check, what, before = new Set()) {
  let draft;
  await until(
    async () => {
      const list = (await shotDrafts(slug)).filter((d) => !before.has(d.key));
      draft = list[0];
      return (list.length === 1 && check(draft)) || JSON.stringify(list);
    },
    10_000,
    what,
  );
  return draft;
}

// the keys of an asset's Screenshot drafts on the server now, which a case's own draft is not among
const draftKeys = async (slug) => new Set((await shotDrafts(slug)).map((d) => d.key));

// fails on a draft of `before` still on the server: one of an earlier case, such as a sent Screenshot's draft, which
// the server removes in the write that makes its thread even when the page went to another address right after Send
async function leftOver(slug, before, what) {
  const left = (await shotDrafts(slug)).filter((x) => before.has(x.key));
  if (left.length) throw new Error(`${what}: Screenshot drafts of an earlier case are still on the server: ${JSON.stringify(left)}`);
}

// how many pixels of a region of a PNG ({left, top, width, height}) are within 12 levels of `rgb` on each channel
async function pixelsOf(png, region, rgb) {
  const { data, info } = await sharp(png).extract(region).removeAlpha().raw().toBuffer({ resolveWithObject: true });
  let n = 0;
  for (let i = 0; i < info.width * info.height * 3; i += 3) if (rgb.every((v, c) => Math.abs(data[i + c] - v) <= 12)) n++;
  return n;
}

// a token's colour on the page as [r, g, b]
const tokenRgb = (p, name) =>
  p.evaluate((token) => {
    const probe = document.createElement("span");
    probe.style.color = `var(${token})`;
    document.body.append(probe);
    const ctx = new OffscreenCanvas(1, 1).getContext("2d");
    ctx.fillStyle = getComputedStyle(probe).color;
    probe.remove();
    ctx.fillRect(0, 0, 1, 1);
    return [...ctx.getImageData(0, 0, 1, 1).data.slice(0, 3)];
  }, name);

// ---- box v1: the overlay, pins and a stroke, Undo, a reload, a Send whose answer is lost, the markers

let clean;

async function overlayPicture() {
  await review(page, "/a/box/v/1");
  await drawn(page);
  const [width, height] = await openShot(page);
  if (width < 1400) throw new Error(`the Screenshot's picture is ${width} × ${height}`);
  const draft = await draftWhen("box", (d) => d.attachments?.length === 1, "no Screenshot draft with its clean picture on the server");
  const [file] = draft.attachments;
  const { anchor } = draft;
  const slot = await panel(page).evaluate((el) => [el.clientWidth, el.clientHeight]);
  if (
    !draft.key.startsWith("new:box/1:screenshot:") ||
    file.role !== "screenshot" ||
    file.meta?.clean !== true ||
    anchor.kind !== "model" ||
    JSON.stringify(anchor.screenshot) !==
      JSON.stringify({ image: [width, height], panels: [{ label: "A · v1", asset: "box", version: 1, role: "model", profile: "three" }] }) ||
    anchor.camera.projection !== "perspective" ||
    JSON.stringify(anchor.view.size) !== JSON.stringify(slot) ||
    "pin" in anchor
  )
    throw new Error(`the Screenshot draft: ${JSON.stringify(draft)}`);
  const info = await pngInfo(await blob(file.hash));
  if (info.width !== width || info.height !== height || !(info.spread > BLANK)) throw new Error(`the clean picture stored: ${JSON.stringify(info)}`);
  clean = { hash: file.hash, width, height };
  ok(
    `Screenshot opens the overlay with a ${width} × ${height} picture of panel A; its server draft ${draft.key.slice(0, 26)}… holds the anchor and the clean picture`,
  );
}

async function pinsAndStroke() {
  await tool(page, "Pin").click();
  const middle = await onPicture(page, 0.5, 0.5);
  await page.mouse.click(middle.x, middle.y);
  await overlay(page).getByRole("textbox", { name: "Pin 1" }).fill("the lid");
  const beside = await onPicture(page, 0.53, 0.55);
  await page.mouse.click(beside.x, beside.y);
  await overlay(page).getByRole("textbox", { name: "Pin 2" }).fill("the corner");
  await tool(page, "Freehand").click();
  await dragFrom(page, await onPicture(page, 0.1, 0.8), await onPicture(page, 0.3, 0.86));
  await overlay(page).locator('[data-shape="freehand"]').waitFor({ timeout: 3000 });
  const marked = await draftWhen(
    "box",
    (d) => d.data?.pins?.length === 2 && d.data.shapes?.length === 1 && d.data.pins[1].text === "the corner",
    "the draft does not hold the two pins and the stroke",
  );
  const [one, two] = marked.data.pins;
  if (
    one.n !== 1 ||
    two.n !== 2 ||
    one.panel !== 0 ||
    one.pin?.mesh !== "box" ||
    two.pin?.mesh !== "box" ||
    one.text !== "the lid" ||
    Math.hypot(one.screen[0] - clean.width / 2, one.screen[1] - clean.height / 2) > 3 ||
    marked.data.shapes[0].type !== "freehand"
  )
    throw new Error(`the draft's marks: ${JSON.stringify(marked.data)}`);
  await shot(page, "screenshot-overlay-1440-dark");
  await overlay(page).getByRole("button", { name: "Undo" }).click();
  await draftWhen("box", (d) => d.data?.pins?.length === 2 && d.data.shapes?.length === 0, "Undo did not drop the stroke");
  if (await overlay(page).locator('[data-shape="freehand"]').count()) throw new Error("the stroke still shows after Undo");
  ok("Pin, twice on the box: pins 1 and 2 with their texts, each on panel 0 with a hit on mesh box; a freehand stroke; Undo drops the stroke, the last mark");
}

async function reloadRestores() {
  await page.reload();
  await overlay(page).waitFor({ timeout: 15_000 });
  await loaded(page);
  await shotPin(page, 1).waitFor();
  await shotPin(page, 2).waitFor();
  const texts = [
    await overlay(page).getByRole("textbox", { name: "Pin 1" }).inputValue(),
    await overlay(page).getByRole("textbox", { name: "Pin 2" }).inputValue(),
  ];
  if (texts.join("|") !== "the lid|the corner") throw new Error(`after a reload the pins say ${JSON.stringify(texts)}`);
  ok("a reload before Send opens the overlay again from the server draft, with its picture and both pins and their texts");
}

async function abortedSend() {
  const THREADS = (url) => url.pathname === `/api/assets/box/-/threads`;
  const [draft] = await shotDrafts("box");
  // the request reaches the server, its answer is lost on the way back
  page.aborted = true;
  await page.route(THREADS, async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    await route.fetch();
    return route.abort("failed");
  });
  const unanswered = draftSaved(page, (d) => d.data?.unanswered === true);
  await overlay(page).getByRole("button", { name: "Send" }).click();
  await page.getByText("Couldn't send the screenshot").waitFor({ timeout: 15_000 });
  if (!(await overlay(page).isVisible())) throw new Error("a Send without an answer closed the overlay");
  // the page's save of the draft's unanswered mark (500 ms after Send) and the write that made the thread have both
  // landed, in either order: the server holds no draft of the sent Screenshot, as it dropped the save if it came last
  if (!(await unanswered).ok()) throw new Error("the page's save of the unanswered mark failed");
  const kept = await shotDrafts("box");
  if (kept.length) throw new Error(`the draft of a Screenshot whose Send made its thread is on the server: ${JSON.stringify(kept)}`);
  await page.unroute(THREADS);
  await page.getByRole("button", { name: "Try again" }).click();
  await overlay(page).waitFor({ state: "detached", timeout: 15_000 });
  page.aborted = false;
  const threads = await threadsOf("box");
  const [t] = threads;
  const root = t?.comments[0];
  const [file] = root?.attachments ?? [];
  if (threads.length !== 1 || t.version !== 1 || root.attachments.length !== 1 || file.role !== "screenshot" || file.mime !== "image/png")
    throw new Error(`a Send whose answer was lost, then Try again: ${JSON.stringify(threads)}`);
  const png = await blob(file.hash);
  mkdirSync(OUT, { recursive: true });
  writeFileSync(join(OUT, "screenshot-sent-1440-dark.png"), png);
  const info = await pngInfo(png);
  const { pins, shapes, ...rest } = root.data;
  if (
    info.width < 1400 ||
    info.width !== clean.width ||
    root.body !== "1. the lid\n2. the corner" ||
    pins.length !== 2 ||
    pins[0].pin.mesh !== "box" ||
    pins[0].panel !== 0 ||
    shapes.length !== 0 ||
    Object.keys(rest).length ||
    JSON.stringify(t.anchor.screenshot) !== JSON.stringify(draft.anchor.screenshot)
  )
    throw new Error(`the thread: ${JSON.stringify(t)}, its picture ${JSON.stringify(info)}`);
  // pin 1 is burned in where it was put: the picture there is not the clean one
  const [x, y] = pins[0].screen;
  const around = { left: Math.round(x) - 20, top: Math.round(y) - 20, width: 40, height: 40 };
  const raw = async (bytes) => (await sharp(bytes).extract(around).removeAlpha().raw().toBuffer()).toJSON().data;
  const [marked, before] = await Promise.all([raw(png), raw(await blob(clean.hash))]);
  const apart = marked.filter((v, i) => Math.abs(v - before[i]) > 30).length / marked.length;
  if (!(apart > 0.3)) throw new Error(`around pin 1 the sent picture differs from the clean one at ${(apart * 100).toFixed(1)} % of its values`);
  await until(async () => (await shotDrafts("box")).length === 0, 5000, "the sent Screenshot's draft stayed");
  ok(
    `Send, its answer lost, then Try again: one thread, "1. the lid / 2. the corner", its ${info.width} × ${info.height} PNG with pin 1 burned in (${(apart * 100).toFixed(0)} % of the values around it differ from the clean picture), pins[0].pin.mesh box on panel 0; the draft is gone`,
  );
  return t;
}

async function markers(t) {
  const { pins } = t.comments[0].data;
  const c = await canvasOf(page).boundingBox();
  for (const p of pins) {
    const m = marker(page, `1.${p.n}`);
    await m.waitFor({ timeout: 10_000 });
    const b = await m.boundingBox();
    const at = project(t.anchor.camera, p.pin.point, c);
    const off = Math.hypot(b.x + b.width / 2 - (c.x + at.x), b.y + b.height / 2 - (c.y + at.y));
    if (!(off <= 2)) throw new Error(`marker 1.${p.n} is ${off.toFixed(2)} px from where the camera puts its pin`);
  }
  await marker(page, "1.1").click();
  await page.getByRole("complementary", { name: "Details" }).locator(`[data-thread="${t.id}"]`).waitFor({ timeout: 5000 });
  ok("after Send the markers 1.1 and 1.2 sit within 2 px of their pins' projections on panel A, and 1.1 opens the thread beside the viewer");
}

async function cancelAndMarksOnly() {
  await openShot(page);
  await draftWhen("box", () => true, "no Screenshot draft");
  await page.keyboard.press("Escape");
  await overlay(page).waitFor({ state: "detached", timeout: 5000 });
  await until(async () => (await shotDrafts("box")).length === 0, 5000, "Esc left the Screenshot's draft");
  await openShot(page);
  await tool(page, "Freehand").click();
  await dragFrom(page, await onPicture(page, 0.2, 0.2), await onPicture(page, 0.35, 0.3));
  await overlay(page).locator('[data-shape="freehand"]').waitFor({ timeout: 3000 });
  // Ctrl+Enter in the note sends, as its hint says
  await overlay(page).getByRole("textbox", { name: "Note" }).focus();
  await page.keyboard.press("Control+Enter");
  await overlay(page).waitFor({ state: "detached", timeout: 15_000 });
  const sent = (await threadsOf("box")).at(-1);
  if (sent.comments[0].body !== "Screenshot with marks" || sent.comments[0].data.pins.length !== 0 || sent.comments[0].data.shapes.length !== 1)
    throw new Error(`a Screenshot with one stroke: ${JSON.stringify(sent)}`);
  await until(async () => (await shotDrafts("box")).length === 0, 5000, "the sent Screenshot's draft stayed");
  ok('Esc closes the overlay and drops its draft; a Screenshot with one stroke, no pins and no text, sent with Ctrl+Enter, says "Screenshot with marks"');
}

// ---- box v2 beside v1: two panels, their labels, a pin on panel B and its marker there

async function twoPanels() {
  seedModel(server, "box", { model: join(fixtures(), "box.glb") });
  await review(page, "/a/box/v/2?panels=2&p2=box~1~model~three");
  await drawn(page);
  const [width, height] = await openShot(page);
  const draft = await draftWhen("box", (d) => d.attachments?.length === 1, "no Screenshot draft on box v2");
  const slot = await panel(page, "B").evaluate((el) => el.clientWidth);
  const panels = draft.anchor.screenshot.panels;
  if (!draft.key.startsWith("new:box/2:screenshot:") || width < 1400 || panels.map((x) => `${x.label}:${x.version}`).join(" ") !== "A · v2:2 B · v1:1")
    throw new Error(`a Screenshot of 2 panels: ${width} × ${height}, ${JSON.stringify(draft.anchor)}, a panel ${slot} px wide`);
  // the labels are burned in at each panel's top left, in the panel headers' Chip colour; a picture of 1 panel has none
  const chip = await tokenRgb(page, "--default");
  const corner = (left) => ({ left, top: 0, width: Math.round(width / 8), height: Math.round(height / 12) });
  const two = await blob(draft.attachments[0].hash);
  writeFileSync(join(OUT, "screenshot-two-panels-1440-dark.png"), two);
  const [a, b, none] = await Promise.all([
    pixelsOf(two, corner(0), chip),
    pixelsOf(two, corner(width / 2), chip),
    pixelsOf(await blob(clean.hash), corner(0), chip),
  ]);
  if (!(a > 200 && b > 200 && none < 20)) throw new Error(`label-coloured pixels: panel A ${a}, panel B ${b}, a picture of 1 panel ${none}`);
  // a pin on panel B's box is on panel 1, the screenshot's second
  await tool(page, "Pin").click();
  const onB = await onPicture(page, 0.75, 0.5);
  await page.mouse.click(onB.x, onB.y);
  await draftWhen("box", (d) => d.data?.pins?.length === 1, "the pin on panel B is not in the draft");
  const [pin] = (await shotDrafts("box"))[0].data.pins;
  if (pin.panel !== 1 || pin.pin?.mesh !== "box") throw new Error(`the pin on panel B: ${JSON.stringify(pin)}`);
  await shot(page, "screenshot-overlay-two-panels-1440-dark");
  await overlay(page).getByRole("button", { name: "Send" }).click();
  await overlay(page).waitFor({ state: "detached", timeout: 15_000 });
  const t = (await threadsOf("box")).at(-1);
  const n = (await threadsOf("box")).filter((x) => x.anchor?.kind === "model").length;
  if (t.version !== 2 || t.comments[0].body !== "Screenshot with 1 pin" || t.comments[0].data.pins[0].panel !== 1)
    throw new Error(`the Screenshot of 2 panels sent: ${JSON.stringify(t)}`);
  // its marker is on panel B, which shows its pin's version; the first Screenshot's, on v1, there too, and neither on A
  await marker(page, `${n}.1`, "B").waitFor({ timeout: 10_000 });
  await marker(page, "1.1", "B").waitFor({ timeout: 5000 });
  if ((await panel(page, "A").locator("[data-pin]").count()) !== 0) throw new Error(`panel A (v2) shows the pins of panel B's version`);
  ok(
    `2 panels: a ${width} × ${height} picture with the labels "A · v2" and "B · v1" burned in (${a} and ${b} pixels of the label colour, ${none} in a picture of 1 panel); a pin on panel B is panel 1 with a hit on box; sent "Screenshot with 1 pin" on v2, its marker ${n}.1 on panel B with 1.1, none on panel A`,
  );
}

// ---- Send, then the same address at once: the server removes the sent Screenshot's draft with its thread

// The page goes to the same address right after Send's answer, while its own delete of the draft waits its 500 ms, and
// that delete never lands (harness.mjs dropDraftDeletes): the draft is gone from the server all the same, and the
// overlay does not open again on that version.
async function sendThenLeave() {
  await review(page, "/a/box/v/2");
  await drawn(page);
  const before = await draftKeys("box");
  await openShot(page);
  const own = await draftWhen("box", (d) => d.key.startsWith("new:box/2:screenshot:") && d.attachments?.length === 1, "no Screenshot draft on box v2", before);
  await tool(page, "Pin").click();
  const middle = await onPicture(page, 0.5, 0.5);
  await page.mouse.click(middle.x, middle.y);
  await draftWhen("box", (d) => d.key === own.key && d.data?.pins?.length === 1, "the pin is not in the Screenshot's draft", before);
  const threads = (await threadsOf("box")).length;
  await dropDraftDeletes(page);
  await overlay(page).getByRole("button", { name: "Send" }).click();
  await overlay(page).waitFor({ state: "detached", timeout: 15_000 });
  const read = page.waitForResponse((r) => r.url().startsWith(`${BASE}/api/drafts?asset=box`));
  await review(page, "/a/box/v/2");
  await read;
  const sent = await threadsOf("box");
  if (sent.length !== threads + 1 || sent.at(-1).comments[0].body !== "Screenshot with 1 pin") throw new Error(`the Screenshot sent: ${JSON.stringify(sent.at(-1))}`);
  const left = (await shotDrafts("box")).filter((d) => d.key === own.key);
  if (left.length) throw new Error(`the sent Screenshot's draft outlived its Send: ${JSON.stringify(left)}`);
  await drawn(page, "box v2 right after Send");
  await sleep(500);
  if (await overlay(page).count()) throw new Error("the sent Screenshot's overlay opened again");
  ok("Send, then the same address at once, the page's delete of the draft dropped: one thread, its draft gone from the server, and the overlay does not open again");
}

// ---- the turntable on: Screenshot stops it where the camera is, so a pin in the overlay hits the model

async function turntable() {
  await review(page, "/a/box/v/1?turn=1");
  await drawn(page);
  // the camera turns a while
  await sleep(600);
  // this case's draft is the one its Screenshot makes on box v1
  const before = await draftKeys("box");
  await openShot(page);
  const own = await draftWhen(
    "box",
    (d) => d.key.startsWith("new:box/1:screenshot:") && d.attachments?.length === 1,
    "no Screenshot draft with the turntable on",
    before,
  );
  if (new URL(page.url()).searchParams.has("turn")) throw new Error(`the turntable turns on after Screenshot: ${page.url()}`);
  await tool(page, "Pin").click();
  const middle = await onPicture(page, 0.5, 0.5);
  await page.mouse.click(middle.x, middle.y);
  const draft = await draftWhen("box", (d) => d.key === own.key && d.data?.pins?.length === 1, "no pin in the Screenshot taken with the turntable on", before);
  const [pin] = draft.data.pins;
  if (pin.pin?.mesh !== "box") throw new Error(`a pin on the box in a Screenshot taken with the turntable on: ${JSON.stringify(pin)}`);
  await overlay(page).getByRole("button", { name: "Cancel" }).click();
  await overlay(page).waitFor({ state: "detached", timeout: 5000 });
  await until(async () => !(await draftKeys("box")).has(own.key), 5000, "Cancel left the Screenshot's draft");
  await leftOver("box", before, "with the turntable on");
  ok("Screenshot with the turntable on stops it (turn leaves the address), and a pin on the box in its overlay hits the box");
}

// ---- the phone: the overlay at 390 px, its pins below the picture

async function phone() {
  const small = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true });
  const p = await newPage({ context: small });
  await review(p, "/a/box/v/1");
  await drawn(p, "at 390 px");
  const before = await draftKeys("box");
  const [width, height] = await openShot(p);
  const own = await draftWhen("box", (d) => d.key.startsWith("new:box/1:screenshot:"), "no Screenshot draft at 390 px", before);
  if (Math.max(width, height) < 1400 || width < 700) throw new Error(`the phone's Screenshot is ${width} × ${height}`);
  await tool(p, "Pin").click();
  const middle = await onPicture(p, 0.5, 0.5);
  await p.mouse.click(middle.x, middle.y);
  const field = overlay(p).getByRole("textbox", { name: "Pin 1" });
  await field.waitFor();
  const [pictureBox, fieldBox] = [await picture(p).boundingBox(), await field.boundingBox()];
  if (!(fieldBox.y >= pictureBox.y + pictureBox.height))
    throw new Error(`at 390 px the pin's field is at ${fieldBox.y}, the picture ends at ${pictureBox.y + pictureBox.height}`);
  await shot(p, "screenshot-overlay-390-dark");
  await overlay(p).getByRole("button", { name: "Cancel" }).click();
  await overlay(p).waitFor({ state: "detached", timeout: 5000 });
  await until(async () => !(await draftKeys("box")).has(own.key), 5000, "Cancel left the Screenshot's draft");
  await leftOver("box", before, "at 390 px");
  await small.close();
  ok(`at 390 px the overlay shows a ${width} × ${height} picture, the pins listed under it; Cancel drops the draft`);
}

try {
  server = await startServer("screenshot-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  seedModel(server, "box", { model: join(fixtures(), "box.glb") }, { name: "Box" });

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();

  await overlayPicture();
  await pinsAndStroke();
  await reloadRestores();
  const t = await abortedSend();
  await markers(t);
  await cancelAndMarksOnly();
  await twoPanels();
  await sendThenLeave();
  await turntable();
  await phone();

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
