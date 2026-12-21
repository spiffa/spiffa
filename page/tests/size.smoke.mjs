// Size, the 1.8 m figure, the Unlit view and budgets in Stats (ui-spec.md sections 18 and 26), in headless Chromium
// drawing WebGL2 on SwiftShader, against a seeded server of its own: box (box.glb, a 1 m box of 12 triangles round the
// origin), budget (box.glb with source.budget: 10 triangles, 1.8 m along Y), and four looks recorded by the owner: the
// fake profile, fake-profile-older (an older build's stand-in), the pixels-only fixture (tests/profiles/pixels) and the
// same fixture recorded as a legacy build (meta.legacy on its build row, as Spiffa's import marks it).
//   flock ~/.cache/spiffa-test/locks/size.smoke.lock node page/tests/size.smoke.mjs      (in the checkout)
// It checks:
//   - the Show popover's Size "Fit to a 1.668 m figure" sets fit=figure, and the capture at fit=figure differs from it
//     as published; a pin on the fitted box keeps a GLB-space point inside the unscaled box, and shows where it was put;
//   - Ghost at fit=unit draws B's wireframe where B is drawn fitted: box v1 in both panels, the ghost's accent pixels
//     at fit=unit, the camera 0.5 m up, lie where they lie as published;
//   - a pin put on the front of big (box.glb scaled 10 times) at fit=unit shows in front of the surface, not "behind
//     the surface";
//   - the 1.8 m figure switch sets figure=1 and adds clay pixels right of the model; it is disabled on the pixels-only
//     look and the legacy build with "This look hands back finished pictures: switch to Three.js", and enabled on
//     fake-profile-older;
//   - View → Unlit sets o=unlit, and under the fake profile it draws on Spiffa's own canvas in the look's place;
//   - a version with source.budget shows "Triangles 12 of 10" and "Size 100 cm along Y, target 180 cm" in Stats;
//   - a pin written at fit=figure with the figure on keeps view.fit "figure" and view.figure true, and its Go to this
//     note's view restores both;
//   - screenshots of the Show popover at 1440 × 900 dark and light into page/tests/out/size-*.png.
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { build } from "esbuild";
import { addProfile, buildProfile, SPIFFA, fixtures, glb, launch, notOk, ok, project, run, seedModel, sharp, shot, sleep, startServer, unglb } from "./harness.mjs";

// this test's ports (8055–8057); no test reads a live tunnel's metrics (port 1)
const PORT = 8055;
const TUNNEL_PORT = 8056;
const BASE = `http://127.0.0.1:${PORT}`;
const PICTURES = "This look hands back finished pictures: switch to Three.js";
// a camera before the box, the model's right side and the figure beside it in view
const SIDE = { position: [0.6, 0.6, 6], target: [0.6, 0.6, 0], fov: 40, projection: "perspective" };
const SIDE_CAM = [...SIDE.position, ...SIDE.target, SIDE.fov].join(",");
// a camera before the box fitted to the figure (1.668 m high, standing on the origin)
const FRONT = { position: [0, 0.9, 6], target: [0, 0.9, 0], fov: 40, projection: "perspective" };
const FRONT_CAM = [...FRONT.position, ...FRONT.target, FRONT.fov].join(",");
const SIZE = { width: 480, height: 360 };

let server;
let browser;
let context;
let page;
const problems = [];
// the looks recorded, as the address's profile
const LOOKS = {};
const owner = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });

async function newPage(c = context) {
  const p = await c.newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  return p;
}

const viewerBox = (p) => p.getByRole("application", { name: /^3D view/ });
const toolbar = (p) => p.getByRole("toolbar", { name: "3D viewer" });
const details = (p) => p.getByRole("complementary", { name: "Details" });
const query = (p) => Object.fromEntries(new URL(p.url()).searchParams);
const canvasOf = (p) => viewerBox(p).locator('[data-panel="A"] canvas').first();
const showDialog = (p) => p.getByRole("dialog", { name: "Show" });
const figureSwitch = (p) => showDialog(p).getByRole("switch", { name: "1.8 m figure" });
const reasonOf = (p, name) => showDialog(p).locator('[data-slot="tooltip-trigger"]').filter({ has: p.getByRole("switch", { name }) });

async function review(p, path) {
  await p.goto(BASE + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
  await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await p.evaluate(() => window.spiffaViewer.ready());
}

async function until(what, check, timeout = 10_000) {
  for (const end = Date.now() + timeout; !(await check()); await sleep(100)) {
    if (Date.now() > end) throw new Error(`waited ${timeout / 1000} s for ${what}: ${page.url()}`);
  }
}

// panel A as spiffaViewer captures it, after everything asked for is drawn: raw RGBA
async function capture(p) {
  const url = await p.evaluate((s) => window.spiffaViewer.capture(s), SIZE);
  return sharp(Buffer.from(url.slice(url.indexOf(",") + 1), "base64"))
    .ensureAlpha()
    .raw()
    .toBuffer();
}

// how many pixels of the columns [from, to) of two captures differ by more than 8 in some channel, and how many of
// those are grey in the second (clay: no channel more than 24 from another)
function changedIn(a, b, from = 0, to = SIZE.width) {
  let changed = 0;
  let grey = 0;
  for (let y = 0; y < SIZE.height; y++) {
    for (let x = Math.max(0, Math.round(from)); x < Math.min(SIZE.width, Math.round(to)); x++) {
      const i = 4 * (y * SIZE.width + x);
      if (Math.max(Math.abs(a[i] - b[i]), Math.abs(a[i + 1] - b[i + 1]), Math.abs(a[i + 2] - b[i + 2]), Math.abs(a[i + 3] - b[i + 3])) <= 8) continue;
      changed++;
      if (b[i + 3] > 200 && Math.max(b[i], b[i + 1], b[i + 2]) - Math.min(b[i], b[i + 1], b[i + 2]) <= 24) grey++;
    }
  }
  return { changed, grey };
}

async function openShow(p) {
  await toolbar(p).getByRole("button", { name: "Show" }).click();
  await showDialog(p).waitFor({ timeout: 5000 });
}

// a pin on panel A where `camera` puts `point`, with `body`: answers the thread the server keeps
async function pinAt(p, camera, point, body) {
  const canvas = await canvasOf(p).boundingBox();
  const at = project(camera, point, canvas);
  await toolbar(p).getByRole("button", { name: "Pin" }).click();
  await p.mouse.click(canvas.x + at.x, canvas.y + at.y);
  const composer = p.getByRole("region", { name: /^New note on / });
  await composer.waitFor({ timeout: 5000 });
  await composer.getByRole("textbox", { name: "Note" }).fill(body);
  await composer.getByRole("button", { name: "Send" }).click();
  await composer.waitFor({ state: "detached", timeout: 10_000 });
  const threads = await server.owner("GET", "/api/assets/box/-/threads");
  return threads.find((t) => t.comments[0]?.body === body);
}

// ---- Size

async function size() {
  await review(page, `/a/box/v/1?cam=${FRONT_CAM}`);
  const published = await capture(page);
  await openShow(page);
  await showDialog(page).getByRole("button", { name: /Size/ }).click();
  await page.getByRole("option", { name: "Fit to a 1.668 m figure", exact: true }).click();
  await until("fit=figure", async () => query(page).fit === "figure");
  await page.keyboard.press("Escape");
  await review(page, `/a/box/v/1?cam=${FRONT_CAM}&fit=figure`);
  const fitted = await capture(page);
  const { changed } = changedIn(published, fitted);
  if (!(changed > 0.02 * SIZE.width * SIZE.height)) throw new Error(`fit=figure changed ${changed} pixels of the capture`);
  ok(`Size "Fit to a 1.668 m figure" sets fit=figure, and the capture at fit=figure differs from it as published in ${changed} pixels`);

  // the fitted box's front, half-way up: the box is 1.668 m high there, so its front is at z 0.834
  const t = await pinAt(page, FRONT, [0, 0.834, 0.834], "Fitted box");
  const point = t?.anchor?.pin?.point;
  if (!point || !point.every((v) => Math.abs(v) <= 0.5 + 1e-3) || !(point[2] > 0.49)) throw new Error(`the pin on the fitted box: ${JSON.stringify(t?.anchor)}`);
  if (t.anchor.view?.fit !== "figure") throw new Error(`the pin's view: ${JSON.stringify(t.anchor.view)}`);
  // and it shows where it was put, on the fitted box
  const canvas = await canvasOf(page).boundingBox();
  const spot = project(FRONT, [0, 0.834, 0.834], canvas);
  const pin = await viewerBox(page).locator('[data-panel="A"] [data-pin]').last().boundingBox();
  const off = Math.hypot(pin.x + pin.width / 2 - (canvas.x + spot.x), pin.y + pin.height / 2 - (canvas.y + spot.y));
  if (!(off <= 12)) throw new Error(`the pin shows ${off.toFixed(1)} px from where it was put`);
  ok(`a pin on the box at fit=figure keeps the GLB-space point ${JSON.stringify(point.map((v) => +v.toFixed(3)))}, inside the unscaled box, and view.fit "figure"; it shows ${off.toFixed(1)} px from where it was put`);
}

// ---- Size with Ghost, and a pin at Size on a model larger than the fit

// the box [x0, y0, x1, y1] round the kit's ghost colour's pixels (render/kit.js GHOST, an accent blue) of panel A's
// capture, and how many there are
async function ghostBox(p) {
  const data = await capture(p);
  const box = [Infinity, Infinity, -Infinity, -Infinity];
  let n = 0;
  for (let y = 0; y < SIZE.height; y++) {
    for (let x = 0; x < SIZE.width; x++) {
      const i = 4 * (y * SIZE.width + x);
      if (!(data[i + 2] > 120 && data[i + 2] > data[i] + 60 && data[i + 2] > data[i + 1] + 25)) continue;
      n++;
      box[0] = Math.min(box[0], x);
      box[1] = Math.min(box[1], y);
      box[2] = Math.max(box[2], x);
      box[3] = Math.max(box[3], y);
    }
  }
  return { box, n };
}

async function ghostFitted() {
  // the box round the origin as published; at fit=unit it stands on the origin, 0.5 m up, and the camera with it
  const ghosted = "panels=2&cmp=ghost&p2=box~1~model~three";
  await review(page, `/a/box/v/1?${ghosted}&cam=0,0,6,0,0,0,40`);
  const published = await ghostBox(page);
  await review(page, `/a/box/v/1?${ghosted}&cam=0,0.5,6,0,0.5,0,40&fit=unit`);
  const fitted = await ghostBox(page);
  const off = Math.max(...published.box.map((v, i) => Math.abs(v - fitted.box[i])));
  if (!(published.n > 100) || !(fitted.n > 100) || !(off <= 2)) throw new Error(`the ghost's pixels as published ${JSON.stringify(published)}, at fit=unit ${JSON.stringify(fitted)}`);
  ok(`Ghost at fit=unit draws B where B is drawn fitted: its accent pixels lie within ${off} px of where they lie as published`);
}

async function bigPin() {
  await review(page, "/a/big/v/1?cam=0,0.5,6,0,0.5,0,40&fit=unit");
  const canvas = await canvasOf(page).boundingBox();
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await page.mouse.click(canvas.x + canvas.width / 2, canvas.y + canvas.height / 2);
  const composer = page.getByRole("region", { name: /^New note on / });
  await composer.waitFor({ timeout: 10_000 });
  // the pins' depth test runs once the camera rests
  await sleep(2500);
  const label = await viewerBox(page).locator('[data-panel="A"] [data-pin="new"]').getAttribute("aria-label");
  await page.keyboard.press("Escape");
  if (label !== "New note") throw new Error(`the pin on big's front at fit=unit: ${label}`);
  ok(`a pin on the front of big (10 m) at fit=unit shows in front of the surface: "${label}"`);
}

// ---- The figure

async function figure() {
  await review(page, `/a/box/v/1?cam=${SIDE_CAM}`);
  const without = await capture(page);
  await openShow(page);
  await figureSwitch(page).click({ force: true });
  await until("figure=1", async () => query(page).figure === "1");
  await page.keyboard.press("Escape");
  await review(page, `/a/box/v/1?cam=${SIDE_CAM}&figure=1`);
  const withFigure = await capture(page);
  // right of the box's right side (x 0.5), where the figure stands (x 0.9)
  const right = project(SIDE, [0.6, 0.5, 0.5], SIZE).x;
  const { changed, grey } = changedIn(without, withFigure, right);
  const left = changedIn(without, withFigure, 0, project(SIDE, [-0.5, 0.5, 0.5], SIZE).x).changed;
  if (!(changed > 500) || !(grey > 0.9 * changed) || left > 0) throw new Error(`the figure: ${JSON.stringify({ changed, grey, left })}`);
  ok(`the 1.8 m figure switch sets figure=1 and adds ${changed} pixels right of the model (${grey} of them clay grey), none left of it`);

  for (const [name, look, reason] of [
    ["the pixels-only look", LOOKS.pixels, PICTURES],
    ["the recorded legacy build", LOOKS.legacy, PICTURES],
    ["fake-profile-older", LOOKS.fakeOlder, null],
  ]) {
    await review(page, `/a/box/v/1?profile=${look}`);
    await openShow(page);
    const disabled = await figureSwitch(page).isDisabled();
    if (disabled !== Boolean(reason)) throw new Error(`the figure on ${name}: ${disabled ? "disabled" : "enabled"}`);
    if (reason) {
      await reasonOf(page, "1.8 m figure").hover();
      await page.getByText(reason, { exact: true }).waitFor({ timeout: 5000 });
    }
    await page.keyboard.press("Escape");
  }
  ok(`the figure switch is disabled on the pixels-only look and the legacy build with "${PICTURES}", and enabled on fake-profile-older`);
}

// ---- Unlit

async function unlit() {
  await review(page, `/a/box/v/1?cam=${FRONT_CAM}`);
  await toolbar(page).getByRole("button", { name: /View$/ }).click();
  await page.getByRole("option", { name: "Unlit", exact: true }).click();
  await until("o=unlit", async () => query(page).o === "unlit");
  ok("View → Unlit sets o=unlit");

  await review(page, `/a/box/v/1?profile=${LOOKS.fake}&cam=${FRONT_CAM}`);
  const look = await capture(page);
  await review(page, `/a/box/v/1?profile=${LOOKS.fake}&cam=${FRONT_CAM}&o=unlit`);
  const shown = await capture(page);
  const canvases = await viewerBox(page)
    .locator('[data-panel="A"] canvas')
    .evaluateAll((list) => list.map((c) => c.hidden || getComputedStyle(c).display === "none"));
  const { changed } = changedIn(look, shown);
  if (!canvases.includes(true) || !canvases.includes(false) || !(changed > 100)) throw new Error(`Unlit under the fake profile: ${JSON.stringify({ canvases, changed })}`);
  ok(`under the fake profile o=unlit draws on Spiffa's own canvas in the look's place (panel A's canvases hidden: ${JSON.stringify(canvases)}), and its capture differs from the look's in ${changed} pixels`);
}

// ---- Budgets in Stats

async function budgets() {
  await review(page, "/a/budget/v/1");
  const stats = page.getByRole("group", { name: "Stats" });
  await stats.getByText("Triangles 12 of 10", { exact: true }).waitFor({ timeout: 30_000 });
  await stats.getByText("Size 100 cm along Y, target 180 cm", { exact: true }).waitFor({ timeout: 5000 });
  await review(page, "/a/box/v/1");
  await page.getByRole("group", { name: "Stats" }).getByText("Triangles").first().waitFor({ timeout: 30_000 });
  if (await page.getByText(/ of \d|target \d/).count()) throw new Error("a version with no budget shows a budget line");
  ok('Stats of a version with source.budget shows "Triangles 12 of 10" and "Size 100 cm along Y, target 180 cm"; one with none shows no budget line');
}

// ---- A pin keeps Size and the figure, and Go to view brings them back

async function pins() {
  await review(page, `/a/box/v/1?fit=figure&figure=1&cam=${FRONT_CAM}`);
  const t = await pinAt(page, FRONT, [0, 1.2, 0.834], "Fitted, with the figure");
  if (t?.anchor?.view?.fit !== "figure" || t.anchor.view.figure !== true) throw new Error(`the pin sent: ${JSON.stringify(t?.anchor)}`);

  await review(page, `/a/box/v/1?cam=${FRONT_CAM}`);
  await viewerBox(page).locator('[data-panel="A"] [data-pin]').last().click();
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await until("fit=figure and figure=1", async () => query(page).fit === "figure" && query(page).figure === "1");
  ok('a pin written at fit=figure with the figure on keeps view.fit "figure" and view.figure true, and its Go to this note\'s view restores both');
}

async function screenshots() {
  await review(page, `/a/box/v/1?fit=figure&figure=1`);
  await openShow(page);
  await sleep(300);
  await shot(page, "size-show-1440-dark");
  await page.keyboard.press("Escape");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await openShow(page);
  await sleep(300);
  await shot(page, "size-show-1440-light");
  await page.keyboard.press("Escape");
  await page.getByRole("radio", { name: "Dark" }).click();
  ok("screenshots size-show-1440-dark and size-show-1440-light in page/tests/out/");
}

// ---- The server: models and looks

// a look's folder with its built module, registered and its build recorded by the owner; answers `<id>:<build>`
async function recordLook(id, entry) {
  const dir = join(server.files, `${id}-profile`);
  mkdirSync(dir);
  copyFileSync(entry, join(dir, "index.js"));
  addProfile(server, id, { form: "file", path: join(dir, "index.js"), entry: "index.js", title: id });
  owner("profile", "record", id, "--dir", dir, "--entry", "index.js", "--source", JSON.stringify({ note: id }), "--owner");
  const [recorded] = await server.owner("GET", `/api/profiles/${id}/builds?limit=1`);
  return `${id}:${recorded.build}`;
}

try {
  server = await startServer("size-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  const dir = fixtures();
  seedModel(server, "box", { model: join(dir, "box.glb") }, { name: "Box" });
  // big: box.glb ten times larger
  const big = unglb(readFileSync(join(dir, "box.glb")));
  big.json.nodes[0].scale = [10, 10, 10];
  writeFileSync(join(server.files, "big.glb"), glb(big.json, big.bin));
  seedModel(server, "big", { model: join(server.files, "big.glb") }, { name: "Big" });
  const budgetDir = join(server.files, "budget");
  mkdirSync(budgetDir);
  copyFileSync(join(dir, "box.glb"), join(budgetDir, "box.glb"));
  owner(
    "publish",
    "budget",
    "--kind",
    "model",
    "--file",
    `model=${join(budgetDir, "box.glb")}`,
    "--source-json",
    JSON.stringify({ budget: { triangles: 10, size: { axis: "y", metres: 1.8 } } }),
    "--as",
    "claude-code",
  );
  LOOKS.fake = await recordLook("fake", await buildProfile("fake"));
  const older = join(SPIFFA, "page", "tests", "out", "profiles", "fake-profile-older");
  await build({ entryPoints: [join(SPIFFA, "page", "tests", "fixtures", "fake-profile-older", "index.js")], bundle: true, format: "esm", outdir: older, logLevel: "warning" });
  LOOKS.fakeOlder = await recordLook("fake-older", join(older, "index.js"));
  const pixels = await buildProfile("pixels");
  LOOKS.pixels = await recordLook("pixels", pixels);
  LOOKS.legacy = await recordLook("legacy", pixels);
  // the legacy mark, as Spiffa's import writes it on its build rows
  const db = new DatabaseSync(join(server.env.SPIFFA_HOME, "spiffa.db"));
  db.exec("PRAGMA busy_timeout = 10000");
  db.prepare("UPDATE profile_builds SET meta = ? WHERE profile_id = 'legacy'").run(JSON.stringify({ legacy: true }));
  db.close();

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();

  await size();
  await ghostFitted();
  await bigPin();
  await figure();
  await unlit();
  await budgets();
  await pins();
  await screenshots();

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
