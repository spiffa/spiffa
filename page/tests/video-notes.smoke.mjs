// Notes on video (ui-spec.md section 33, Notes, Touch and Conversation for video threads) in headless Chromium
// against a server of its own, on the media fixtures (each frame carries its number in its pixels): clip-01 (v1
// count-24.mp4, 96 frames at 24 fps, then v2 count-24-trim.mp4, its first 12 frames cut) and clip-02 (v1 count-24.mp4,
// then v2 count-24-edit.mp4, frame 30 inverted):
//   - N at frame 24 over the frame's centre: the composer "New note on 00:01.000 · frame 24", and its server draft
//     before any typing, with no picture taken or uploaded;
//   - an arrow drawn in the composer is in data.shapes with space "frame" and stays on the frame's points after a
//     resize;
//   - Send: a thread whose words read "00:01.000 (frame 24 at 24 fps), at 50%, 50% on its video file", a marker on the
//     timeline at frame 24, and the pin on the frame at frame 24 only; its draft is gone;
//   - a drag in Pin mode makes a rectangle note (anchor.rect), its outline on the frame;
//   - I at 24, O at 47, then N: frames [24, 47], "New note on 00:01.000–00:01.958", and the marker's bar spans them;
//   - a reload before Send restores the composer with its arrow; a Send whose answer is lost, then Try again, makes one
//     thread;
//   - Screenshot: a PNG at least 1400 px on its long side, its pin {frame, point}; in a comparison (?vs=) two panels
//     {label, asset, version, role, name, rect}, labelled A · v2 and B · v1;
//   - on clip-01 v2 a note made on v1's frame 40 shows at frame 28 with the moved ring, not at 40; on clip-02 v2 a note
//     on frame 30 is listed Outdated, beside the viewer and in Conversation;
//   - Conversation shows the range note's frame picture (the server's video-frame, at most 320 px wide) with its pin
//     over it, and Play this range opens Review playing 24–47 in a loop; on clip-03, a video and a reference video, a
//     note on the reference (its anchor names no file, the role holding one) plays the reference (?file=);
//   - at 390 px a marker opens its thread in the bottom Drawer;
//   - touch, 390 px with isMobile and hasTouch: with Pin on, a tap opens the composer for a point within 2 % of it and
//     a one-finger drag makes a rectangle; with Pin off a tap plays and makes no note;
//   - the console stays clean.
//   node page/tests/video-notes.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/video-notes.smoke.lock node page/tests/video-notes.smoke.mjs
// Screenshots go to page/tests/out/ (video-notes-*.png).
import { join } from "node:path";
import { draftSaved, dragFrom, frameNumberOf, launch, mediaFixtures, notOk, ok, ownKey, pngInfo, seedMedia, shot, sleep, startServer } from "./harness.mjs";

const PORTS = { port: 8009, tunnelPort: 8010, metrics: 8011 };
const CANVAS = "canvas[data-frame]";
const BOX = "[data-video-box]";
const TIME = "[data-video-time]";
const FRAME = [320, 180];
const COUNT = 96;
const UNANSWERED = "Its Send got no answer: send it again as it is, or cancel it.";

let server;
let browser;
let context;
let page;
const problems = [];
// the pictures the pages uploaded (POST /api/blobs) outside a Screenshot: a note on a video takes none
const uploads = [];

async function until(check, ms, what) {
  const end = Date.now() + ms;
  let last;
  for (;;) {
    last = await check();
    if (last === true) return;
    if (Date.now() > end) throw new Error(`${what}${last !== false && last !== undefined ? `: ${last}` : ""}`);
    await sleep(150);
  }
}

async function newPage(of = context) {
  const p = await of.newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && !(m.text().includes("Failed to load resource") && p.aborted) && problems.push(m.text()));
  p.on("request", (r) => r.method() === "POST" && new URL(r.url()).pathname === "/api/blobs" && !p.shooting && uploads.push(r.url()));
  return p;
}

const owner = (...args) => server.owner(...args);
const threadsOf = (slug, on) => owner("GET", `/api/assets/${slug}/-/threads${on ? `?on=${on}` : ""}`);
const noteDrafts = async (slug, kinds = "pin|rectangle") =>
  (await owner("GET", `/api/drafts?asset=${encodeURIComponent(slug)}`)).map((d) => ({ ...d, key: ownKey(d.key) })).filter((d) => new RegExp(`^new:.+/\\d+:(${kinds}):[0-9a-f-]+$`).test(d.key));
const composer = (p) => p.getByRole("region", { name: /^New note / });
const marker = (p, n) => p.locator(`[data-video-markers] [data-marker="${n}"]`);
const pinOf = (p, n, side = "") => p.locator(`${side}${BOX} [data-pin="${n}"]`);

// `path` opened in `p` on its Review tab, once its first exact frame is drawn
async function open(p, path) {
  await p.goto(server.base + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
  await p.waitForFunction(() => window.__spiffaVideo, null, { timeout: 30_000 });
  await p.evaluate(() => window.__spiffaVideo.ready());
}

// frame n shown (the test hook) and read from panel A's canvas, the viewer at it: the number it carries is `reads`
// (count-24-trim.mp4's frame n carries n + 12)
async function showFrame(p, n, reads = n) {
  await p.evaluate((f) => window.__spiffaVideo.show(f), n);
  await p.waitForFunction(
    ([time, canvas, f]) => {
      const c = document.querySelector(canvas);
      return document.querySelector(time)?.dataset.frame === String(f) && c && !c.hidden && c.dataset.frame === String(f);
    },
    [TIME, CANVAS, n],
    { timeout: 10_000 },
  );
  const read = await frameNumberOf(p, `${BOX} >> nth=0 >> ${CANVAS}`);
  if (read !== reads) throw new Error(`frame ${n} shown, the canvas reads ${read}`);
}

// where the point `at` ([x, y], 0–1 of the frame) is on the page, as the first frame area (or `box`) letterboxes it
async function onFrame(p, at, box = p.locator(BOX).first()) {
  const b = await box.boundingBox();
  const scale = Math.min(b.width / FRAME[0], b.height / FRAME[1]);
  const [left, top] = [(b.width - FRAME[0] * scale) / 2, (b.height - FRAME[1] * scale) / 2];
  return { x: b.x + left + at[0] * FRAME[0] * scale, y: b.y + top + at[1] * FRAME[1] * scale };
}

// the first draft of `slug`'s notes of `kinds` once one is there whose anchor passes `check`
async function draftWith(slug, check, what, kinds) {
  let found;
  await until(
    async () => {
      found = (await noteDrafts(slug, kinds)).find((d) => check(d));
      return Boolean(found) || "none";
    },
    5000,
    what,
  );
  return found;
}

// an arrow dragged on the frame from `from` to `to` (0–1 of the frame) with the composer's Arrow tool
async function arrow(p, from, to) {
  await composer(p).getByRole("radio", { name: "Arrow" }).click();
  await dragFrom(p, await onFrame(p, from), await onFrame(p, to));
  await composer(p).getByRole("radio", { name: "Arrow" }).click();
}

// the drawn arrow's line, [[x0, y0], [x1, y1]] on the page, from its path's d (M x0,y0 L x1,y1 …) in the notes layer
async function arrowLine(p) {
  const path = p.locator(`${BOX} [data-notes] [data-shape="arrow"] path`).last();
  const [d, box] = await Promise.all([path.getAttribute("d"), p.locator(`${BOX} [data-notes]`).first().boundingBox()]);
  const [, x0, y0, x1, y1] = d.match(/^M([-\d.e]+),([-\d.e]+)L([-\d.e]+),([-\d.e]+)/).map(Number);
  return [
    [box.x + x0, box.y + y0],
    [box.x + x1, box.y + y1],
  ];
}

// ---- clip-01 v1: N, an arrow through a resize, Send, the marker and the pin

async function pinWithN() {
  await open(page, "/a/clip-01/v/1");
  await showFrame(page, 24);
  const middle = await onFrame(page, [0.5, 0.5]);
  await page.mouse.move(middle.x, middle.y);
  await page.locator(BOX).focus();
  await page.keyboard.press("n");
  await composer(page).waitFor({ timeout: 5000 });
  const title = await composer(page).getByRole("heading").innerText();
  if (title !== "New note on 00:01.000 · frame 24") throw new Error(`the composer's title: ${title}`);
  const draft = await draftWith("clip-01", (d) => d.key.startsWith("new:clip-01/1:pin:"), "no pin draft on the server before typing");
  const { anchor } = draft;
  const off = Math.hypot(anchor.point[0] - 0.5, anchor.point[1] - 0.5);
  if (anchor.kind !== "video" || anchor.frames.join() !== "24,24" || anchor.rate.join() !== "24,1" || off > 0.01 || anchor.name || draft.attachments?.length)
    throw new Error(`the pin draft: ${JSON.stringify(draft)}`);
  if (await composer(page).getByRole("img").count()) throw new Error("the composer of a note on a video shows a picture");
  ok('N at frame 24 over the frame\'s centre: the composer "New note on 00:01.000 · frame 24" and its server draft (frames [24, 24], rate [24, 1]) before any typing, with no picture');

  // an arrow, then a narrower window: it stays on the frame's points
  const [from, to] = [
    [0.3, 0.3],
    [0.7, 0.6],
  ];
  await arrow(page, from, to);
  const [shape] = (await draftWith("clip-01", (d) => d.key === draft.key && d.data?.shapes?.length === 1, "the arrow is not in the draft")).data.shapes;
  if (shape.type !== "arrow" || shape.space !== "frame") throw new Error(`the arrow: ${JSON.stringify(shape)}`);
  const offBy = async () => {
    const line = await arrowLine(page);
    const want = await Promise.all(shape.points.map((pt) => onFrame(page, pt)));
    return Math.max(...line.map(([x, y], i) => Math.hypot(x - want[i].x, y - want[i].y)));
  };
  const before = await offBy();
  const widthBefore = (await page.locator(BOX).boundingBox()).width;
  await page.setViewportSize({ width: 1100, height: 900 });
  await sleep(600);
  const after = await offBy();
  const widthAfter = (await page.locator(BOX).boundingBox()).width;
  await page.setViewportSize({ width: 1440, height: 900 });
  await sleep(600);
  if (before > 1.5 || after > 1.5 || Math.abs(widthAfter - widthBefore) < 20) throw new Error(`the arrow is off the frame's points: ${before} px, then ${after} px after the frame went from ${widthBefore} to ${widthAfter} px wide`);
  ok(`an arrow drawn in the composer is kept on the frame (space "frame") and stays on its points after a resize (${after.toFixed(2)} px off at ${Math.round(widthAfter)} px wide)`);

  // Send
  await composer(page).getByRole("textbox", { name: "Note" }).fill("A flicker here");
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const t = (await threadsOf("clip-01")).find((x) => x.comments[0].body === "A flicker here");
  const words = "00:01.000 (frame 24 at 24 fps), at 50%, 50% on its video file";
  if (!t || t.words !== words || t.fileRole !== "video" || t.comments[0].data?.shapes?.[0]?.space !== "frame" || t.comments[0].attachments.length) throw new Error(`the thread: ${JSON.stringify(t)}`);
  await until(async () => (await noteDrafts("clip-01")).length === 0, 5000, "the pin's draft stayed after Send");
  await marker(page, 1).waitFor({ timeout: 5000 });
  if ((await marker(page, 1).getAttribute("data-first")) !== "24") throw new Error(`marker 1 is at frame ${await marker(page, 1).getAttribute("data-first")}`);
  await pinOf(page, 1).waitFor({ timeout: 5000 });
  const pin = await pinOf(page, 1).boundingBox();
  const want = await onFrame(page, t.anchor.point);
  const pinOff = Math.hypot(pin.x + pin.width / 2 - want.x, pin.y + pin.height / 2 - want.y);
  await page.locator(TIME).scrollIntoViewIfNeeded();
  await shot(page, "video-notes-pin-1440-dark");
  await showFrame(page, 25);
  await pinOf(page, 1).waitFor({ state: "detached", timeout: 5000 });
  await showFrame(page, 23);
  if (await pinOf(page, 1).count()) throw new Error("the pin shows at frame 23");
  await showFrame(page, 24);
  await pinOf(page, 1).waitFor({ timeout: 5000 });
  if (pinOff > 2 || uploads.length) throw new Error(`the pin is ${pinOff.toFixed(1)} px off its point; ${uploads.length} pictures uploaded`);
  ok(`Send: one thread "${words}" with the arrow in data.shapes, no picture uploaded; marker 1 on the timeline at frame 24; the pin on the frame at frame 24 only (${pinOff.toFixed(2)} px off); the draft is gone`);
  return t;
}

async function rectangle() {
  await showFrame(page, 10);
  await page.getByRole("toolbar", { name: "Video transport" }).getByRole("button", { name: "Pin" }).click();
  await dragFrom(page, await onFrame(page, [0.2, 0.3]), await onFrame(page, [0.6, 0.7]));
  await composer(page).waitFor({ timeout: 5000 });
  const draft = await draftWith("clip-01", (d) => d.key.startsWith("new:clip-01/1:rectangle:") && d.anchor.rect?.length === 4, "the rectangle's draft");
  const [x, y, w, h] = draft.anchor.rect;
  if (Math.abs(x - 0.2) > 0.01 || Math.abs(y - 0.3) > 0.01 || Math.abs(w - 0.4) > 0.01 || Math.abs(h - 0.4) > 0.01 || draft.anchor.frames.join() !== "10,10")
    throw new Error(`the rectangle's anchor: ${JSON.stringify(draft.anchor)}`);
  await composer(page).getByRole("textbox", { name: "Note" }).fill("This patch");
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const t = (await threadsOf("clip-01")).find((x) => x.comments[0].body === "This patch");
  if (!t?.anchor.rect || !/^00:00\.417 \(frame 10 at 24 fps\), from [\d.]+%, [\d.]+% to [\d.]+%, [\d.]+% on its video file$/.test(t.words)) throw new Error(`the rectangle's thread: ${JSON.stringify(t)}`);
  await page.locator(`${BOX} [data-rect-note]`).first().waitFor({ timeout: 5000 });
  ok(`a drag in Pin mode makes a rectangle note: anchor.rect ${t.anchor.rect.map((v) => v.toFixed(2)).join(", ")}, "${t.words}", its outline on the frame`);
}

async function range() {
  await showFrame(page, 24);
  await page.keyboard.press("i");
  await showFrame(page, 47);
  await page.keyboard.press("o");
  await page.locator("[data-video-range]").getByText("00:01.000–00:01.958").waitFor({ timeout: 2000 });
  const at = await onFrame(page, [0.75, 0.25]);
  await page.mouse.move(at.x, at.y);
  await page.keyboard.press("n");
  await composer(page).waitFor({ timeout: 5000 });
  const title = await composer(page).getByRole("heading").innerText();
  const draft = await draftWith("clip-01", (d) => d.key.startsWith("new:clip-01/1:pin:"), "the range's draft");
  if (title !== "New note on 00:01.000–00:01.958" || draft.anchor.frames.join() !== "24,47") throw new Error(`the range's composer "${title}", anchor ${JSON.stringify(draft.anchor)}`);
  await composer(page).getByRole("textbox", { name: "Note" }).fill("The whole move");
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const t = (await threadsOf("clip-01")).find((x) => x.comments[0].body === "The whole move");
  if (t?.anchor.frames.join() !== "24,47") throw new Error(`the range's thread: ${JSON.stringify(t)}`);
  const n = 3;
  await marker(page, n).waitFor({ timeout: 5000 });
  const [bar, strip] = await Promise.all([page.locator(`[data-marker-bar="${n}"]`).boundingBox(), page.locator("[data-filmstrip]").boundingBox()]);
  const want = ((47 - 24) / COUNT) * strip.width;
  const startWant = strip.x + ((24 + 0.5) / COUNT) * strip.width;
  if (Math.abs(bar.width - want) > 2 || Math.abs(bar.x - startWant) > 2) throw new Error(`the range's bar is ${bar.width} px wide at ${bar.x}, want ${want} at ${startWant}`);
  await page.locator("[data-filmstrip]").scrollIntoViewIfNeeded();
  await shot(page, "video-notes-range-1440-dark");
  await page.locator(BOX).focus();
  await page.keyboard.press("Shift+X");
  await page.locator("[data-video-range]").waitFor({ state: "detached", timeout: 2000 });
  ok(`I at 24, O at 47, then N: "${title}", frames [24, 47], and marker ${n}'s bar spans them (${bar.width.toFixed(1)} px of ${want.toFixed(1)})`);
  return t;
}

async function reloadAndRetry() {
  await showFrame(page, 60);
  const at = await onFrame(page, [0.4, 0.6]);
  await page.mouse.move(at.x, at.y);
  await page.keyboard.press("n");
  await composer(page).waitFor({ timeout: 5000 });
  await arrow(page, [0.2, 0.2], [0.5, 0.5]);
  await draftWith("clip-01", (d) => d.anchor.frames[0] === 60 && d.data?.shapes?.length === 1, "the arrow is not in the draft");
  await page.reload();
  await page.waitForFunction(() => window.__spiffaVideo, null, { timeout: 30_000 });
  await composer(page).waitFor({ timeout: 15_000 });
  await page.locator(`${BOX} [data-notes] [data-shape="arrow"]`).waitFor({ timeout: 10_000 });
  ok("a reload before Send opens the composer again from its server draft, with its arrow on the frame");

  const THREADS = (url) => url.pathname === `/api/assets/clip-01/-/threads`;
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
  const sent = (await threadsOf("clip-01")).filter((t) => t.comments[0].body === "Marks on 00:02.500 · frame 60");
  if (sends !== 1 || sent.length !== 1 || sent[0].fileRole !== "video") throw new Error(`a Send whose answer was lost, then Try again: ${sends} sends, ${JSON.stringify(sent)}`);
  ok(`a Send whose answer is lost, then Try again, makes one thread, "${sent[0].comments[0].body}", on the file role video`);
}

// the Screenshot overlay's Send, with a pin at the middle of its picture and `body`; answers the thread
async function sendShot(p, body) {
  p.shooting = true;
  await p.getByRole("toolbar", { name: "Video transport" }).getByRole("button", { name: "Screenshot" }).click();
  const dialog = p.getByRole("dialog");
  const picture = dialog.getByRole("img", { name: "The screenshot" });
  await picture.waitFor({ timeout: 15_000 });
  const key = (await noteDrafts("clip-01", "screenshot"))[0]?.key;
  await draftWith("clip-01", (d) => d.attachments?.some((f) => f.role === "screenshot"), "the screenshot's picture is not in its draft", "screenshot");
  await dialog.getByRole("radio", { name: "Pin" }).click();
  const b = await picture.boundingBox();
  await p.mouse.click(b.x + b.width / 4, b.y + b.height / 2);
  await dialog.getByRole("textbox", { name: "Note" }).fill(body);
  await dialog.getByRole("button", { name: "Send" }).click();
  await dialog.waitFor({ state: "detached", timeout: 15_000 });
  p.shooting = false;
  const t = (await threadsOf("clip-01")).find((x) => x.comments[0].body.startsWith(body));
  if (!t) throw new Error(`no Screenshot thread "${body}" (its draft ${key})`);
  return t;
}

async function screenshots() {
  await showFrame(page, 12);
  const t = await sendShot(page, "The whole frame");
  const [w, h] = t.anchor.screenshot.image;
  const file = t.comments[0].attachments.find((f) => f.role === "screenshot");
  const png = Buffer.from(await (await fetch(`${server.base}/api/blobs/${file.hash}`)).arrayBuffer());
  const info = await pngInfo(png);
  const [pin] = t.comments[0].data.pins;
  if (Math.max(w, h) < 1400 || Math.max(info.width, info.height) < 1400 || info.width !== w || pin.pin?.frame !== 12 || Math.abs(pin.pin.point[0] - 0.25) > 0.02 || Math.abs(pin.pin.point[1] - 0.5) > 0.02)
    throw new Error(`the Screenshot: ${w} × ${h}, its PNG ${info.width} × ${info.height}, its pin ${JSON.stringify(pin)}`);
  ok(`Screenshot: a ${info.width} × ${info.height} PNG (at least 1400 px on its long side), its pin {frame: 12, point: ${pin.pin.point.map((v) => v.toFixed(2)).join(", ")}}`);

  await open(page, "/a/clip-01/v/2?vs=1");
  await page.locator('[data-video-side="B"] canvas[data-frame]').waitFor({ timeout: 30_000 });
  // the test hook is the last panel's: the keys step panel A, and B follows it
  await page.locator(BOX).first().focus();
  await page.keyboard.press("Home");
  for (let i = 0; i < 5; i++) await page.keyboard.press("ArrowRight");
  await page.waitForFunction(
    () => ["A", "B"].every((side) => document.querySelector(`[data-video-side="${side}"] canvas[data-frame]`)?.dataset.frame === "5"),
    null,
    { timeout: 10_000 },
  );
  const pair = await sendShot(page, "Both cuts");
  const panels = pair.anchor.screenshot.panels;
  const want = [
    { label: "A · v2", asset: "clip-01", version: 2, role: "video", name: "count-24-trim.mp4" },
    { label: "B · v1", asset: "clip-01", version: 1, role: "video", name: "count-24.mp4" },
  ];
  const same = panels.length === 2 && panels.every((p, i) => Object.entries(want[i]).every(([k, v]) => p[k] === v) && p.rect.length === 4);
  if (!same || Math.abs(panels[0].rect[2] - 0.5) > 0.01 || pair.comments[0].data.pins[0].pin?.frame !== 5) throw new Error(`the comparison's Screenshot: ${JSON.stringify(pair.anchor)}, its pins ${JSON.stringify(pair.comments[0].data.pins)}`);
  ok(`in a comparison the Screenshot's two panels are ${panels.map((p) => `${p.label} (${p.name}, rect ${p.rect.map((v) => v.toFixed(2)).join(",")})`).join(" and ")}`);
}

// ---- carried notes: moved on clip-01 v2, outdated on clip-02 v2

async function placedOn(slug, id, on, placement) {
  let t;
  await until(
    async () => {
      t = (await threadsOf(slug, on)).find((x) => x.id === id);
      return t?.placement === placement || t?.placement;
    },
    120_000,
    `${slug}'s note is not ${placement} on v${on}`,
  );
  return t;
}

async function movedAndOutdated() {
  const note = (slug, frame, body) =>
    owner("POST", `/api/assets/${slug}/-/threads`, { version: 1, fileRole: "video", anchor: { kind: "video", frames: [frame, frame], rate: [24, 1], point: [0.3, 0.7] }, body });
  const forty = await note("clip-01", 40, "On frame 40");
  const thirty = await note("clip-02", 30, "On frame 30");
  const moved = await placedOn("clip-01", forty.id, 2, "moved");
  if (moved.placedAnchor?.frames.join() !== "28,28") throw new Error(`the moved note's placed anchor: ${JSON.stringify(moved.placedAnchor)}`);
  const n = (await threadsOf("clip-01", 2)).filter((t) => t.anchor?.kind === "video").findIndex((t) => t.id === forty.id) + 1;
  await open(page, "/a/clip-01/v/2");
  await showFrame(page, 28, 40);
  const pin = pinOf(page, n);
  await pin.waitFor({ timeout: 5000 });
  if ((await pin.getAttribute("data-moved")) === null || !(await pin.locator("[data-moved-ring]").count())) throw new Error(`pin ${n} at frame 28 has no moved ring`);
  const at = await pin.boundingBox();
  const want = await onFrame(page, [0.3, 0.7]);
  if (Math.hypot(at.x + at.width / 2 - want.x, at.y + at.height / 2 - want.y) > 2) throw new Error(`the moved pin is at ${JSON.stringify(at)}, want ${JSON.stringify(want)}`);
  await marker(page, n).waitFor();
  if ((await marker(page, n).getAttribute("data-first")) !== "28" || !(await marker(page, n).locator("[data-moved-ring]").count())) throw new Error(`marker ${n} is not at 28 with the moved ring`);
  await page.locator(TIME).scrollIntoViewIfNeeded();
  await shot(page, "video-notes-moved-1440-dark");
  await showFrame(page, 40, 52);
  if (await pin.count()) throw new Error(`pin ${n} shows at frame 40 on v2`);
  ok(`on clip-01 v2 (12 frames cut) the note made on v1's frame 40 shows at frame 28 with the moved ring, its marker at 28, and not at frame 40`);

  await placedOn("clip-02", thirty.id, 2, "outdated");
  await open(page, "/a/clip-02/v/2");
  const toolbar = page.getByRole("toolbar", { name: "Video transport" });
  await page.waitForTimeout(500);
  if (await marker(page, 1).count()) throw new Error("the outdated note's marker shows with Notes off");
  await toolbar.getByRole("button", { name: "Notes" }).click();
  await marker(page, 1).waitFor({ timeout: 5000 });
  const list = page.getByRole("complementary", { name: "Details" });
  await list.getByRole("option", { name: /On frame 30/ }).getByText("Outdated").waitFor({ timeout: 5000 });
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await page.locator(`article[data-thread="${thirty.id}"]`).getByText("Outdated").waitFor({ timeout: 5000 });
  ok("on clip-02 v2 (frame 30 inverted) the note on frame 30 is hidden with Notes off, then listed Outdated beside the viewer and in Conversation");
}

// ---- Conversation, Play this range

async function conversation(t) {
  await open(page, "/a/clip-01/v/1");
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const article = page.locator(`article[data-thread="${t.id}"]`);
  await article.waitFor();
  const picture = article.getByRole("img", { name: "The note's frame" });
  await until(() => picture.evaluate((img) => img.complete && img.naturalWidth > 0).catch(() => false), 60_000, "the frame picture did not load");
  const [natural, b, pin] = await Promise.all([picture.evaluate((img) => [img.naturalWidth, img.naturalHeight]), picture.boundingBox(), article.locator("[data-frame-pin]").boundingBox()]);
  const off = Math.hypot(pin.x + pin.width / 2 - (b.x + t.anchor.point[0] * b.width), pin.y + pin.height / 2 - (b.y + t.anchor.point[1] * b.height));
  if (b.width > 320 || natural[0] !== 1280 || off > 2) throw new Error(`the frame picture: ${natural} shown ${b.width} px wide, its pin ${off.toFixed(1)} px off`);
  await article.getByText(t.words).waitFor();
  await shot(page, "video-notes-conversation-1440-dark");
  await article.getByRole("link", { name: "Play this range" }).click();
  await page.waitForFunction(() => window.__spiffaVideo && !document.querySelector("video")?.paused, null, { timeout: 30_000 });
  const q = new URL(page.url()).searchParams;
  const presented = await page.evaluate(
    () =>
      new Promise((resolve) => {
        const v = document.querySelector("video");
        const seen = [];
        const each = (_, { mediaTime }) => {
          seen.push(Math.round(mediaTime * 24));
          v.requestVideoFrameCallback(each);
        };
        v.requestVideoFrameCallback(each);
        setTimeout(() => resolve(seen), 2500);
      }),
  );
  const outside = presented.filter((n) => n < 24 || n > 47);
  if (q.get("in") !== "24" || q.get("out") !== "47" || q.get("loop") !== "1" || presented.length < 20 || outside.length) throw new Error(`Play this range: ${page.url()}, presented ${presented}`);
  await page.getByRole("complementary", { name: "Details" }).getByText("The whole move").first().waitFor({ timeout: 5000 });
  await page.locator(BOX).focus();
  await page.keyboard.press("k");
  ok(`Conversation shows the range note's frame (1280 px, shown ${Math.round(b.width)} px wide) with its pin (${off.toFixed(1)} px off); Play this range opens Review playing ${presented.length} frames in 2.5 s, all within 24–47, the note beside the viewer`);
}

// a note on the only file of a second video role: its anchor names no file, so Play this range reads it from the
// note's version
async function secondRole() {
  const t = await owner("POST", "/api/assets/clip-03/-/threads", {
    version: 1,
    fileRole: "reference",
    anchor: { kind: "video", frames: [30, 33], rate: [24, 1], point: [0.4, 0.6] },
    body: "On the reference",
  });
  if (t.anchor.name) throw new Error(`the reference note's anchor names its file: ${JSON.stringify(t.anchor)}`);
  await open(page, "/a/clip-03/v/1");
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await page.locator(`article[data-thread="${t.id}"]`).getByRole("link", { name: "Play this range" }).click();
  await page.getByRole("application", { name: "Video: count-24-edit.mp4" }).waitFor({ timeout: 30_000 });
  const q = new URL(page.url()).searchParams;
  if (q.get("file") !== "reference:count-24-edit.mp4" || q.get("in") !== "30" || q.get("out") !== "33") throw new Error(`Play this range on the reference: ${page.url()}`);
  await page.getByRole("complementary", { name: "Details" }).getByText("On the reference").first().waitFor({ timeout: 5000 });
  await page.locator(BOX).focus();
  await page.keyboard.press("k");
  ok("a note on the only reference video beside the main one: Play this range opens the reference (?file=reference:count-24-edit.mp4), the note beside the viewer");
}

// ---- the phone

async function phone() {
  const narrow = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const p = await newPage(narrow);
  await open(p, "/a/clip-01/v/1");
  await marker(p, 1).click();
  const drawer = p.getByRole("dialog");
  await drawer.waitFor({ timeout: 5000 });
  await drawer.getByText("A flicker here").waitFor();
  await sleep(600);
  const b = await drawer.boundingBox();
  if (Math.abs(b.y + b.height - 844) > 1 || !(b.y > 100)) throw new Error(`the drawer is at ${JSON.stringify(b)}`);
  if (await p.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  await shot(p, "video-notes-drawer-390-dark");
  await narrow.close();
  ok("at 390 px marker 1 opens its thread in the bottom Drawer");
}

// a one-finger drag of the touchscreen from `from` to `to` ({x, y}) in `steps` moves
async function touchDrag(p, from, to, steps = 8) {
  const cdp = await p.context().newCDPSession(p);
  const at = (i) => [{ x: from.x + ((to.x - from.x) * i) / steps, y: from.y + ((to.y - from.y) * i) / steps }];
  await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: at(0) });
  for (let i = 1; i <= steps; i++) {
    await cdp.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: at(i) });
    await sleep(30);
  }
  await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  await cdp.detach();
}

async function touch() {
  const mobile = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const p = await newPage(mobile);
  await open(p, "/a/clip-01/v/1");
  await showFrame(p, 50);
  const pinButton = p.getByRole("toolbar", { name: "Video transport" }).getByRole("button", { name: "Pin" });
  await p.locator(BOX).scrollIntoViewIfNeeded();
  await pinButton.tap();
  await p.locator(BOX).scrollIntoViewIfNeeded();
  const tapAt = [0.3, 0.4];
  const at = await onFrame(p, tapAt);
  await p.touchscreen.tap(at.x, at.y);
  await composer(p).waitFor({ timeout: 5000 });
  const draft = await draftWith("clip-01", (d) => d.anchor.frames[0] === 50 && d.anchor.point, "the tap's pin draft");
  const off = Math.hypot(draft.anchor.point[0] - tapAt[0], draft.anchor.point[1] - tapAt[1]);
  if (off > 0.02) throw new Error(`the tap's pin is at ${draft.anchor.point}, ${(off * 100).toFixed(1)} % off`);
  await sleep(600);
  await shot(p, "video-notes-touch-composer-390-dark");
  await composer(p).getByRole("button", { name: "Cancel" }).tap();
  await composer(p).waitFor({ state: "detached" });
  ok(`touch at 390 px: with Pin on a tap on the frame opens the composer for a point ${(off * 100).toFixed(2)} % from the tap`);

  await pinButton.tap();
  await p.locator(BOX).scrollIntoViewIfNeeded();
  await touchDrag(p, await onFrame(p, [0.2, 0.2]), await onFrame(p, [0.7, 0.8]));
  await composer(p).waitFor({ timeout: 5000 });
  const rect = await draftWith("clip-01", (d) => d.key.includes(":rectangle:") && d.anchor.frames[0] === 50, "the drag's rectangle draft", "rectangle");
  if (Math.abs(rect.anchor.rect[0] - 0.2) > 0.02 || Math.abs(rect.anchor.rect[2] - 0.5) > 0.02) throw new Error(`the drag's rectangle: ${rect.anchor.rect}`);
  await composer(p).getByRole("button", { name: "Cancel" }).tap();
  await composer(p).waitFor({ state: "detached" });
  ok(`touch: with Pin on a one-finger drag makes a rectangle (${rect.anchor.rect.map((v) => v.toFixed(2)).join(", ")})`);

  if ((await pinButton.getAttribute("aria-pressed")) === "true") throw new Error("Pin is still on after a note");
  await p.locator(BOX).scrollIntoViewIfNeeded();
  const there = await onFrame(p, [0.5, 0.5]);
  await p.touchscreen.tap(there.x, there.y);
  await p.waitForFunction(() => !document.querySelector("video").paused, null, { timeout: 10_000 });
  await sleep(500);
  if ((await noteDrafts("clip-01")).length || (await composer(p).count())) throw new Error("a tap with Pin off made a note");
  await mobile.close();
  ok("touch: with Pin off a tap on the frame plays and makes no note");
}

try {
  server = await startServer("video-notes", PORTS);
  const fixtures = mediaFixtures();
  await seedMedia(server, "clip-01", "video", [["video", join(fixtures, "count-24.mp4")]]);
  await seedMedia(server, "clip-01", "video", [["video", join(fixtures, "count-24-trim.mp4")]]);
  await seedMedia(server, "clip-02", "video", [["video", join(fixtures, "count-24.mp4")]]);
  await seedMedia(server, "clip-02", "video", [["video", join(fixtures, "count-24-edit.mp4")]]);
  await seedMedia(server, "clip-03", "video", [
    ["video", join(fixtures, "count-24.mp4")],
    ["reference", join(fixtures, "count-24-edit.mp4")],
  ]);
  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();
  await pinWithN();
  await rectangle();
  const ranged = await range();
  await reloadAndRetry();
  await screenshots();
  await movedAndOutdated();
  await conversation(ranged);
  await secondRole();
  await phone();
  await touch();
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(`${e.message}${problems.length ? ` (the console: ${problems.join(" | ")})` : ""}`);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
