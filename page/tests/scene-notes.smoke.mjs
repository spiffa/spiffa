// Scene notes (ui-spec.md section 20) in headless Chromium, drawing WebGL2 on SwiftShader, against a
// server whose home the seeder wrote (fixtures/scene.mjs, as scene.smoke.mjs seeds it): scene-test-straight, whose path
// runs straight along +z from z -50 (0 m along it) to z 50 (100 m), 4 m wide, its left +x. Through the scene content
// (viewer/scene/content.js) it drives the host's composer, Screenshot and notes layer. It checks, each by what the page
// posts and stores: a Pin in Map with its path place, the prop nearest it and its preview; a Span; an Area of 4 corners closed with Enter; an
// arrow on a Map note kept in world XZ metres and drawn at its world place after a pan; Adjust on p1, which moves the
// prop's pixels before Send; a Screenshot with a pin on the path; a pin in compare panel B on B's version with the page
// in its anchor; the notes again after a reload, and Go to view; a note at the data's Gate camera and Go to view back
// to it; then v3, whose path moved 1 m and lost p1: the pin
// shows the moved marker, the Adjust never shows on the canvas (Notes on too) and is Outdated in Conversation, and Go to
// view on the imported note (no view, a perspective camera) opens 3D; and a Map note's arrow over its picture in the
// composer and in Conversation. Screen points come from the panel's projection of
// known world points (harness.mjs project, the math of render/panel.js project).
//   node page/tests/scene-notes.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/scene-notes.smoke.lock node page/tests/scene-notes.smoke.mjs
// Screenshots go to page/tests/out/scene-notes-*.png.
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { BLANK, dragFrom, launch, notOk, ok, pngInfo, project, run, sharp, shot, sleep, startServer } from "./harness.mjs";
import { NOTE, SLUG, WIDTH, writeMovedScene, writeSceneSpec } from "./fixtures/scene.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, cloudflared's metrics
const PORT = 7806;
const TUNNEL_PORT = 7807;
const METRICS = 7808;
const BASE = `http://127.0.0.1:${PORT}`;
const THREADS = `/api/assets/${SLUG}/-/threads`;
// the props as the fixture places them on the ground
const P1 = [10, 20];

let server;
let browser;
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

const query = (page) => Object.fromEntries(new URL(page.url()).searchParams);
const viewerBox = (page) => page.getByRole("application", { name: /^Scene / });
const panel = (page, label = "A") => viewerBox(page).locator(`[data-panel="${label}"]`);
const toolbar = (page) => page.getByRole("toolbar", { name: "Scene viewer" });
const tool = (page, name) => toolbar(page).getByRole("radio", { name, exact: true });
const composer = (page) => page.getByRole("region", { name: /^New note / });
const marker = (page, n, label = "A") => panel(page, label).locator(`[data-pin="${n}"]`);

// a Map camera over (x, z), showing `height` metres up and down, as the address's cam keeps it (8 fields), and as the
// rig places it: top-down, +z up the screen
const mapAt = (x, z, height) => ({ position: [x, 300, z], target: [x, 0, z], fov: 50, projection: "orthographic", height, up: [0, 0, 1] });
const camParam = (c) => [...c.position, ...c.target, c.fov, c.height].join(",");
// the address's cam read back as a Map camera
function mapOf(cam) {
  const v = cam.split(",").map(Number);
  return { position: v.slice(0, 3), target: v.slice(3, 6), fov: v[6], projection: "orthographic", height: v[7], up: [0, 0, 1] };
}

// version n's Review tab at `search`, once spiffaViewer.ready() has resolved (unless `ready` is false: a version whose
// draw list is missing never is), scrolled so that the whole canvas shows
async function review(page, n, search = "", { ready = true } = {}) {
  await page.goto(`${BASE}/a/${SLUG}/v/${n}${search}`);
  const tab = page.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
  await page.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  if (ready) await page.evaluate(() => window.spiffaViewer.ready());
  await viewerBox(page).evaluate((box) => box.scrollIntoView({ block: "end" }));
}

// where the world point lands on the page, through `camera` on the panel `label`
async function at(page, point, camera, label = "A") {
  const b = await panel(page, label).boundingBox();
  const p = project(camera, point, b);
  return { x: b.x + p.x, y: b.y + p.y };
}

// the next note the page posts, once it is answered: {status, sent (the request's JSON), thread (the answer)}
function posted(page) {
  return page
    .waitForResponse((r) => r.request().method() === "POST" && new URL(r.url()).pathname === THREADS, { timeout: 20_000 })
    .then(async (r) => ({ status: r.status(), sent: r.request().postDataJSON(), thread: await r.json() }));
}

// the composer's note written and sent with Ctrl+Enter once Send is enabled (its picture stored); answers posted's
async function sendNote(page, text) {
  const area = composer(page).getByRole("textbox", { name: "Note" });
  await area.fill(text);
  const send = composer(page).getByRole("button", { name: "Send" });
  await until(() => send.isEnabled(), 20_000, "the composer's Send stays disabled");
  const answer = posted(page);
  await area.press("Control+Enter");
  return answer;
}

const near = (a, b, within) => Math.abs(a - b) <= within;

// the root comment's attachment of `role` of a thread
const attachmentOf = (thread, role) => thread.comments[0].attachments.find((f) => f.role === role);

// panel A's picture now, as spiffaViewer captures it at the panel's size, raw RGBA
async function capturePanel(page) {
  const { width, height } = await panel(page).boundingBox();
  const size = { width: Math.round(width), height: Math.round(height) };
  const url = await page.evaluate((s) => window.spiffaViewer.capture(s), size);
  return sharp(Buffer.from(url.split(",")[1], "base64")).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
}

// how much two captures differ in a square of `half` pixels around (x, y): the mean of each channel's difference
function differenceAround(a, b, { x, y }, half) {
  let sum = 0;
  let n = 0;
  for (let j = Math.round(y - half); j <= Math.round(y + half); j++) {
    for (let i = Math.round(x - half); i <= Math.round(x + half); i++) {
      if (i < 0 || j < 0 || i >= a.info.width || j >= a.info.height) continue;
      const k = (j * a.info.width + i) * 4;
      for (let c = 0; c < 3; c++) sum += Math.abs(a.data[k + c] - b.data[k + c]);
      n += 3;
    }
  }
  return sum / n;
}

try {
  server = await startServer("scene-notes-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS, seed: await writeSceneSpec() });
  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));

  // ---- Pin in Map: the middle of the path's length, 3 m left of its centre line (1 m off its left edge)
  const pinMap = mapAt(0, 0, 40);
  await review(page, 1, `?cam=${camParam(pinMap)}`);
  await tool(page, "Pin").click();
  const pinSpot = await at(page, [3, 0, 0], pinMap);
  await page.mouse.click(pinSpot.x, pinSpot.y);
  await composer(page).waitFor({ timeout: 10_000 });
  const title = await composer(page).getByRole("heading").innerText();
  if (!/^New note at 50\.\d m along the path · left$/.test(title)) throw new Error(`the pin's composer is titled ${title}`);
  const firstLine = await composer(page).locator("[data-readout]").innerText();
  if (!/^50\.\d m along the path · left · 1\.\d m off its edge · .* · near p3 \(bucket\) /.test(firstLine)) throw new Error(`the pin's composer's first line: ${firstLine}`);
  await marker(page, "new").waitFor();
  await shot(page, "scene-notes-pin-1440-dark");
  const pin = await sendNote(page, "The ditch is too deep here.");
  const a = pin.sent.anchor;
  if (pin.status !== 201) throw new Error(`the pin's POST answered ${pin.status}`);
  if (a.kind !== "scene" || a.shape !== "point") throw new Error(`the pin's anchor: ${JSON.stringify(a)}`);
  if (a.camera?.projection !== "orthographic" || !(a.camera.height > 0)) throw new Error(`the pin's camera: ${JSON.stringify(a.camera)}`);
  if (!near(a.path.along, 50, 0.5) || a.path.side !== "left" || !near(a.path.fromEdge, 3 - WIDTH / 2, 0.1)) throw new Error(`the pin's path place: ${JSON.stringify(a.path)}`);
  if (a.near?.id !== "p3" || a.near.kind !== "bucket") throw new Error(`the pin's nearest prop: ${JSON.stringify(a.near)}`);
  if (a.view?.role !== "scene:7" || a.view.mode !== "map" || pin.sent.fileRole !== "scene:7") throw new Error(`the pin's view: ${JSON.stringify(a.view)}, file ${pin.sent.fileRole}`);
  if (!attachmentOf(pin.thread, "preview")) throw new Error(`the pin's thread has no preview: ${JSON.stringify(pin.thread.comments[0].attachments)}`);
  ok(`a Pin in Map at (3, 0, 0): "${title}", its first line the readout; its anchor is a point in an orthographic camera (height ${a.camera.height.toFixed(1)}) ${a.path.along.toFixed(2)} m along the path, left, ${a.path.fromEdge.toFixed(2)} m off its edge, near ${a.near.id}; 201 with a preview`);

  // ---- Span: from 20 m to 60 m along the path, 1 m left of its edge
  const spanMap = mapAt(0, -10, 60);
  await review(page, 1, `?cam=${camParam(spanMap)}`);
  await tool(page, "Span").click();
  for (const z of [-30, 10]) {
    const spot = await at(page, [3, 0, z], spanMap);
    await page.mouse.click(spot.x, spot.y);
  }
  await composer(page).waitFor({ timeout: 10_000 });
  await composer(page).getByRole("switch", { name: "Both sides" }).waitFor();
  await panel(page).locator('[data-note-shape="span"]').first().waitFor({ state: "attached" });
  await shot(page, "scene-notes-span-1440-dark");
  const span = await sendNote(page, "Mark this stretch for the gravel.");
  const s = span.sent.anchor;
  if (span.status !== 201 || s.shape !== "span" || !near(s.span.from, 20, 0.5) || !near(s.span.to, 60, 0.5) || s.span.side !== "left") {
    throw new Error(`the span: ${span.status} ${JSON.stringify(s)}`);
  }
  ok(`a Span from 20 m to 60 m along the path: span {from ${s.span.from.toFixed(2)}, to ${s.span.to.toFixed(2)}, side left}, 201`);

  // ---- Area: 4 corners on the field at the path's left, closed with Enter
  const areaMap = mapAt(25, -15, 40);
  await review(page, 1, `?cam=${camParam(areaMap)}`);
  await tool(page, "Area").click();
  const corners = [
    [20, -20],
    [30, -20],
    [30, -10],
    [20, -10],
  ];
  for (const [x, z] of corners) {
    const spot = await at(page, [x, 0, z], areaMap);
    await page.mouse.click(spot.x, spot.y);
  }
  await panel(page).locator('[data-note-shape="area-draft"]').waitFor({ state: "attached" });
  await page.keyboard.press("Enter");
  await composer(page).waitFor({ timeout: 10_000 });
  await shot(page, "scene-notes-area-1440-dark");
  const area = await sendNote(page, "This field floods in spring.");
  const r = area.sent.anchor;
  if (area.status !== 201 || r.shape !== "area" || r.area.length !== 4) throw new Error(`the area: ${area.status} ${JSON.stringify(r)}`);
  r.area.forEach(([x, z], i) => {
    if (!near(x, corners[i][0], 0.2) || !near(z, corners[i][1], 0.2)) throw new Error(`the area's corner ${i + 1}: ${x}, ${z}`);
  });
  ok(`an Area of 4 corners closed with Enter: area of ${r.area.length} (${r.area.map((c) => c.map((v) => v.toFixed(1)).join(" ")).join(", ")}), 201`);

  // ---- an arrow on a Map note: kept in world XZ metres, and drawn where its world points are after a pan
  const arrowMap = mapAt(0, 30, 40);
  await review(page, 1, `?cam=${camParam(arrowMap)}`);
  await tool(page, "Pin").click();
  const arrowPin = await at(page, [-10, 0, 30], arrowMap);
  await page.mouse.click(arrowPin.x, arrowPin.y);
  await composer(page).waitFor({ timeout: 10_000 });
  // the camera holds still until the pin's picture is taken
  await composer(page).getByRole("img", { name: "The view as the pin was placed" }).waitFor({ timeout: 20_000 });
  await composer(page).getByRole("radio", { name: "Arrow" }).click();
  const [from, to] = [
    [-12, 26],
    [-6, 34],
  ];
  await dragFrom(page, await at(page, [from[0], 0, from[1]], arrowMap), await at(page, [to[0], 0, to[1]], arrowMap));
  const arrow = panel(page).locator('[data-notes] [data-shape="arrow"] path').first();
  await arrow.waitFor({ state: "attached" });
  // the arrow's first point, in the panel's CSS pixels
  const startOf = async () => (await arrow.getAttribute("d")).match(/^M(-?[\d.]+),(-?[\d.]+)/).slice(1).map(Number);
  await composer(page).getByRole("radio", { name: "Arrow" }).click();
  const before = query(page).cam;
  const middle = await at(page, [0, 0, 30], arrowMap);
  await dragFrom(page, middle, { x: middle.x + 160, y: middle.y + 70 });
  await page.waitForFunction((was) => new URLSearchParams(location.search).get("cam") !== was, before, { timeout: 10_000 });
  await sleep(400);
  const panned = mapOf(query(page).cam);
  const b = await panel(page).boundingBox();
  const want = project(panned, [from[0], 0, from[1]], b);
  await until(
    async () => {
      const [x, y] = await startOf();
      return Math.hypot(x - want.x, y - want.y) <= 2 || `drawn at ${x}, ${y}, its world point at ${want.x.toFixed(1)}, ${want.y.toFixed(1)}`;
    },
    5000,
    "the arrow did not stay at its world place after the pan",
  );
  // the composer's picture shows the arrow too, where the note's camera put it (ui-spec.md section 18's preview)
  await composer(page).locator('[data-shape="arrow"]').first().waitFor({ state: "attached", timeout: 5000 });
  const marked = await sendNote(page, "Water runs this way.");
  const [shape] = marked.sent.data?.shapes ?? [];
  if (marked.status !== 201 || shape?.type !== "arrow" || shape.space !== "world-xz") throw new Error(`the arrow's note: ${JSON.stringify(marked.sent.data)}`);
  if (!near(shape.points[0][0], from[0], 0.3) || !near(shape.points[0][1], from[1], 0.3) || !near(shape.points[1][0], to[0], 0.3) || !near(shape.points[1][1], to[1], 0.3)) {
    throw new Error(`the arrow's points: ${JSON.stringify(shape.points)}`);
  }
  ok(`an arrow on a Map note is kept with space world-xz at (${shape.points.map((p) => p.map((v) => v.toFixed(1)).join(", ")).join(") → (")}), and after a pan is drawn at its world place`);

  // ---- Adjust on p1: Look selects it, Adjust opens the composer with the gizmo and the form; its pixels move before Send
  const adjustMap = mapAt(P1[0], P1[1], 24);
  await review(page, 1, `?cam=${camParam(adjustMap)}`);
  await tool(page, "Look").click();
  const p1 = await at(page, [P1[0], 0, P1[1]], adjustMap);
  await page.mouse.click(p1.x, p1.y);
  await panel(page).locator('[data-selected-prop="p1"]').waitFor({ state: "attached" });
  await tool(page, "Adjust").click();
  await composer(page).waitFor({ timeout: 10_000 });
  await panel(page).locator("[data-handle]").first().waitFor({ state: "attached" });
  const p1Box = await panel(page).boundingBox();
  const p1Spot = project(adjustMap, [P1[0], 0, P1[1]], p1Box);
  const still = await capturePanel(page);
  const field = (name) => composer(page).getByRole("textbox", { name });
  await field("Toward the path (m)").fill("2");
  await field("Toward the path (m)").press("Tab");
  await field("Turn (°)").fill("-30");
  await field("Turn (°)").press("Tab");
  await sleep(500);
  const movedPixels = await capturePanel(page);
  const changed = differenceAround(still, movedPixels, p1Spot, 12);
  if (!(changed > 8)) throw new Error(`p1's pixels did not move before Send (mean difference ${changed.toFixed(1)})`);
  await shot(page, "scene-notes-adjust-1440-dark");
  const adjust = await sendNote(page, "Pull the bench toward the path.");
  const j = adjust.sent.anchor;
  if (adjust.status !== 201 || j.shape !== "adjust" || j.adjust?.id !== "p1" || j.adjust.yaw !== -30 || j.target?.id !== "p1") throw new Error(`the Adjust: ${JSON.stringify(j)}`);
  // the move is in the path's frame at the prop (x across to the path's left, z along it): on this path, the scene's
  // axes; p1 is on the path's left, so 2 m toward the path is 2 m less x
  const movedTo = [P1[0] + j.adjust.move[0], P1[1] + j.adjust.move[2]];
  const edgeNow = P1[0] - WIDTH / 2;
  const edgeMoved = Math.abs(movedTo[0]) - WIDTH / 2;
  if (!near(edgeNow - edgeMoved, 2, 0.01) || !near(movedTo[1], P1[1], 0.01)) throw new Error(`the Adjust's move ${JSON.stringify(j.adjust.move)} puts p1 at ${movedTo}`);
  ok(`Adjust on p1 with Turn −30 and Toward the path 2: adjust {id: p1, yaw: -30, move: [${j.adjust.move.join(", ")}]}, p1 ${edgeMoved.toFixed(1)} m off the edge from ${edgeNow.toFixed(1)}; its pixels moved before Send (mean difference ${changed.toFixed(1)})`);

  // ---- Screenshot in Map with one pin on the path
  await review(page, 1);
  await toolbar(page).getByRole("button", { name: "Screenshot" }).click();
  const overlay = page.getByRole("dialog", { name: "Screenshot" });
  const picture = overlay.getByRole("img", { name: "The screenshot" });
  await until(() => picture.evaluate((img) => img.complete && img.naturalWidth > 0), 20_000, "the Screenshot's picture did not load");
  await overlay.getByRole("radio", { name: "Pin" }).click();
  const pb = await picture.boundingBox();
  await page.mouse.click(pb.x + pb.width / 2, pb.y + pb.height / 2);
  const pinRow = overlay.getByRole("listitem").first();
  const readout = await pinRow.locator("[data-readout]").innerText();
  if (!/^50\.\d m along the path · (left|right) · [\d.]+ m inside its edge · /.test(readout)) throw new Error(`the Screenshot pin's row begins ${readout}`);
  await overlay.getByRole("textbox", { name: "Pin 1" }).fill("the crest");
  const shotSend = overlay.getByRole("button", { name: "Send" });
  await until(() => shotSend.isEnabled(), 20_000, "the Screenshot's Send stays disabled");
  const shotAnswer = posted(page);
  await shotSend.click();
  const screenshot = await shotAnswer;
  const pinned = screenshot.sent.data?.pins?.[0];
  if (screenshot.status !== 201 || screenshot.sent.anchor.shape !== "screenshot") throw new Error(`the Screenshot: ${screenshot.status} ${JSON.stringify(screenshot.sent.anchor)}`);
  if (typeof pinned?.pin?.path?.along !== "number") throw new Error(`the Screenshot's pin: ${JSON.stringify(pinned)}`);
  const file = attachmentOf(screenshot.thread, "screenshot");
  const png = await pngInfo(Buffer.from(await (await fetch(`${BASE}/api/blobs/${file?.hash}`)).arrayBuffer()));
  if (file?.mime !== "image/png" || !(png.spread > BLANK)) throw new Error(`the Screenshot's picture: ${JSON.stringify(file)} ${JSON.stringify(png)}`);
  ok(`a Screenshot in Map with one pin on the path: anchor shape screenshot, a ${png.width} × ${png.height} PNG screenshot, pins[0].pin.path.along ${pinned.pin.path.along.toFixed(1)}; its row begins "${readout}"`);

  // ---- a pin in compare panel B: on B's version (v1), with the page's (v2) in its anchor
  const compareMap = mapAt(0, -20, 40);
  await review(page, 2, `?panels=2&p2=${SLUG}~1~scene:7~three&cam=${camParam(compareMap)}`, { ready: false });
  // panel B's draw list is in once the readout reads the path under the pointer there
  const inB = await at(page, [-5, 0, -20], compareMap, "B");
  await page.mouse.move(inB.x, inB.y);
  await page.waitForFunction(() => / m along the path · /.test(document.querySelector("[data-readout]")?.textContent ?? ""), null, { timeout: 30_000 });
  await tool(page, "Pin").click();
  await page.mouse.click(inB.x, inB.y);
  await composer(page).waitFor({ timeout: 10_000 });
  const compared = await sendNote(page, "Seen beside the imported version.");
  if (compared.status !== 201 || compared.sent.version !== 1 || compared.sent.anchor.page?.asset !== SLUG || compared.sent.anchor.page.version !== 2) {
    throw new Error(`the pin in panel B: ${compared.status} version ${compared.sent.version}, page ${JSON.stringify(compared.sent.anchor.page)}`);
  }
  if (compared.thread.version !== 1) throw new Error(`the pin in panel B is on v${compared.thread.version}`);
  ok(`a pin in compare panel B lands on B's v1 with page {asset: ${SLUG}, version: 2}`);

  // ---- after a reload the layer shows the notes; Go to view on the pin's card restores Map and the camera
  const onV1 = (await server.owner("GET", `${THREADS}?on=1`)).filter((t) => t.anchor?.kind === "scene");
  const pinNumber = onV1.findIndex((t) => t.id === pin.thread.id) + 1;
  const adjustNumber = onV1.findIndex((t) => t.id === adjust.thread.id) + 1;
  await review(page, 1);
  await marker(page, pinNumber).waitFor({ timeout: 10_000 });
  await panel(page).locator('[data-note-shape="span"]').first().waitFor({ state: "attached" });
  await panel(page).locator('[data-note-shape="area"]').first().waitFor({ state: "attached" });
  // the Adjust's pin stands at p1's place, under the bench: its own prop never hides it (its behind check is the scene's)
  await sleep(1000);
  const adjustLabel = await marker(page, adjustNumber).getAttribute("aria-label");
  if (adjustLabel.includes("behind")) throw new Error(`the Adjust's pin under its own prop: ${adjustLabel}`);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "scene-notes-layer-1440-dark");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => window.spiffaViewer.ready());
  await sleep(600);
  await shot(page, "scene-notes-layer-390-dark");
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the notes scroll the page sideways at 390 px");
  await page.setViewportSize({ width: 1440, height: 900 });
  await toolbar(page).getByRole("radio", { name: "3D" }).click();
  await page.waitForFunction(() => new URLSearchParams(location.search).get("mode") === "3d", null, { timeout: 5000 });
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  // the Map note's card shows its arrow over its picture, at its world points through the note's camera
  const cardArrow = page.locator("article", { hasText: "Water runs this way." }).locator('[data-shape="arrow"] path').first();
  await cardArrow.waitFor({ state: "attached", timeout: 10_000 });
  const [cardX, cardY] = (await cardArrow.getAttribute("d")).match(/^M(-?[\d.]+),(-?[\d.]+)/).slice(1).map(Number);
  const [pictureWidth, pictureHeight] = marked.sent.anchor.view.size;
  const onPicture = project({ ...marked.sent.anchor.camera, up: [0, 0, 1] }, [shape.points[0][0], 0, shape.points[0][1]], { width: pictureWidth, height: pictureHeight });
  if (Math.hypot(cardX - onPicture.x, cardY - onPicture.y) > 1) throw new Error(`the card's arrow starts at ${cardX}, ${cardY}, its world point on the picture at ${onPicture.x}, ${onPicture.y}`);
  ok(`the Map note's arrow shows in its composer's picture and over its card's picture in Conversation, at its world point through the note's camera (${cardX.toFixed(1)}, ${cardY.toFixed(1)})`);
  await page.locator("article", { hasText: "The ditch is too deep here." }).getByRole("link", { name: "Go to view" }).click();
  // the address's cam: the note's place, target, field of view and, a map's, its height
  const camera = a.camera;
  const noted = [...camera.position, ...camera.target, camera.fov, camera.height];
  await until(
    () => {
      const q = query(page);
      if (q.mode === "3d" || !q.cam) return `mode ${q.mode}, cam ${q.cam}`;
      const v = q.cam.split(",").map(Number);
      const off = v.length === noted.length ? Math.max(...noted.map((n, i) => Math.abs(n - v[i]))) : Infinity;
      return off <= 0.01 || `cam ${q.cam}, the note's ${noted.join(",")}`;
    },
    10_000,
    "Go to view did not restore Map and the note's camera",
  );
  await page.evaluate(() => window.spiffaViewer.ready());
  ok(`after a reload the layer shows the notes (pin ${pinNumber}, the span, the area; the Adjust's pin "${adjustLabel}" in front of its prop); Go to view on the pin's card restores Map and its camera (cam ${query(page).cam})`);

  // ---- a note at a camera the data defines (the draw list's own Gate, fixtures/scene.mjs STYLE_OWN): its anchor keeps
  // the camera's id, and Go to view from Map goes back to it, in 3D with preset=gate
  await review(page, 1, "?preset=gate");
  await until(() => (query(page).preset === "gate" && query(page).mode === "3d") || page.url(), 10_000, "?preset=gate did not open the gate in 3D");
  const gateBox = await panel(page).boundingBox();
  await tool(page, "Pin").click();
  // the path 10 m or so ahead of the gate, under the canvas's middle
  await page.mouse.click(gateBox.x + gateBox.width / 2, gateBox.y + gateBox.height * 0.7);
  await composer(page).waitFor({ timeout: 10_000 });
  const gateNote = await sendNote(page, "Seen from the gate.");
  if (gateNote.status !== 201 || gateNote.sent.anchor.camera?.name !== "gate") throw new Error(`the gate's note: ${gateNote.status} ${JSON.stringify(gateNote.sent.anchor.camera)}`);
  await toolbar(page).getByRole("radio", { name: "Map" }).click();
  await until(() => query(page).mode !== "3d" && !query(page).preset, 5000, "Map did not leave the gate");
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await page.locator("article", { hasText: "Seen from the gate." }).getByRole("link", { name: "Go to view" }).click();
  await until(() => (query(page).preset === "gate" && query(page).mode === "3d") || `preset ${query(page).preset}, mode ${query(page).mode}`, 10_000, "Go to view did not go back to the gate");
  await page.evaluate(() => window.spiffaViewer.ready());
  ok(`a note at the data's Gate keeps camera {name: "gate"}, and Go to view from Map goes back to it: preset=gate in 3D`);

  // ---- v3: the path 1 m to the left and p1 gone; the pin shows the moved marker, the Adjust is Outdated
  const later = join(server.files, "scene-v3");
  mkdirSync(later);
  const files = await writeMovedScene(later);
  run(server.bin, ["publish", SLUG, "--file", `scene:7=${files.drawList}`, "--file", `kit=${files.kit}`, "--as", "claude-code"], { cwd: server.home, env: server.env });
  const onV3 = (await server.owner("GET", `${THREADS}?on=3`)).filter((t) => t.anchor?.kind === "scene");
  const movedNumber = onV3.findIndex((t) => t.id === pin.thread.id) + 1;
  await review(page, 3);
  const movedPin = panel(page).locator(`[data-pin="${movedNumber}"][data-moved]`);
  await movedPin.waitFor({ timeout: 10_000 });
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "scene-notes-moved-1440-dark");
  // with Notes on, the outdated Adjust still never shows on the canvas: no pin at p1's old place, none outdated
  const adjustOnV3 = onV3.findIndex((t) => t.id === adjust.thread.id) + 1;
  const notesToggle = toolbar(page).getByRole("button", { name: "Notes" });
  await notesToggle.click();
  await until(async () => (await notesToggle.getAttribute("aria-pressed")) === "true", 5000, "Notes did not turn on");
  await movedPin.waitFor();
  await sleep(600);
  if (await marker(page, adjustOnV3).count()) throw new Error(`v3 with Notes on shows the outdated Adjust's pin ${adjustOnV3}`);
  if (await panel(page).locator('[data-pin][aria-label*="outdated"]').count()) throw new Error("v3 with Notes on shows an outdated pin");
  ok(`v3 with Notes on: the outdated Adjust (note ${adjustOnV3}) never shows on the canvas`);
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const adjustCard = page.locator("article", { hasText: "Pull the bench toward the path." });
  await adjustCard.getByText("Outdated", { exact: true }).waitFor({ timeout: 10_000 });
  await page.locator("article", { hasText: "The ditch is too deep here." }).getByText("Moved", { exact: true }).waitFor();
  ok(`v3 with the path 1 m to the left and p1 gone: pin ${movedNumber} shows the moved marker, its card says Moved, and the Adjust is listed as Outdated`);

  // ---- Go to view on the imported note (no view, a perspective camera named gone, which this scene's data does not
  // define) opens 3D, as its picture was made, from v3 in Map, at the note's own camera, saying why it names no camera
  if (query(page).mode === "3d") throw new Error("v3 opened in 3D, so Go to view cannot show it switches");
  const imported = (await server.owner("GET", THREADS)).find((t) => t.imported && t.comments[0]?.body === NOTE);
  if (!imported || imported.anchor.view || imported.anchor.camera.name !== "gone") throw new Error(`the imported note: ${JSON.stringify(imported?.anchor)}`);
  await page.locator("article", { hasText: NOTE }).getByRole("link", { name: "Go to view" }).click();
  const importedCamera = imported.anchor.camera;
  await until(
    () => {
      const q = query(page);
      const v = (q.cam ?? "").split(",").map(Number);
      if (q.mode !== "3d" || v.length !== 7) return `mode ${q.mode}, cam ${q.cam}`;
      const off = Math.max(...[...importedCamera.position, ...importedCamera.target].map((n, i) => Math.abs(n - v[i])));
      return off <= 1.5 || `cam ${q.cam}, the note's ${importedCamera.position},${importedCamera.target}`;
    },
    10_000,
    "Go to view on the imported note did not open 3D with its perspective camera",
  );
  await page.evaluate(() => window.spiffaViewer.ready());
  if ((await toolbar(page).getByRole("radio", { name: "3D" }).getAttribute("aria-checked")) !== "true") throw new Error("the toolbar does not say 3D");
  await page.getByText("gone: this camera is not in this scene's data", { exact: true }).waitFor({ timeout: 5000 });
  await until(() => !query(page).preset || `preset ${query(page).preset}`, 5000, "Go to view on the imported note kept its preset");
  // the note's own camera still, once the preset the data does not define is dropped
  await sleep(500);
  const kept = query(page).cam.split(",").map(Number);
  const drift = Math.max(...[...importedCamera.position, ...importedCamera.target].map((n, i) => Math.abs(n - kept[i])));
  if (drift > 1.5) throw new Error(`after the preset went the camera is ${query(page).cam}, not the note's`);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "scene-notes-imported-go-to-1440-dark");
  ok(`Go to view on the imported note (no view, a perspective camera named gone) opens 3D with its camera (cam ${query(page).cam}), no preset, and says "gone: this camera is not in this scene's data"`);

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
