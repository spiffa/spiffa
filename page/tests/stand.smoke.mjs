// Stands (ui-spec.md section 28): the version's model drawn as a stand of trees by a look's createStand, its LOD files
// as the farther levels, in headless Chromium drawing WebGL2 on SwiftShader, against a seeded server of its own: tree
// (rig.glb as its model, parts-v1.glb as lod:mid and box.glb as lod:far), and three looks recorded by the owner: the
// fake profile (whose createStand places a box per tree and counts the stands it made), fake-profile-older (an older
// build's stand-in, with no createStand) and the pixels-only fixture recorded as a legacy build under the title "Old
// look" (meta.legacy on its build row, as Spiffa's import marks it).
//   flock ~/.cache/spiffa-test/locks/stand.smoke.lock node page/tests/stand.smoke.mjs      (in the checkout)
// It checks:
//   - with the fake profile Stand on writes stand (160 trees, Mid from 36 m, Far from 70 m, seed 7, wind) and moves the
//     camera to (0, 1.7, 34) looking at (0, 3.2, −30), fov 55; the fake's createStand gets three levels, model, lod:mid
//     and lod:far, each prepared by its prepareModel; Trees 12 writes count 12 and the line under the canvas starts
//     "12 trees"; Wind off writes sway:false; Stand off takes stand out of the address;
//   - a settings change (Below's ground:false) disposes the stand and makes a new one;
//   - a section cuts the model and leaves the stand whole;
//   - Stand is disabled on Spiffa's Three.js default with "Spiffa's Three.js draws no stand: choose a look that draws one",
//     on fake-profile-older with "This build of Fake look draws no stand: build a newer one" and on the legacy build
//     with "This build of Old look draws no stand: build a newer one";
//   - the reason shows when the mouse rests on the disabled Stand after keyboard use (Tab, no press), and at 390 px
//     under the Stand switch of the popover More opens; tree-far (rig.glb with box.glb as lod:far alone) starts Far at
//     70 m: Stand on writes from [70] and the popover's "Far from (m)" reads 70;
//   - a pin written with the stand on keeps view.stand, and its Go to this note's view from Stand off sets stand;
//   - screenshots of the Stand popover and the line under the canvas at 1440 × 900 and 390 × 844 (dark) into
//     page/tests/out/stand-*.png.
import { copyFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { build } from "esbuild";
import { addProfile, buildProfile, camOf, SPIFFA, fixtures, launch, notOk, ok, project, run, sharp, shot, sleep, startServer } from "./harness.mjs";

// this test's ports (8052–8054); no test reads a live tunnel's metrics (port 1)
const PORT = 8052;
const TUNNEL_PORT = 8053;
const BASE = `http://127.0.0.1:${PORT}`;
const THREE_NO_STAND = "Spiffa's Three.js draws no stand: choose a look that draws one";
const noStand = (title) => `This build of ${title} draws no stand: build a newer one`;
// the camera Stand moves to, and the stand it writes first
const STAND_CAMERA = { position: [0, 1.7, 34], target: [0, 3.2, -30], fov: 55 };
const FIRST = { count: 160, from: [36, 70], seed: 7, sway: true };
// a camera near the model, which a pin's click finds in the canvas's middle
const NEAR_CAM = "0,0.9,4,0,0.9,0,28";
const STAND_CAM = [...STAND_CAMERA.position, ...STAND_CAMERA.target, STAND_CAMERA.fov].join(",");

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
const panelA = (p) => viewerBox(p).locator('[data-panel="A"]');
const toolbar = (p) => p.getByRole("toolbar", { name: "3D viewer" });
const details = (p) => p.getByRole("complementary", { name: "Details" });
const query = (p) => Object.fromEntries(new URL(p.url()).searchParams);
const standOf = (p) => (query(p).stand ? JSON.parse(Buffer.from(query(p).stand, "base64url").toString()) : null);
const standParam = (stand) => Buffer.from(JSON.stringify(stand)).toString("base64url");
const standButton = (p) => toolbar(p).getByRole("button", { name: "Stand", exact: true });
const popover = (p) => p.getByRole("dialog", { name: "Stand" });
const readout = (p) => p.getByText(/^\d[\d,]* trees · /);
const apart = (a, b) => Math.hypot(...a.map((v, i) => v - b[i]));
const fakeStands = (p) => p.evaluate(() => globalThis.__fakeStands ?? []);
const fakePrepared = (p) => p.evaluate(() => globalThis.__fakePrepared?.length ?? 0);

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
    if (Date.now() > end) throw new Error(`waited ${timeout / 1000} s for ${what}: ${page.url()}, stand ${JSON.stringify(standOf(page))}`);
  }
}

// a NumberField of the Stand popover set to `value`, as typed
async function setField(p, name, value) {
  const field = popover(p).getByRole("textbox", { name });
  await field.fill(String(value));
  await field.press("Enter");
}

// panel A's picture on screen, as raw RGBA with its size
async function pixelsOf(p) {
  const png = await panelA(p).screenshot();
  const { data, info } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  return { data, width: info.width, height: info.height };
}
// how many pixels of the columns [from, to) of two pictures differ by more than 8 in some channel
function changedIn(a, b, from, to) {
  let n = 0;
  for (let y = 0; y < a.height; y++) {
    for (let x = Math.max(0, Math.round(from)); x < Math.min(a.width, Math.round(to)); x++) {
      const i = 4 * (y * a.width + x);
      if (Math.max(Math.abs(a.data[i] - b.data[i]), Math.abs(a.data[i + 1] - b.data[i + 1]), Math.abs(a.data[i + 2] - b.data[i + 2])) > 8) n++;
    }
  }
  return n;
}

// ---- Stand on the fake profile

async function standOn() {
  await review(page, `/a/tree/v/1?profile=${LOOKS.fake}`);
  const prepared = await fakePrepared(page);
  await standButton(page).click();
  await until("stand in the address", async () => JSON.stringify(standOf(page)) === JSON.stringify(FIRST));
  await until("the stand's camera", async () => Boolean(query(page).cam) && apart(camOf(query(page).cam).position, STAND_CAMERA.position) < 0.01);
  const cam = camOf(query(page).cam);
  if (apart(cam.target, STAND_CAMERA.target) > 0.01 || Math.abs(cam.fov - STAND_CAMERA.fov) > 0.01) throw new Error(`Stand's camera: ${query(page).cam}`);
  await readout(page).waitFor({ timeout: 10_000 });
  const [made] = await fakeStands(page);
  const preparedNow = (await fakePrepared(page)) - prepared;
  if (made?.levels.join() !== "model,lod:mid,lod:far" || made.count !== 160 || made.tint !== "none" || preparedNow !== 3) {
    throw new Error(`the fake's createStand got ${JSON.stringify(made)}, after ${preparedNow} prepareModel calls`);
  }
  ok(`Stand on writes stand ${JSON.stringify(FIRST)}, moves the camera to ${query(page).cam}, and the fake's createStand gets the levels model, lod:mid and lod:far, each prepared`);

  await toolbar(page).getByRole("button", { name: "Stand options" }).click();
  await popover(page).waitFor({ timeout: 5000 });
  const labels = await popover(page)
    .getByRole("textbox")
    .evaluateAll((list) => list.map((i) => i.getAttribute("aria-label") ?? i.labels?.[0]?.textContent));
  await setField(page, "Trees", 12);
  await until("count 12", async () => standOf(page)?.count === 12);
  await until("the line under the canvas at 12 trees", async () => (await readout(page).innerText()).startsWith("12 trees"));
  const line = await readout(page).innerText();
  if (!/^12 trees · in view .+ = .+ triangles · shadow .+$/.test(line)) throw new Error(`the line under the canvas: "${line}"`);
  ok(`the Stand popover's fields (${labels.join(", ")}); Trees 12 writes count 12, and the line under the canvas reads "${line}"`);

  await popover(page).getByRole("switch", { name: "Wind" }).click({ force: true });
  await until("sway:false", async () => standOf(page)?.sway === false);
  await sleep(400);
  await shot(page, "stand-popover-1440-dark");
  await page.keyboard.press("Escape");
  ok(`Wind off writes sway:false: ${JSON.stringify(standOf(page))}`);

  const before = (await fakeStands(page)).length;
  await toolbar(page).getByRole("button", { name: "Views" }).click();
  await page
    .getByRole("menu", { name: "Views" })
    .getByRole("menuitem", { name: /^Below/ })
    .click();
  await until("a new stand after the settings change", async () => (await fakeStands(page)).length === before + 1);
  const stands = await fakeStands(page);
  if (!stands.at(-2).disposed || stands.at(-1).disposed || stands.at(-1).count !== 12) throw new Error(`the stands after a settings change: ${JSON.stringify(stands)}`);
  ok("a settings change (Below's ground:false) disposes the stand and makes a new one");

  await standButton(page).click();
  await until("no stand in the address", async () => !("stand" in query(page)));
  await until("the stand disposed", async () => (await fakeStands(page)).every((s) => s.disposed));
  if (await readout(page).count()) throw new Error("the line under the canvas stayed after Stand off");
  ok("Stand off takes stand out of the address, disposes the stand and its line");
}

// ---- A section leaves the stand whole

async function section() {
  const stand = standParam({ ...FIRST, count: 40 });
  await review(page, `/a/tree/v/1?profile=${LOOKS.fake}&stand=${stand}&cam=${STAND_CAM}`);
  await readout(page).waitFor({ timeout: 10_000 });
  await sleep(300);
  const whole = await pixelsOf(page);
  await review(page, `/a/tree/v/1?profile=${LOOKS.fake}&stand=${stand}&cam=${STAND_CAM}&cut=y:0.850`);
  await readout(page).waitFor({ timeout: 10_000 });
  await sleep(300);
  const cut = await pixelsOf(page);
  // the model stands in the middle column, 1.7 m tall 34 m away; the trees round it on both sides
  const box = { width: whole.width, height: whole.height };
  const [left, right] = [project(STAND_CAMERA, [-0.4, 0.9, 0], box).x, project(STAND_CAMERA, [0.4, 0.9, 0], box).x];
  const model = changedIn(whole, cut, left, right);
  const trees = changedIn(whole, cut, 0, left - 2) + changedIn(whole, cut, right + 2, whole.width);
  if (!(model > 0) || trees > 0) throw new Error(`a section: ${model} pixels of the model's column changed, ${trees} of the trees'`);
  ok(`a section cuts the model (${model} pixels of its column changed) and leaves the stand whole (no pixel of the trees' columns changed)`);
}

// ---- Stand disabled, with its reason

async function reasons() {
  for (const [look, want] of [
    [null, THREE_NO_STAND],
    [LOOKS.fakeOlder, noStand("Fake look")],
    [LOOKS.legacy, noStand("Old look")],
  ]) {
    await review(page, `/a/tree/v/1${look ? `?profile=${look}` : ""}`);
    const button = standButton(page);
    await until("Stand disabled", async () => await button.isDisabled());
    // a tooltip opens on hover once the pointer is in use: a press on the page's heading first
    await page.getByRole("heading", { name: "Tree", level: 1 }).click();
    const b = await button.boundingBox();
    await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
    await page.getByRole("tooltip").filter({ hasText: want }).waitFor({ timeout: 5000 });
    if (!(await toolbar(page).getByRole("button", { name: "Stand options" }).isDisabled())) throw new Error(`Stand options is enabled where Stand is not (${want})`);
  }
  ok(`Stand is disabled on Spiffa's Three.js ("${THREE_NO_STAND}"), on fake-profile-older ("${noStand("Fake look")}") and on the legacy build ("${noStand("Old look")}")`);
}

// ---- The reason on hover after keyboard use and on the phone; a far level alone

async function reasonsAndFar() {
  // after Tab, react-aria's own tooltips open on hover only once the pointer is pressed: Stand's reason opens anyway
  const fresh = await newPage();
  try {
    await review(fresh, "/a/tree/v/1");
    const button = standButton(fresh);
    await until("Stand disabled", async () => await button.isDisabled());
    await fresh.keyboard.press("Tab");
    await fresh.mouse.move(0, 0);
    const b = await button.boundingBox();
    await fresh.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 4 });
    await fresh.getByRole("tooltip").filter({ hasText: THREE_NO_STAND }).waitFor({ timeout: 5000 });
  } finally {
    await fresh.close();
  }
  const phone = await browser.newContext({ viewport: { width: 390, height: 844 } });
  try {
    const p = await newPage(phone);
    await review(p, "/a/tree/v/1");
    await toolbar(p).getByRole("button", { name: "More" }).click();
    await p.getByRole("menu", { name: "More" }).getByRole("menuitem", { name: "Stand" }).click();
    await popover(p).waitFor({ timeout: 5000 });
    await popover(p).getByText(THREE_NO_STAND, { exact: true }).waitFor({ timeout: 5000 });
  } finally {
    await phone.close();
  }
  ok(`the disabled Stand's reason opens on hover after keyboard use, and at 390 px it is under the popover's Stand switch ("${THREE_NO_STAND}")`);

  await review(page, `/a/tree-far/v/1?profile=${LOOKS.fake}`);
  await standButton(page).click();
  await until("stand in the address", async () => Boolean(standOf(page)));
  const written = standOf(page).from;
  await toolbar(page).getByRole("button", { name: "Stand options" }).click();
  await popover(page).waitFor({ timeout: 5000 });
  const far = await popover(page).getByRole("textbox", { name: "Far from (m)" }).inputValue();
  await page.keyboard.press("Escape");
  if (JSON.stringify(written) !== "[70]" || far !== "70") throw new Error(`a far level alone: stand.from ${JSON.stringify(written)}, Far from ${far}`);
  ok("a version with lod:far alone starts Far at 70 m: Stand on writes from [70], and the popover's Far from (m) reads 70");
}

// ---- A pin keeps the stand, and Go to view brings it back

async function pins() {
  const stand = { ...FIRST, count: 30, seed: 11, sway: false };
  await review(page, `/a/tree/v/1?profile=${LOOKS.fake}&stand=${standParam(stand)}&cam=${NEAR_CAM}`);
  await readout(page).waitFor({ timeout: 10_000 });
  const box = await panelA(page).boundingBox();
  const at = project(camOf(NEAR_CAM), [0, 0.9, 0.1], box);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await page.mouse.click(box.x + at.x, box.y + at.y);
  const composer = page.getByRole("region", { name: /^New note on / });
  await composer.waitFor({ timeout: 5000 });
  await composer.getByRole("textbox", { name: "Note" }).fill("In the stand");
  await composer.getByRole("button", { name: "Send" }).click();
  await composer.waitFor({ state: "detached", timeout: 10_000 });
  const [t] = await server.owner("GET", "/api/assets/tree/-/threads");
  if (JSON.stringify(t?.anchor.view?.stand) !== JSON.stringify(stand)) throw new Error(`the pin sent: ${JSON.stringify(t?.anchor)}`);

  await review(page, `/a/tree/v/1?profile=${LOOKS.fake}`);
  await panelA(page).locator('[data-pin="1"]').click();
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await until("stand from the note", async () => JSON.stringify(standOf(page)) === JSON.stringify(stand));
  await readout(page).waitFor({ timeout: 10_000 });
  ok(`a pin written with the stand on keeps view.stand ${JSON.stringify(stand)}, and its Go to this note's view from Stand off sets stand`);
}

// ---- Screenshots

async function screenshots() {
  await review(page, `/a/tree/v/1?profile=${LOOKS.fake}&stand=${standParam(FIRST)}&cam=${STAND_CAM}`);
  await readout(page).waitFor({ timeout: 10_000 });
  await sleep(400);
  await shot(page, "stand-1440-dark");

  const own = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const p = await newPage(own);
  try {
    await review(p, `/a/tree/v/1?profile=${LOOKS.fake}&stand=${standParam(FIRST)}&cam=${STAND_CAM}`);
    await readout(p).waitFor({ timeout: 10_000 });
    await readout(p).scrollIntoViewIfNeeded();
    await sleep(400);
    await shot(p, "stand-390-dark");
    // the More Dropdown from the page's top, so the popover that hangs from it is seen whole
    await p.evaluate(() => scrollTo(0, 0));
    const more = toolbar(p).getByRole("button", { name: "More" });
    await more.scrollIntoViewIfNeeded();
    await more.click();
    await p.getByRole("menu", { name: "More" }).getByRole("menuitem", { name: "Stand" }).click();
    await popover(p).waitFor({ timeout: 5000 });
    // the click on the menu's item scrolled the page down to it: back up to the button the popover hangs from
    await p.evaluate(() => scrollTo(0, 0));
    await sleep(400);
    await shot(p, "stand-popover-390-dark");
    await popover(p).getByRole("switch", { name: "Stand" }).click({ force: true });
    await until("Stand off at 390 px", async () => !("stand" in query(p)));
    if (await p.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  } finally {
    await own.close();
  }
  ok("screenshots stand-1440-dark, stand-popover-1440-dark, stand-390-dark and stand-popover-390-dark in page/tests/out/; at 390 px Stand is in the More Dropdown, and its popover turns it off");
}

// ---- The server: the model and the looks

// a look's folder with its built module, registered under `title` and its build recorded by the owner; answers
// `<id>:<build>`
async function recordLook(id, entry, title = id) {
  const dir = join(server.files, `${id}-profile`);
  mkdirSync(dir);
  copyFileSync(entry, join(dir, "index.js"));
  addProfile(server, id, { form: "file", path: join(dir, "index.js"), entry: "index.js", title: title });
  owner("profile", "record", id, "--dir", dir, "--entry", "index.js", "--source", JSON.stringify({ note: id }), "--owner");
  const [recorded] = await server.owner("GET", `/api/profiles/${id}/builds?limit=1`);
  return `${id}:${recorded.build}`;
}

try {
  server = await startServer("stand-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  const dir = fixtures();
  const treeDir = join(server.files, "tree");
  mkdirSync(treeDir);
  for (const name of ["rig.glb", "parts-v1.glb", "box.glb"]) copyFileSync(join(dir, name), join(treeDir, name));
  // the levels published far first: Spiffa orders them by their triangles
  owner(
    "publish",
    "tree",
    "--kind",
    "model",
    "--name",
    "Tree",
    "--file",
    `lod:far=${join(treeDir, "box.glb")}`,
    "--file",
    `model=${join(treeDir, "rig.glb")}`,
    "--file",
    `lod:mid=${join(treeDir, "parts-v1.glb")}`,
    "--as",
    "claude-code",
  );
  owner("publish", "tree-far", "--kind", "model", "--name", "Tree far", "--file", `model=${join(treeDir, "rig.glb")}`, "--file", `lod:far=${join(treeDir, "box.glb")}`, "--as", "claude-code");
  LOOKS.fake = await recordLook("fake", await buildProfile("fake"));
  const older = join(SPIFFA, "page", "tests", "out", "profiles", "fake-profile-older");
  await build({ entryPoints: [join(SPIFFA, "page", "tests", "fixtures", "fake-profile-older", "index.js")], bundle: true, format: "esm", outdir: older, logLevel: "warning" });
  LOOKS.fakeOlder = await recordLook("fake-older", join(older, "index.js"));
  LOOKS.legacy = await recordLook("legacy", await buildProfile("pixels"), "Old look");
  // the legacy mark, as Spiffa's import writes it on its build rows
  const db = new DatabaseSync(join(server.env.SPIFFA_HOME, "spiffa.db"));
  db.exec("PRAGMA busy_timeout = 10000");
  db.prepare("UPDATE profile_builds SET meta = ? WHERE profile_id = 'legacy'").run(JSON.stringify({ legacy: true }));
  db.close();

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();

  await standOn();
  await section();
  await reasons();
  await reasonsAndFar();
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
