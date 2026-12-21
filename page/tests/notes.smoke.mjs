// Pins and the notes layer in the 3D viewer (ui-spec.md section 18, "Pins", "New pin" and "Conversation for model
// threads") in headless Chromium, drawing WebGL2 on SwiftShader, against a seeded server of its own: box (box.glb),
// parts (v1 parts-v1.glb, v2 parts-v2.glb, whose hand_L moved 1 cm), figure (parts-v1.glb with box.glb as lod:far),
// crate (box.glb), lods (parts-v1.glb with box.glb as lod:far, for pins made As in the game), and the fake profile
// (tests/profiles/fake), registered and recorded by the owner for a note made in its look.
//   node page/tests/notes.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/notes.smoke.lock node page/tests/notes.smoke.mjs
// Screenshots go to page/tests/out/.
import { copyFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { addProfile, BLANK, buildProfile, camOf, draftSaved, dragFrom, dropDraftDeletes, fixtures, launch, notOk, ok, ownKey, pngInfo, project, run, seedModel, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, so there is no tunnel
const PORT = 7772;
const TUNNEL_PORT = 7773;
const METRICS = 7774;
const BASE = `http://127.0.0.1:${PORT}`;
// what a pin's composer says while its Send has no answer
const UNANSWERED = "Its Send got no answer: send it again as it is, or cancel it.";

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
const draftsOf = async (slug) => (await owner("GET", `/api/drafts?asset=${encodeURIComponent(slug)}`)).map((d) => ({ ...d, key: ownKey(d.key) }));
const pinDrafts = async (slug) => (await draftsOf(slug)).filter((d) => /^new:.+\/\d+:pin:[0-9a-f-]+$/.test(d.key));
const query = (p) => Object.fromEntries(new URL(p.url()).searchParams);

// the viewer's canvas box, a panel, its canvas, the toolbar, the right column
const viewerBox = (p) => p.getByRole("application", { name: /^3D view/ });
const panel = (p, label = "A") => viewerBox(p).locator(`[data-panel="${label}"]`);
const canvasOf = (p, label = "A") => panel(p, label).locator("canvas").first();
const toolbar = (p) => p.getByRole("toolbar", { name: "3D viewer" });
const details = (p) => p.getByRole("complementary", { name: "Details" });
const composer = (p) => p.getByRole("region", { name: /^New note on / });
const marker = (p, n, label = "A") => panel(p, label).locator(`[data-pin="${n}"]`);
const liveMarks = (p, label = "A") => panel(p, label).locator("[data-notes] [data-shape]");
// the rows of the list of notes beside the viewer
const noteRows = (p) => details(p).getByRole("listbox", { name: "Notes" }).getByRole("option");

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

// a canvas's middle, or a point `dx`, `dy` from it, on the page
async function middleOf(locator, dx = 0, dy = 0) {
  const b = await locator.boundingBox();
  return { x: b.x + b.width / 2 + dx, y: b.y + b.height / 2 + dy, box: b };
}

// how far marker n's middle is from where the camera puts `point` on panel A's canvas
async function markerOff(p, n, camera, point) {
  const [m, c] = await Promise.all([marker(p, n).boundingBox(), canvasOf(p).boundingBox()]);
  const at = project(camera, point, c);
  return Math.hypot(m.x + m.width / 2 - (c.x + at.x), m.y + m.height / 2 - (c.y + at.y));
}

// ---- box: a pin with its preview, marks, Send, the marker, the note's view

let firstPin;

async function pinWithPreview() {
  await review(page, "/a/box/v/1");
  await drawn(page);
  // a panel indexes its model for hits only once the notes need them: here, with no pin on box v1, once Pin mode is on
  await sleep(500);
  if ((await panel(page).getAttribute("data-hits")) !== null) throw new Error("panel A indexes its model for hits with no pin on it and Pin mode off");
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await until(async () => (await panel(page).getAttribute("data-hits")) === "on", 3000, "Pin mode did not ask panel A for its hits' index");
  const at = await middleOf(canvasOf(page));
  await page.mouse.click(at.x, at.y);
  await composer(page).waitFor({ timeout: 5000 });
  if ((await composer(page).getByRole("heading").innerText()) !== "New note on box")
    throw new Error(`the composer's title: ${await composer(page).getByRole("heading").innerText()}`);
  if (
    (await details(page)
      .locator("section", { has: page.getByRole("heading", { name: "New note on box" }) })
      .count()) !== 1
  )
    throw new Error("the composer is not in the right column");
  const preview = composer(page).getByRole("img", { name: "The view as the pin was placed" });
  await until(() => preview.evaluate((img) => img.complete && img.naturalWidth > 0), 10_000, "the preview did not load");
  const natural = await preview.evaluate((img) => [img.naturalWidth, img.naturalHeight]);
  const c = await canvasOf(page).boundingBox();
  if (Math.max(...natural) !== 800 || Math.abs(natural[0] / natural[1] - c.width / c.height) > 0.01)
    throw new Error(`the preview is ${natural.join("×")}, the canvas ${c.width}×${c.height}`);
  // the server draft, before any typing
  let draft;
  await until(
    async () => {
      [draft] = await pinDrafts("box");
      return draft?.attachments?.length === 1 || JSON.stringify(draft);
    },
    10_000,
    "no pin draft with its preview on the server",
  );
  const { anchor } = draft;
  const pin = anchor.pin;
  if (
    !draft.key.startsWith("new:box/1:pin:") ||
    draft.body !== "" ||
    draft.attachments[0].role !== "preview" ||
    anchor.kind !== "model" ||
    pin.node !== "box" ||
    pin.mesh !== "box" ||
    pin.file !== "original" ||
    anchor.camera.projection !== "perspective" ||
    anchor.view.role !== "model" ||
    JSON.stringify(anchor.view.size) !== JSON.stringify([Math.round(c.width), Math.round(c.height)]) ||
    "page" in anchor
  ) {
    throw new Error(`the pin draft: ${JSON.stringify(draft)}`);
  }
  firstPin = draft;
  ok(
    `no hits' index on a panel with no pin before Pin mode, asked for with it; Pin, then a click on the box: the composer "New note on box" in the right column with an 800 × ${natural[1]} preview, and its server draft ${draft.key.slice(0, 22)}… with the anchor and the preview before any typing`,
  );
}

async function arrowMark() {
  await composer(page).getByRole("radio", { name: "Arrow" }).click();
  const from = await middleOf(canvasOf(page), -120, -90);
  const to = await middleOf(canvasOf(page), -30, -20);
  const before = await page.evaluate(() => new URLSearchParams(location.search).get("cam"));
  await dragFrom(page, from, to);
  await liveMarks(page).first().waitFor({ timeout: 3000 });
  await sleep(500);
  if ((await page.evaluate(() => new URLSearchParams(location.search).get("cam"))) !== before) throw new Error("the camera moved while the arrow was drawn");
  await until(
    async () => {
      const [draft] = await pinDrafts("box");
      return draft?.data?.shapes?.length === 1 && draft.data.shapes[0].type === "arrow" ? true : JSON.stringify(draft?.data);
    },
    5000,
    "the arrow is not in the draft's data",
  );
  const [draft] = await pinDrafts("box");
  const [[x0, y0], [x1, y1]] = draft.data.shapes[0].points;
  const c = await canvasOf(page).boundingBox();
  const want = [(from.x - c.x) / c.width, (from.y - c.y) / c.height, (to.x - c.x) / c.width, (to.y - c.y) / c.height];
  if ([x0, y0, x1, y1].some((v, i) => Math.abs(v - want[i]) > 0.01))
    throw new Error(`the arrow's points ${JSON.stringify(draft.data.shapes[0].points)}, drawn at ${want}`);
  await composer(page).getByRole("radio", { name: "Arrow" }).click();
  await composer(page).getByRole("img", { name: "The view as the pin was placed" }).locator("xpath=..").locator('[data-shape="arrow"]').waitFor();
  ok(
    "Arrow: a drag over the canvas draws an arrow on the notes layer without turning the camera; the draft's data.shapes holds it in canvas coordinates, and the preview shows it",
  );
}

async function sendPin() {
  await composer(page).getByRole("textbox", { name: "Note" }).fill("A dent here");
  await shot(page, "notes-composer-1440-dark");
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const threads = await threadsOf("box");
  const [t] = threads;
  const [root] = t?.comments ?? [];
  if (
    threads.length !== 1 ||
    root.body !== "A dent here" ||
    t.version !== 1 ||
    t.fileRole !== "model" ||
    root.data?.shapes?.[0]?.type !== "arrow" ||
    root.attachments.length !== 1 ||
    root.attachments[0].role !== "preview" ||
    root.attachments[0].hash !== firstPin.attachments[0].hash ||
    !/^surface: box at \(-?[\d.]+, -?[\d.]+, -?[\d.]+\) Blender, camera \S/.test(t.words)
  ) {
    throw new Error(`the thread sent: ${JSON.stringify(threads)}`);
  }
  await until(async () => (await pinDrafts("box")).length === 0, 5000, "the pin's draft stayed after Send");
  // the thread opens in the right column, its arrow on the canvas at its view, and the column's list of notes has it,
  // chosen
  await details(page).locator(`[data-thread="${t.id}"]`).waitFor();
  await liveMarks(page).first().waitFor();
  const rows = noteRows(page);
  await rows.first().waitFor({ timeout: 5000 });
  if ((await rows.count()) !== 1 || !(await rows.first().innerText()).includes("A dent here") || (await rows.first().getAttribute("aria-selected")) !== "true")
    throw new Error(`the right column's notes: ${JSON.stringify(await rows.allInnerTexts())}`);
  await shot(page, "notes-thread-1440-dark");
  ok(
    `Send: one thread "A dent here" on box v1 with the arrow in its root's data.shapes and the preview the draft kept; words "${t.words}"; the draft is gone and the thread opens in the right column with its arrow, chosen in the column's list of notes`,
  );
  return t;
}

async function markerAndView(t) {
  const { point } = t.anchor.pin;
  await marker(page, 1).waitFor();
  const off = await markerOff(page, 1, t.anchor.camera, point);
  if (!(off <= 2)) throw new Error(`marker 1 is ${off.toFixed(2)} px from where the camera puts the pin`);
  const before = await marker(page, 1).boundingBox();
  // a drag beside the marker, which is a button of its own
  const at = await middleOf(canvasOf(page), -100, 100);
  await dragFrom(page, at, { x: at.x + 160, y: at.y + 40 });
  await until(async () => "cam" in query(page), 10_000, "the camera never rested");
  await sleep(300);
  const after = await marker(page, 1).boundingBox();
  const moved = Math.hypot(after.x - before.x, after.y - before.y);
  const offAfter = await markerOff(page, 1, camOf(query(page).cam), point);
  if (!(moved > 10) || !(offAfter <= 2)) throw new Error(`after an orbit marker 1 moved ${moved.toFixed(1)} px and is ${offAfter.toFixed(2)} px from the pin`);
  if ((await liveMarks(page).count()) !== 0) throw new Error("the arrow still shows after an orbit");
  const line = details(page).getByText("Marks show at the note's view");
  await line.waitFor();
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await liveMarks(page).first().waitFor({ timeout: 5000 });
  await until(
    async () => {
      const cam = query(page).cam && camOf(query(page).cam);
      const want = t.anchor.camera;
      return (
        Boolean(cam) && cam.position.every((v, i) => Math.abs(v - want.position[i]) < 0.001) && cam.target.every((v, i) => Math.abs(v - want.target[i]) < 0.001)
      );
    },
    5000,
    `Go to this note's view left the camera at ${query(page).cam}`,
  );
  const back = await markerOff(page, 1, t.anchor.camera, point);
  if (!(back <= 2)) throw new Error(`back at the note's view marker 1 is ${back.toFixed(2)} px from the pin`);
  ok(
    `marker 1 sits ${off.toFixed(2)} px from the pin's projection; an orbit moves it ${moved.toFixed(0)} px (${offAfter.toFixed(2)} px from the new one) and hides the arrow; Go to this note's view puts the camera back and the arrow shows`,
  );
}

async function conversation(t) {
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const article = page.locator(`article[data-thread="${t.id}"]`);
  await article.waitFor();
  const picture = article.getByRole("img", { name: /^Note 1/ });
  await until(() => picture.evaluate((img) => img.complete && img.naturalWidth > 0), 5000, "the thread's picture did not load");
  const width = (await picture.boundingBox()).width;
  if (!(width <= 320) || (await article.locator('[data-shape="arrow"]').count()) !== 1 || !(await article.getByText(t.words).count())) {
    throw new Error(
      `Conversation's thread: picture ${width} px wide, ${await article.locator('[data-shape="arrow"]').count()} arrows, words ${await article.getByText(t.words).count()}`,
    );
  }
  // the root's preview shows once, as the thread's picture, not again under its text
  if ((await article.getByRole("img").count()) !== 1) throw new Error(`Conversation's thread shows ${await article.getByRole("img").count()} pictures`);
  await article.scrollIntoViewIfNeeded();
  await shot(page, "notes-conversation-1440-dark");
  await article.getByRole("link", { name: "Go to view" }).click();
  await drawn(page, "Go to view");
  await liveMarks(page).first().waitFor({ timeout: 5000 });
  ok(
    "Conversation: the thread's picture (≤ 320 px) is its preview with the arrow over it, once, with its words; Go to view opens Review at the note's view with the arrow",
  );
}

async function keyN() {
  await review(page, "/a/box/v/1");
  await drawn(page);
  const at = await middleOf(canvasOf(page), 10, 10);
  await page.mouse.move(at.x, at.y);
  await viewerBox(page).focus();
  await page.keyboard.press("n");
  await composer(page).waitFor({ timeout: 5000 });
  await composer(page).getByRole("button", { name: "Cancel" }).click();
  await composer(page).waitFor({ state: "detached" });
  await until(async () => (await pinDrafts("box")).length === 0, 5000, "Cancel left the pin's draft");
  const corner = await middleOf(canvasOf(page), 0, 0);
  await page.mouse.move(corner.box.x + 8, corner.box.y + corner.box.height - 8);
  await viewerBox(page).focus();
  await page.keyboard.press("n");
  await page.getByText("Click on the model to pin a note").waitFor({ timeout: 3000 });
  if (await composer(page).count()) throw new Error("N off the model opened a composer");
  ok('N over the model makes a pin (Cancel drops its draft); N off it toasts "Click on the model to pin a note"');
}

async function reloadRestores() {
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  const at = await middleOf(canvasOf(page), 30, 30);
  await page.mouse.click(at.x, at.y);
  await composer(page).waitFor();
  await composer(page).getByRole("radio", { name: "Arrow" }).click();
  await dragFrom(page, await middleOf(canvasOf(page), 120, -60), await middleOf(canvasOf(page), 40, 20));
  await composer(page).getByRole("radio", { name: "Arrow" }).click();
  await until(
    async () => {
      const [d] = await pinDrafts("box");
      return d?.attachments?.length === 1 && d.data?.shapes?.length === 1;
    },
    10_000,
    "the second pin's draft never held its preview and arrow",
  );
  await page.reload();
  await composer(page).waitFor({ timeout: 15_000 });
  const preview = composer(page).getByRole("img", { name: "The view as the pin was placed" });
  await until(() => preview.evaluate((img) => img.complete && img.naturalWidth > 0), 10_000, "the restored preview did not load");
  await composer(page).locator('[data-shape="arrow"]').waitFor();
  await drawn(page, "after the reload");
  await liveMarks(page).first().waitFor({ timeout: 5000 });
  ok("a reload with an unsent pin composer opens it again from the server draft, with its preview and its arrow (over the preview and on the canvas)");
}

async function abortedSend() {
  const THREADS = (url) => url.pathname === `/api/assets/box/-/threads`;
  // marks and no words: Send says what the marks are on
  if (!(await composer(page).getByRole("button", { name: "Send" }).isEnabled())) throw new Error("Send is off for a note with an arrow and no words");
  // the request reaches the server, its answer is lost on the way back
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
  if (!(await composer(page).isVisible())) throw new Error("a failed Send closed the composer");
  // the note may be on the server: it stays as it was sent until a Send gets an answer or Cancel
  await unchangeable("after a Send without an answer");
  await shot(page, "notes-unanswered-1440-dark");
  // the page's save of the draft's unanswered mark (500 ms after Send) and the write that made the thread have both
  // landed, in either order: the server holds no draft of the sent pin, as it dropped the save if it came last
  if (!(await unanswered).ok()) throw new Error("the page's save of the unanswered mark failed");
  const kept = await pinDrafts("box");
  if (kept.length) throw new Error(`the draft of a pin whose Send made its thread is on the server: ${JSON.stringify(kept)}`);
  // Try again, whose answer is lost too, goes with the same clientId
  await page.getByRole("button", { name: "Try again" }).click();
  await until(() => sends === 2, 10_000, "Try again did not send the note again");
  await unchangeable("after Try again without an answer");
  // a reload: the note is its thread, and its composer does not open again
  await page.reload();
  await drawn(page, "after a reload");
  await until(async () => (await noteRows(page).filter({ hasText: "Marks on box" }).count()) === 1, 10_000, "after a reload the sent note is not listed beside the viewer");
  await sleep(500);
  if (await composer(page).count()) throw new Error("after a reload the composer of a note whose Send made its thread opened again");
  await page.unroute(THREADS);
  page.aborted = false;
  const sent = (await threadsOf("box")).filter((t) => t.comments[0].body === "Marks on box");
  if (sent.length !== 1 || sent[0].comments[0].data?.shapes?.length !== 1 || "unanswered" in sent[0].comments[0].data)
    throw new Error(`a Send whose answer was lost, then Try again: ${JSON.stringify(sent)}`);
  const left = await pinDrafts("box");
  if (left.length) throw new Error(`after a reload the sent pin's draft is on the server: ${JSON.stringify(left)}`);
  ok(
    'a note with an arrow and no words, whose Send\'s answer is lost on the way: its text and tools stay closed, the server keeps no draft of it once the page\'s save of that has landed, Send then Try again make one thread, "Marks on box", with its arrow, and after a reload it is that thread and the composer does not open again',
  );
}

// the composer's note cannot be changed (read-only text, no mark tools), and says why
async function unchangeable(what) {
  await composer(page).getByText(UNANSWERED).waitFor({ timeout: 5000 });
  const text = composer(page).getByRole("textbox", { name: "Note" });
  if (!(await text.evaluate((el) => el.readOnly)) || (await composer(page).getByRole("radio", { name: "Arrow" }).isEnabled()))
    throw new Error(`${what} the note can still be changed`);
}

async function phoneDrawer() {
  const phone = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true });
  const p = await newPage({ context: phone });
  await review(p, "/a/box/v/1");
  await drawn(p, "at 390 px");
  await marker(p, 1).click();
  const drawer = p.getByRole("dialog");
  await drawer.waitFor({ timeout: 5000 });
  await drawer.getByText("A dent here").waitFor();
  // once it has slid in
  await sleep(600);
  const b = await drawer.boundingBox();
  if (Math.abs(b.y + b.height - 844) > 1 || !(b.y > 100)) throw new Error(`the drawer is at ${JSON.stringify(b)}`);
  await shot(p, "notes-drawer-390-dark");
  ok("at 390 px a marker opens its thread in the bottom Drawer");
  // a screen so low that the thread scrolls in the Drawer: its X stays above what scrolls under it
  await p.setViewportSize({ width: 390, height: 480 });
  const body = drawer.getByText("A dent here").locator("xpath=ancestor::*[@data-slot='drawer-body']");
  const scrolled = await body.evaluate((el) => (el.scrollTo({ top: el.scrollHeight, behavior: "instant" }), el.scrollTop));
  if (!(scrolled > 40)) throw new Error(`the thread scrolled ${scrolled} px in its Drawer, too little to reach the X`);
  await shot(p, "notes-drawer-scrolled-390-dark");
  await drawer.getByRole("button", { name: "Close" }).click({ timeout: 5000 });
  await drawer.waitFor({ state: "detached", timeout: 5000 });
  await phone.close();
  ok("at 390 px the Drawer's X closes it, also with the thread scrolled under it");
}

// Send, then the same address at once, while the page's own delete of the pin's draft waits its 500 ms, and that delete
// never lands (harness.mjs dropDraftDeletes): the server removed the draft in the write that made the thread, so it is
// gone, and the composer does not open again
async function sendThenLeave() {
  await review(page, "/a/box/v/1");
  await drawn(page);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  const at = await middleOf(canvasOf(page), -30, 30);
  await page.mouse.click(at.x, at.y);
  await composer(page).waitFor({ timeout: 5000 });
  await composer(page).getByRole("textbox", { name: "Note" }).fill("Sent on the way out");
  await until(
    async () => {
      const [d] = await pinDrafts("box");
      return (d?.attachments?.length === 1 && d.body === "Sent on the way out") || JSON.stringify(d);
    },
    10_000,
    "the pin's draft never held its preview and text",
  );
  await dropDraftDeletes(page);
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const read = page.waitForResponse((r) => r.url().startsWith(`${BASE}/api/drafts?asset=box`));
  await review(page, "/a/box/v/1");
  await read;
  const sent = (await threadsOf("box")).filter((t) => t.comments[0].body === "Sent on the way out");
  if (sent.length !== 1) throw new Error(`the pin sent right before the page went: ${JSON.stringify(sent)}`);
  const left = await pinDrafts("box");
  if (left.length) throw new Error(`the sent pin's draft outlived its Send: ${JSON.stringify(left)}`);
  await drawn(page, "box v1 right after Send");
  await sleep(500);
  if (await composer(page).count()) throw new Error("the sent pin's composer opened again");
  ok("Send, then the same address at once, the page's delete of the draft dropped: one thread, its draft gone from the server, and the composer does not open again");
}

// ---- parts: Outdated on v2, the Notes toggle, a pin in compare panel B

const CAMERA = { position: [0, 0.9, 4], target: [0, 0.9, 0], fov: 28, projection: "perspective" };
const pinOn = (node, mesh, point) => ({
  kind: "model",
  pin: { point, normal: [0, 0, 1], node, mesh, triangle: 0, barycentric: [1, 0, 0], file: "original" },
  camera: CAMERA,
  view: { role: "model", size: [900, 600] },
});

async function statsDone(n) {
  await until(
    async () => (await owner("GET", `/api/assets/parts/-/versions/${n}/stats?role=model`)).state === "done",
    60_000,
    `parts v${n}'s stats are not made`,
  );
}

async function outdated() {
  await statsDone(1);
  await statsDone(2);
  const hand = await owner("POST", "/api/assets/parts/-/threads", {
    version: 1,
    fileRole: "model",
    anchor: pinOn("figure/hand_L", "hand_L", [0.25, 0.79, 0.02]),
    body: "the left hand",
  });
  const head = await owner("POST", "/api/assets/parts/-/threads", {
    version: 1,
    fileRole: "model",
    anchor: pinOn("figure/head", "head", [0, 1.6, 0.11]),
    body: "the head",
  });
  await review(page, "/a/parts/v/2");
  await drawn(page);
  await marker(page, 2).waitFor({ timeout: 10_000 });
  await sleep(300);
  if (await marker(page, 1).count()) throw new Error("the outdated hand_L pin shows on v2");
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const handThread = page.locator(`article[data-thread="${hand.id}"]`);
  const headThread = page.locator(`article[data-thread="${head.id}"]`);
  await handThread.getByText("Outdated", { exact: true }).waitFor({ timeout: 5000 });
  if (await headThread.getByText("Outdated", { exact: true }).count()) throw new Error("the head pin is listed Outdated");
  ok("on v2 of parts the hand_L pin written on v1 is hidden and listed Outdated; the head pin shows as marker 2 and is not Outdated");
  return { hand, head };
}

async function notesToggle({ head }) {
  await owner("PATCH", `/api/threads/${head.id}`, { resolved: true });
  await review(page, "/a/parts/v/2");
  await drawn(page);
  await sleep(500);
  if ((await marker(page, 1).count()) + (await marker(page, 2).count())) throw new Error("a resolved or outdated pin shows with Notes off");
  if (await noteRows(page).count()) throw new Error(`the right column lists ${JSON.stringify(await noteRows(page).allInnerTexts())} with Notes off`);
  await toolbar(page).getByRole("button", { name: "Notes" }).click();
  await marker(page, 1).waitFor({ timeout: 5000 });
  await marker(page, 2).waitFor({ timeout: 5000 });
  // the right column lists both; choosing one there opens its thread as its pin does
  await until(async () => (await noteRows(page).count()) === 2, 5000, "the right column does not list the two notes with Notes on");
  const headRow = noteRows(page).filter({ hasText: "the head" });
  await headRow.click();
  await details(page).locator(`[data-thread="${head.id}"]`).waitFor({ timeout: 5000 });
  if ((await headRow.getAttribute("aria-selected")) !== "true" || (await marker(page, 2).getAttribute("aria-current")) !== "true")
    throw new Error("the head note chosen in the list is not the chosen note");
  ok(
    "Notes off hides the resolved head pin and the outdated hand_L pin, and the right column lists none; Notes on shows and lists both, and the head note chosen in the list opens there",
  );
}

async function comparePanelB() {
  await review(page, "/a/parts/v/2?panels=2&p2=parts~1~model~three");
  await drawn(page);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  const at = await middleOf(canvasOf(page, "B"));
  await page.mouse.click(at.x, at.y);
  await composer(page).waitFor({ timeout: 5000 });
  await until(
    async () => (await pinDrafts("parts")).some((d) => d.key.startsWith("new:parts/1:pin:") && d.attachments?.length === 1),
    10_000,
    "no pin draft on v1",
  );
  await composer(page).getByRole("textbox", { name: "Note" }).fill("On panel B");
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const threads = await threadsOf("parts");
  const [t] = threads.filter((x) => x.comments[0].body === "On panel B");
  if (t?.version !== 1 || JSON.stringify(t.anchor.page) !== JSON.stringify({ asset: "parts", version: 2 }))
    throw new Error(`the pin in panel B: ${JSON.stringify(t)}`);
  // its pin shows on panel B, which shows the version it was made on, and not on panel A (v2): there it shows none, as
  // the hand_L note is outdated on v2 and the head note resolved
  const n = threads.filter((x) => x.anchor?.kind === "model").findIndex((x) => x.id === t.id) + 1;
  await marker(page, n, "B").waitFor({ timeout: 5000 });
  await sleep(300);
  const onA = await panel(page, "A").locator("[data-pin]").count();
  if (onA) throw new Error(`panel A (v2) shows ${onA} pins beside panel B (v1), the note's version`);
  ok(`a pin in compare panel B (parts v1, beside v2) goes on v1, its anchor's page naming parts v2; its marker ${n} shows on B and none on A`);
}

// ---- figure: a note on one file of a version shows on the panel of that file; Go to view after a reload

const FAR_CAMERA = { position: [1.8, 1.2, 3], target: [0, 0, 0], fov: 28, projection: "perspective" };
let farNote;

// a pin note made on figure v1's far file (box.glb) shows on the panel that draws that file, not on one that draws the
// version's model; the list of notes names the panel
async function pinOnItsFile() {
  farNote = await owner("POST", "/api/assets/figure/-/threads", {
    version: 1,
    fileRole: "lod:far",
    anchor: { ...pinOn("box", "box", [0.3, 0.1, 0.5]), camera: FAR_CAMERA, view: { role: "lod:far", size: [900, 600] } },
    body: "on the far file",
  });
  await review(page, "/a/figure/v/1?panels=2&p2=figure~1~lod:far~three");
  await drawn(page);
  await marker(page, 1, "B").waitFor({ timeout: 10_000 });
  await sleep(300);
  const onA = await panel(page, "A").locator("[data-pin]").count();
  if (onA || (await noteRows(page).count()) !== 1) throw new Error(`a note on the far file: ${onA} pins on panel A (the model), ${await noteRows(page).count()} notes listed`);
  ok("a pin note on figure v1's far file shows on panel B, which draws that file, and not on panel A, which draws v1's model");
}

// Go to view of that note from Conversation, after a reload of 2 panels that both draw the model (the address names
// panel A's source): panel A draws the far file, and the address says so, in role and p1, and the note's pin shows
async function goToViewAfterReload() {
  await review(page, "/a/figure/v/1?panels=2&p2=figure~1~model~three");
  await drawn(page);
  await page.reload();
  await drawn(page, "after a reload");
  if (query(page).p1 !== "figure~1~model~three") throw new Error(`after a reload of 2 panels: ${page.url()}`);
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await page.locator(`article[data-thread="${farNote.id}"]`).getByRole("link", { name: "Go to view" }).click();
  await until(async () => query(page).role === "lod:far", 10_000, `Go to view left the address at ${page.url()}`);
  await drawn(page, "Go to view of the far file's note");
  const label = await canvasOf(page).getAttribute("aria-label");
  if (query(page).p1 !== "figure~1~lod:far~three" || !label.startsWith("lod:far: ")) throw new Error(`Go to view of the far file's note: ${page.url()}, panel A "${label}"`);
  await marker(page, 1).waitFor({ timeout: 5000 });
  ok(`Go to view of the far file's note after a reload of 2 panels: role=lod:far and p1=${query(page).p1}, panel A draws "${label}" with the note's pin`);
}

// ---- crate: a pin behind the surface, and a pin in orthographic

// a pin whose point is behind the surface from the camera shows at 40 %, and says so; from the other side, the other
const FRONT = [0.2, 0.1, 0.5];
const BACK = [0.2, 0.1, -0.5];
const looking = (z) => `${[0, 0, z, 0, 0, 0, 28].map((v) => v.toFixed(3)).join(",")}`;
async function behindTheSurface() {
  const made = [];
  for (const [point, body] of [
    [FRONT, "the front"],
    [BACK, "the back"],
  ])
    made.push(await owner("POST", "/api/assets/crate/-/threads", { version: 1, fileRole: "model", anchor: pinOn("box", "box", point), body }));
  const behind = async (n) => {
    const pin = marker(page, n);
    const [label, opacity] = [await pin.getAttribute("aria-label"), await pin.evaluate((el) => getComputedStyle(el).opacity)];
    return label.endsWith("behind the surface") && opacity === "0.4" ? true : label.includes("behind") || opacity !== "1" ? `"${label}" at ${opacity}` : false;
  };
  for (const [z, front, back] of [
    [4, 1, 2],
    [-4, 2, 1],
  ]) {
    await review(page, `/a/crate/v/1?cam=${looking(z)}`);
    await drawn(page);
    await marker(page, front).waitFor({ timeout: 10_000 });
    await marker(page, back).waitFor({ timeout: 10_000 });
    await until(async () => (await behind(back)) === true, 5000, `from z ${z}, pin ${back} is not shown behind the surface (${await behind(back)})`);
    if ((await behind(front)) !== false) throw new Error(`from z ${z}, pin ${front} is shown ${await behind(front)}`);
  }
  for (const t of made) await owner("PATCH", `/api/threads/${t.id}`, { resolved: true });
  ok('a pin behind the box from the camera shows at 40 % and reads "behind the surface", the one in front at full; from behind the box, the other way round');
}

// a pin in orthographic, end to end: its anchor keeps the orthographic camera and its height, its marker sits where
// that camera puts its point, and Go to this note's view goes back to orthographic, where its arrow shows
async function orthoPin() {
  await review(page, "/a/crate/v/1?ortho=1");
  await drawn(page);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  const at = await middleOf(canvasOf(page), 20, 10);
  await page.mouse.click(at.x, at.y);
  await composer(page).waitFor({ timeout: 5000 });
  await composer(page).getByRole("radio", { name: "Arrow" }).click();
  await dragFrom(page, await middleOf(canvasOf(page), -120, -80), await middleOf(canvasOf(page), 10, 0));
  await composer(page).getByRole("radio", { name: "Arrow" }).click();
  await until(
    async () => {
      const [d] = await pinDrafts("crate");
      return d?.attachments?.length === 1 && d.data?.shapes?.length === 1;
    },
    10_000,
    "the orthographic pin's draft never held its preview and arrow",
  );
  await composer(page).getByRole("textbox", { name: "Note" }).fill("In orthographic");
  await composer(page).getByRole("button", { name: "Send" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const threads = await threadsOf("crate");
  const t = threads.find((x) => x.comments[0].body === "In orthographic");
  const { camera } = t?.anchor ?? {};
  if (camera?.projection !== "orthographic" || !(camera.height > 0)) throw new Error(`the orthographic pin's anchor: ${JSON.stringify(t?.anchor)}`);
  const n = threads.filter((x) => x.anchor?.kind === "model").findIndex((x) => x.id === t.id) + 1;
  await marker(page, n).waitFor({ timeout: 5000 });
  await liveMarks(page).first().waitFor({ timeout: 5000 });
  const off = await markerOff(page, n, camera, t.anchor.pin.point);
  if (!(off <= 2)) throw new Error(`marker ${n} is ${off.toFixed(2)} px from where the orthographic camera puts the pin`);
  // perspective is another view: the arrow goes; Go to this note's view brings orthographic and the arrow back
  await viewerBox(page).focus();
  await page.keyboard.press("o");
  await details(page).getByText("Marks show at the note's view").waitFor({ timeout: 5000 });
  if ((await liveMarks(page).count()) !== 0) throw new Error("the arrow still shows in perspective");
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await liveMarks(page).first().waitFor({ timeout: 5000 });
  const back = await markerOff(page, n, camera, t.anchor.pin.point);
  if (query(page).ortho !== "1" || !(back <= 2)) throw new Error(`Go to this note's view: ${page.url()}, marker ${n} ${back.toFixed(2)} px off`);
  ok(
    `a pin in orthographic keeps its camera (height ${camera.height.toFixed(3)} m); marker ${n} sits ${off.toFixed(2)} px from its point; in perspective its arrow goes, and Go to this note's view brings back ortho=1, the arrow and the marker (${back.toFixed(2)} px)`,
  );
}

// a note made in the fake profile's look with a setting that look does not know: Go to view opens its look and its
// settings, leaving that one out with a toast
async function settingsLeftOut() {
  const fake = join(server.files, "fake-profile");
  mkdirSync(fake);
  copyFileSync(await buildProfile("fake"), join(fake, "index.js"));
  const cli = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });
  addProfile(server, "fake", { form: "file", path: join(fake, "index.js"), entry: "index.js", title: "Fake look" });
  cli("profile", "record", "fake", "--dir", fake, "--entry", "index.js", "--source", '{"note":"the fake profile"}', "--owner");
  const [{ build }] = await owner("GET", "/api/profiles/fake/builds?limit=1");
  const anchor = {
    kind: "model",
    pin: { point: [0.3, 0.1, 0.5], normal: [0, 0, 1], node: "box", mesh: "box", triangle: 8, barycentric: [1, 0, 0], file: "original" },
    camera: { position: [1.8, 1.2, 3], target: [0, 0, 0], fov: 28, projection: "perspective" },
    view: { role: "model", size: [900, 600], profile: { id: "fake", build, settings: { tint: "red", nosuch: 1 } } },
  };
  const t = await owner("POST", "/api/assets/box/-/threads", { version: 1, fileRole: "model", anchor, body: "in the fake look" });
  await page.goto(`${BASE}/a/box/v/1`);
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await page.locator(`article[data-thread="${t.id}"]`).getByRole("link", { name: "Go to view" }).click();
  await page.getByText("Settings this look does not know were left out").waitFor({ timeout: 15_000 });
  await page.getByText("nosuch", { exact: true }).waitFor();
  await drawn(page, "the fake look's note");
  const q = query(page);
  const settings = q.ps && JSON.parse(Buffer.from(q.ps, "base64url").toString());
  if (q.profile !== `fake:${build}` || JSON.stringify(settings) !== JSON.stringify({ tint: "red" }) || q.cam !== "1.800,1.200,3.000,0.000,0.000,0.000,28.000") {
    throw new Error(`Go to view of a note in the fake look: ${page.url()}`);
  }
  ok(
    'Go to view of a note made in the fake look opens that build with its settings, leaves out "nosuch" with a toast naming it, and puts the camera at the note\'s',
  );
  return build;
}

// a pin in a game look with an override view on, which hides the panel's own canvas and draws on one of Spiffa's in its
// place: N over the model pins there, with the panel's size
async function pinInOverrideView(build) {
  await review(page, `/a/box/v/1?profile=fake:${build}&o=clay`);
  await drawn(page, "the fake look in Clay");
  const at = await middleOf(panel(page), 15, 20);
  await page.mouse.move(at.x, at.y);
  await viewerBox(page).focus();
  await page.keyboard.press("n");
  await composer(page).waitFor({ timeout: 5000 });
  let draft;
  await until(
    async () => {
      [draft] = await pinDrafts("box");
      return Boolean(draft);
    },
    5000,
    "no pin draft in the fake look's Clay view",
  );
  const { view } = draft.anchor;
  if (
    view.override !== "clay" ||
    view.profile?.id !== "fake" ||
    view.profile.build !== build ||
    JSON.stringify(view.size) !== JSON.stringify([Math.round(at.box.width), Math.round(at.box.height)])
  )
    throw new Error(`the pin in the fake look's Clay view: ${JSON.stringify(draft.anchor)}, the panel ${at.box.width}×${at.box.height}`);
  await composer(page).getByRole("button", { name: "Cancel" }).click();
  await until(async () => (await pinDrafts("box")).length === 0, 5000, "Cancel left the pin's draft");
  ok(
    `N over the model in the fake look's Clay view (its own canvas hidden) makes a pin with the panel's size ${view.size.join(" × ")}, the override and the look`,
  );
}

// a pin made after Tint Red in the Settings popover, live on the panel, records the settings the panel draws then
async function pinAfterSettings(build) {
  await review(page, `/a/box/v/1?profile=fake:${build}`);
  await drawn(page, "the fake look");
  await toolbar(page).getByRole("button", { name: "Settings" }).click();
  const popover = page.getByRole("dialog", { name: "Settings" });
  await popover.getByRole("button", { name: /Tint$/ }).click();
  await page.getByRole("option", { name: "Red", exact: true }).click();
  await page.getByRole("listbox", { name: "Tint" }).waitFor({ state: "detached", timeout: 5000 });
  await page.keyboard.press("Escape");
  await popover.waitFor({ state: "hidden", timeout: 5000 });
  await drawn(page, "the fake look in red");
  const at = await middleOf(panel(page), 15, 20);
  await page.mouse.move(at.x, at.y);
  await viewerBox(page).focus();
  await page.keyboard.press("n");
  await composer(page).waitFor({ timeout: 5000 });
  let draft;
  await until(
    async () => {
      [draft] = await pinDrafts("box");
      return Boolean(draft);
    },
    5000,
    "no pin draft after Tint Red",
  );
  const { profile } = draft.anchor.view;
  if (profile?.build !== build || JSON.stringify(profile.settings) !== JSON.stringify({ tint: "red" }))
    throw new Error(`the pin after Tint Red: ${JSON.stringify(draft.anchor.view)}`);
  await composer(page).getByRole("button", { name: "Cancel" }).click();
  await until(async () => (await pinDrafts("box")).length === 0, 5000, "Cancel left the pin's draft");
  ok("a pin made after Tint Red in the Settings popover records the settings the panel draws, {tint: red}");
}

// ---- lods: pins made with As in the game on

// from 12 m the fake's pickLod draws the far file, box.glb about the origin; the first view, nearer, the model
const FAR_VIEW = "0.000,0.000,12.000,0.000,0.000,0.000,28.000";

// a pin made As in the game names the file the game drew, and once sent it shows on the panel it was made on, and in
// the list of notes, whichever file the address's role names: the far file's from 12 m on a panel whose role is the
// model, the model's from near on one whose role is the far file. As in the game off, only the role's file's note shows.
async function pinsAsInTheGame(build) {
  const pinHere = async (body) => {
    const at = await middleOf(panel(page));
    await page.mouse.move(at.x, at.y);
    await viewerBox(page).focus();
    await page.keyboard.press("n");
    await composer(page).waitFor({ timeout: 5000 });
    await until(async () => (await pinDrafts("lods"))[0]?.attachments?.length === 1, 10_000, `no pin draft with its picture for "${body}"`);
    await composer(page).getByRole("textbox", { name: "Note" }).fill(body);
    await composer(page).getByRole("button", { name: "Send" }).click();
    await composer(page).waitFor({ state: "detached", timeout: 10_000 });
    await until(async () => (await pinDrafts("lods")).length === 0, 5000, `the draft of "${body}" stayed after Send`);
    const threads = await threadsOf("lods");
    const t = threads.find((x) => x.comments[0].body === body);
    return { t, n: threads.filter((x) => x.anchor?.kind === "model").findIndex((x) => x.id === t?.id) + 1 };
  };
  const pinsOnA = () => panel(page, "A").locator("[data-pin]").count();

  await review(page, `/a/lods/v/1?profile=fake:${build}&lod=game&cam=${FAR_VIEW}`);
  await drawn(page, "As in the game from 12 m");
  await page.getByText(/^The game draws Far at this distance/).waitFor({ timeout: 10_000 });
  const far = await pinHere("from afar");
  if (far.t?.anchor.view.role !== "lod:far" || far.t.fileRole !== "lod:far" || far.t.anchor.pin.node !== "box")
    throw new Error(`the pin As in the game from 12 m: ${JSON.stringify(far.t)}`);
  await marker(page, far.n).waitFor({ timeout: 5000 });
  if ((await pinsOnA()) !== 1 || (await noteRows(page).count()) !== 1)
    throw new Error(`from 12 m: ${await pinsOnA()} pins on panel A, ${await noteRows(page).count()} notes listed`);

  await review(page, `/a/lods/v/1?profile=fake:${build}&lod=game&role=lod:far`);
  await drawn(page, "As in the game near, from the far file");
  await page.getByText(/^The game draws Model at this distance/).waitFor({ timeout: 10_000 });
  const near = await pinHere("from near");
  if (near.t?.anchor.view.role !== "model" || near.t.fileRole !== "model") throw new Error(`the pin As in the game near: ${JSON.stringify(near.t)}`);
  await marker(page, near.n).waitFor({ timeout: 5000 });
  await marker(page, far.n).waitFor({ timeout: 5000 });
  if ((await pinsOnA()) !== 2 || (await noteRows(page).count()) !== 2)
    throw new Error(`near, role=lod:far: ${await pinsOnA()} pins on panel A, ${await noteRows(page).count()} notes listed`);

  await review(page, `/a/lods/v/1?profile=fake:${build}&role=lod:far`);
  await drawn(page, "the far file, As in the game off");
  await marker(page, far.n).waitFor({ timeout: 10_000 });
  await sleep(300);
  if ((await pinsOnA()) !== 1 || (await noteRows(page).count()) !== 1)
    throw new Error(`As in the game off, role=lod:far: ${await pinsOnA()} pins on panel A, ${await noteRows(page).count()} notes listed`);
  ok(
    `As in the game, a pin from 12 m names the far file the game drew and a pin from near the model; each shows on panel A (markers ${far.n} and ${near.n}) and in the list, whether the role is the model or the far file; As in the game off, role=lod:far shows the far file's note only`,
  );
}

try {
  server = await startServer("notes-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const dir = fixtures();
  seedModel(server, "box", { model: join(dir, "box.glb") }, { name: "Box" });
  seedModel(server, "parts", { model: join(dir, "parts-v1.glb") }, { name: "Parts" });
  seedModel(server, "parts", { model: join(dir, "parts-v2.glb") });
  seedModel(server, "figure", { model: join(dir, "parts-v1.glb"), "lod:far": join(dir, "box.glb") }, { name: "Figure" });
  seedModel(server, "crate", { model: join(dir, "box.glb") }, { name: "Crate" });
  seedModel(server, "lods", { model: join(dir, "parts-v1.glb"), "lod:far": join(dir, "box.glb") }, { name: "Lods" });

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();

  await pinWithPreview();
  await arrowMark();
  const t = await sendPin();
  await markerAndView(t);
  await conversation(t);
  await keyN();
  await reloadRestores();
  await abortedSend();
  await phoneDrawer();
  await sendThenLeave();
  const parts = await outdated();
  await notesToggle(parts);
  await comparePanelB();
  await pinOnItsFile();
  await goToViewAfterReload();
  await behindTheSurface();
  await orthoPin();
  const build = await settingsLeftOut();
  await pinInOverrideView(build);
  await pinAfterSettings(build);
  await pinsAsInTheGame(build);

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
