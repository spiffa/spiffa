// The Views Dropdown's named views and the owner's bookmarks on the number keys (ui-spec.md section 27), in headless
// Chromium drawing WebGL2 on SwiftShader, against a seeded server of its own: rig (rig.glb: 16 bones, the neck at
// 1.42 m and the head at 1.5 m), box (box.glb, no rig), and three looks recorded by the owner: the fake profile (its
// stage adds a DirectionalLight, the sun, and a ground disc, setting ground), fake-profile-older (an older build's
// stand-in) and the pixels-only fixture recorded as a legacy build (meta.legacy on its build row, as Spiffa's import
// marks the old pages' bundles).
//   flock ~/.cache/spiffa-test/locks/views.smoke.lock node page/tests/views.smoke.mjs      (in the checkout)
// It checks:
//   - the Views menu lists Around (Front, 3/4, Side, Back, Top, Below, Sun left) and Body (Throat, Left armpit, Right
//     armpit, Left hand, Right hand, Feet), then Bookmarks;
//   - Throat sets preset=throat and a camera at the neck–head midpoint from the front and 13° above; an orbit drops
//     preset;
//   - Shift+Digit3 (code Digit3, key '#') saves the view: the toast "Saved as bookmark 3", the asset answer's
//     meta.views["3"], the menu's "3 · Throat, clay"; after an orbit and another override, Digit3 restores the camera
//     within 1 mm, o=clay and preset=3; the address's preset=3 opens at that bookmark the same way; Save this view as a bookmark takes the next free slot, and with all nine
//     set a Modal asks which to replace;
//   - 0 goes back to the first view, which is 3/4, with no preset;
//   - Sun left is disabled on Spiffa's Three.js default with "This look has no sun", and enabled with the fake profile,
//     its camera 90° round from the sun; Below on the fake profile says "Turns the ground off" and writes ground:false
//     into ps;
//   - the body views on fake-profile-older and the legacy build look at the rig's joints (Spiffa's own graph); on
//     box.glb Throat says "No neck bone found: shown from the figure's proportions";
//   - a pin written at preset=throat keeps view.preset: "throat", and its Go to this note's view sets preset=throat;
//   - digits typed in a text field do nothing;
//   - screenshots of the Views menu at 1440 × 900 dark and light and 390 × 844 dark into page/tests/out/views-*.png.
// The scene viewer's Cameras menu, now the host's, is scene.smoke.mjs's.
import { copyFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { build } from "esbuild";
import { addProfile, buildProfile, camOf, SPIFFA, dragFrom, fixtures, HANG, launch, notOk, ok, project, run, seedModel, shot, sleep, startServer } from "./harness.mjs";

// this test's ports (8046–8048); no test reads a live tunnel's metrics (port 1)
const PORT = 8046;
const TUNNEL_PORT = 8047;
const BASE = `http://127.0.0.1:${PORT}`;
const NO_SUN = "This look has no sun";
const NO_NECK = "No neck bone found: shown from the figure's proportions";
// rig.glb's neck and head joints at rest, and the throat between them
const THROAT = [0, 1.46, 0];
// a camera off every named view
const ASIDE = { position: [1.2, 1.4, 2.4], target: [0, 0.9, 0], fov: 28 };
const ASIDE_CAM = [...ASIDE.position, ...ASIDE.target, ASIDE.fov].join(",");
const AROUND = ["Front", "3/4", "Side", "Back", "Top", "Below", "Sun left"];
const BODY = ["Throat", "Left armpit", "Right armpit", "Left hand", "Right hand", "Feet"];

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
const menu = (p) => p.getByRole("menu", { name: "Views" });
const item = (p, name) => menu(p).getByRole("menuitem", { name: new RegExp(`^${name.replace(/[/]/g, "\\/")}`) });
const apart = (a, b) => Math.hypot(...a.map((v, i) => v - b[i]));
const degrees = (radians) => (radians * 180) / Math.PI;
// the way from a camera's target to it: its angles round from the front (+z) towards +x, and up
function angles({ position, target }) {
  const [x, y, z] = position.map((v, i) => v - target[i]);
  return { azimuth: degrees(Math.atan2(x, z)), elevation: degrees(Math.asin(y / Math.hypot(x, y, z))) };
}

async function review(p, path) {
  await p.goto(BASE + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
  await p.waitForFunction(() => window.spiffaViewer);
  await p.evaluate(() => window.spiffaViewer.ready());
}

async function until(what, check) {
  for (const end = Date.now() + HANG; !(await check()); await sleep(100)) {
    if (Date.now() > end) throw new Error(`waited ${HANG / 1000} s for ${what}`);
  }
}

async function openViews(p) {
  await toolbar(p).getByRole("button", { name: "Views" }).click();
  await menu(p).waitFor();
}
// the named view `name` chosen in the Views menu, and the camera it wrote once the address has it
async function choose(p, name, preset) {
  await openViews(p);
  await item(p, name).click();
  // the menu gone, and the focus with it: keys pressed in a menu are its own
  await menu(p).waitFor({ state: "detached" });
  await until(`preset=${preset}`, async () => query(p).preset === preset && Boolean(query(p).cam));
  return camOf(query(p).cam);
}
// a menu item's description, "" for none
const descriptionOf = async (p, name) => ((await item(p, name).locator('[data-slot="description"]').count()) ? (await item(p, name).locator('[data-slot="description"]').innerText()).trim() : "");

// an orbit: a drag across panel A, and the camera at rest in the address
async function orbit(p) {
  const box = await canvasOf(p).boundingBox();
  const middle = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  const was = query(p).cam;
  await dragFrom(p, middle, { x: middle.x + 80, y: middle.y + 10 });
  await until("the camera at rest in the address", async () => query(p).cam !== was);
}

// ---- The menu, Throat, and an orbit

async function menuAndThroat() {
  await review(page, "/a/rig/v/1");
  await openViews(page);
  const groups = {};
  for (const title of ["Around", "Body", "Bookmarks"]) {
    groups[title] = (await menu(page).getByRole("group", { name: title }).getByRole("menuitem").allInnerTexts()).map((x) => x.split("\n")[0].trim());
  }
  if (groups.Around.join() !== AROUND.join() || groups.Body.join() !== BODY.join() || groups.Bookmarks.join() !== "Save this view as a bookmark") {
    throw new Error(`the Views menu: ${JSON.stringify(groups)}`);
  }
  await sleep(300);
  await shot(page, "views-menu-1440-dark");
  await page.keyboard.press("Escape");
  ok(`the Views menu lists Around (${groups.Around.join(", ")}), Body (${groups.Body.join(", ")}) and Bookmarks`);

  const throat = await choose(page, "Throat", "throat");
  const { elevation, azimuth } = angles(throat);
  if (apart(throat.target, THROAT) > 0.001 || Math.abs(elevation - 13) > 0.1 || Math.abs(azimuth) > 0.1) throw new Error(`Throat: ${query(page).cam}`);
  ok(`Throat sets preset=throat and the camera at the neck–head midpoint ${throat.target.join(",")}, ${elevation.toFixed(2)}° above the front`);
  await orbit(page);
  if ("preset" in query(page)) throw new Error(`an orbit kept the preset: ${page.url()}`);
  ok("an orbit drops preset");
}

// ---- Bookmarks

const bookmarksOf = async () => (await server.owner("GET", "/api/assets/rig")).meta?.views ?? {};

async function bookmarks() {
  await review(page, "/a/rig/v/1?o=clay");
  await choose(page, "Throat", "throat");
  await page.keyboard.press("Shift+Digit3");
  await page.getByText("Saved as bookmark 3", { exact: true }).waitFor();
  const saved = (await bookmarksOf())["3"];
  if (!saved?.camera || saved.view?.override !== "clay" || saved.view?.preset !== "throat") throw new Error(`meta.views["3"]: ${JSON.stringify(saved)}`);
  await openViews(page);
  await item(page, "3 · Throat, clay").waitFor();
  await page.keyboard.press("Escape");
  ok(`Shift+Digit3 saves the view: the toast "Saved as bookmark 3", meta.views["3"] (o clay, preset throat), and the menu's "3 · Throat, clay"`);

  await review(page, `/a/rig/v/1?cam=${ASIDE_CAM}`);
  await orbit(page);
  await page.keyboard.press("Digit3");
  await until("the bookmark's view", async () => query(page).o === "clay" && query(page).preset === "3" && apart(camOf(query(page).cam).position, saved.camera.position) <= 0.001);
  const back = camOf(query(page).cam);
  if (apart(back.target, saved.camera.target) > 0.001) throw new Error(`Digit3: ${query(page).cam}, saved ${JSON.stringify(saved.camera)}`);
  ok(`after an orbit with no override, Digit3 restores the camera within 1 mm (${query(page).cam}), o=clay and preset=3`);

  // the address's preset=3, with no camera of its own, opens at bookmark 3: its camera and its view keys
  await review(page, "/a/rig/v/1?preset=3");
  await until("bookmark 3 from the address", async () => query(page).o === "clay" && Boolean(query(page).cam) && apart(camOf(query(page).cam).position, saved.camera.position) <= 0.001);
  // still there once the panel has settled: no rest moved it off and dropped the preset
  await sleep(500);
  const opened = camOf(query(page).cam);
  if (query(page).preset !== "3" || apart(opened.position, saved.camera.position) > 0.001 || apart(opened.target, saved.camera.target) > 0.001) {
    throw new Error(`?preset=3 opened at ${JSON.stringify(opened)} with ${page.url()}, saved ${JSON.stringify(saved.camera)}`);
  }
  await orbit(page);
  if ("preset" in query(page)) throw new Error(`an orbit kept preset=3: ${page.url()}`);
  ok("?preset=3 opens at bookmark 3 (its camera within 1 mm, o=clay) and keeps preset=3 until an orbit drops it");

  await openViews(page);
  await item(page, "Save this view as a bookmark").click();
  await page.getByText("Saved as bookmark 1", { exact: true }).waitFor();
  if (!(await bookmarksOf())["1"]) throw new Error("Save this view as a bookmark left slot 1 empty");
  ok('Save this view as a bookmark takes the next free slot: "Saved as bookmark 1"');

  for (const key of ["2", "4", "5", "6", "7", "8", "9"]) await server.owner("PUT", `/api/assets/rig/-/views/${key}`, { camera: ASIDE, view: {} });
  await review(page, `/a/rig/v/1?cam=${ASIDE_CAM}`);
  await openViews(page);
  await item(page, "Save this view as a bookmark").click();
  const modal = page.getByRole("dialog", { name: "Replace which bookmark?" });
  await modal.waitFor();
  await modal.getByRole("button", { name: "5 · Camera" }).click();
  await page.getByText("Saved as bookmark 5", { exact: true }).waitFor();
  if (apart((await bookmarksOf())["5"].camera.position, ASIDE.position) > 0.001) throw new Error("bookmark 5 was not replaced by this view");
  ok("with all nine set, Save this view as a bookmark asks in a Modal which to replace, and saves there");
}

// ---- 0, the first view

async function home() {
  await review(page, `/a/rig/v/1?cam=${ASIDE_CAM}&preset=throat`);
  await page.keyboard.press("Digit0");
  await until("the first view", async () => query(page).cam !== ASIDE_CAM && !("preset" in query(page)));
  const first = camOf(query(page).cam);
  const quarter = await choose(page, "3/4", "three-quarter");
  if (apart(first.position, quarter.position) > 0.002 || apart(first.target, quarter.target) > 0.002) throw new Error(`0 went to ${JSON.stringify(first)}, 3/4 is ${JSON.stringify(quarter)}`);
  ok(`0 goes back to the first view (${first.position.map((v) => v.toFixed(3)).join(",")}), 3/4's, with no preset`);
}

// ---- Sun left and Below

async function sunAndBelow() {
  await review(page, "/a/rig/v/1");
  await openViews(page);
  if ((await item(page, "Sun left").getAttribute("aria-disabled")) !== "true" || (await descriptionOf(page, "Sun left")) !== NO_SUN) throw new Error("Sun left on Three.js is not disabled with its reason");
  if (await descriptionOf(page, "Below")) throw new Error(`Below on Three.js says "${await descriptionOf(page, "Below")}"`);
  await page.keyboard.press("Escape");
  ok(`on Spiffa's Three.js default Sun left is disabled with "${NO_SUN}", and Below says nothing`);

  await review(page, `/a/rig/v/1?profile=${LOOKS.fake}`);
  const sun = await choose(page, "Sun left", "sun-left");
  const { azimuth, elevation } = angles(sun);
  if (Math.abs(azimuth) > 0.2 || Math.abs(elevation - 10) > 0.2) throw new Error(`Sun left with the fake's sun at azimuth −90°: ${query(page).cam}`);
  ok(`with the fake profile Sun left is enabled: its sun on −x puts the camera on +z (azimuth ${azimuth.toFixed(2)}°, ${elevation.toFixed(2)}° up)`);

  await openViews(page);
  const says = await descriptionOf(page, "Below");
  await item(page, "Below").click();
  await until("preset=below", async () => query(page).preset === "below");
  const ps = JSON.parse(Buffer.from(query(page).ps ?? "", "base64url").toString() || "{}");
  if (says !== "Turns the ground off" || ps.ground !== false) throw new Error(`Below on the fake profile: "${says}", ps ${JSON.stringify(ps)}`);
  const below = angles(camOf(query(page).cam));
  if (Math.abs(below.elevation + 60) > 0.2) throw new Error(`Below's camera: ${query(page).cam}`);
  ok(`Below on the fake profile says "Turns the ground off", writes ps ${JSON.stringify(ps)} and looks from 60° below`);
}

// ---- Body views on other looks, and a model with no rig

async function bodyViews() {
  for (const [name, look] of [
    ["fake-profile-older", LOOKS.fakeOlder],
    ["the recorded legacy build", LOOKS.legacy],
  ]) {
    await review(page, `/a/rig/v/1?profile=${look}`);
    await openViews(page);
    const note = await descriptionOf(page, "Throat");
    await page.keyboard.press("Escape");
    const throat = await choose(page, "Throat", "throat");
    if (note || apart(throat.target, THROAT) > 0.001) throw new Error(`Throat on ${name}: "${note}", ${query(page).cam}`);
    const hand = await choose(page, "Right hand", "hand-right");
    if (apart(hand.target, [-0.22, 0.88, 0]) > 0.001 || Math.abs(angles(hand).azimuth + 90) > 0.1) throw new Error(`Right hand on ${name}: ${query(page).cam}`);
  }
  ok("on fake-profile-older and the recorded legacy build Throat and Right hand look at rig.glb's joints, with no note");

  await review(page, "/a/box/v/1");
  await openViews(page);
  const note = await descriptionOf(page, "Throat");
  if (note !== NO_NECK || (await item(page, "Throat").getAttribute("aria-disabled")) === "true") throw new Error(`Throat on box.glb: "${note}"`);
  await item(page, "Throat").click();
  await until("preset=throat", async () => query(page).preset === "throat");
  ok(`box.glb, with no rig: Throat is enabled and says "${NO_NECK}"`);
}

// ---- A pin keeps the named view, and Go to view brings it back

async function pins() {
  await review(page, "/a/rig/v/1?preset=throat");
  const camera = await choose(page, "Throat", "throat");
  const canvas = await canvasOf(page).boundingBox();
  const neck = project(camera, [0, 1.46, 0.05], canvas);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await page.mouse.click(canvas.x + neck.x, canvas.y + neck.y);
  const composer = page.getByRole("region", { name: /^New note on / });
  await composer.waitFor();
  await composer.getByRole("textbox", { name: "Note" }).fill("The throat");
  await composer.getByRole("button", { name: "Send" }).click();
  await composer.waitFor({ state: "detached" });
  const [t] = await server.owner("GET", "/api/assets/rig/-/threads");
  if (t?.anchor.view?.preset !== "throat") throw new Error(`the pin sent: ${JSON.stringify(t?.anchor)}`);

  await review(page, "/a/rig/v/1");
  await viewerBox(page).locator('[data-panel="A"] [data-pin="1"]').click();
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await until("preset=throat", async () => query(page).preset === "throat");
  if (apart(camOf(query(page).cam).target, THROAT) > 0.001) throw new Error(`Go to view: ${query(page).cam}`);
  ok('a pin written at preset=throat keeps view.preset: "throat", and its Go to this note\'s view sets preset=throat and its camera');
}

// ---- Digits in a text field

async function typing() {
  // at Throat the middle of the canvas is on the neck
  await review(page, "/a/rig/v/1?preset=throat");
  const before = { views: JSON.stringify(await bookmarksOf()) };
  const canvas = await canvasOf(page).boundingBox();
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await page.mouse.click(canvas.x + canvas.width / 2, canvas.y + canvas.height / 2);
  const field = page.getByRole("region", { name: /^New note/ }).getByRole("textbox", { name: "Note" });
  await field.waitFor();
  await field.focus();
  const url = page.url();
  for (const key of ["Digit1", "Digit0", "Shift+Digit4"]) await page.keyboard.press(key);
  await sleep(500);
  const views = JSON.stringify(await bookmarksOf());
  if (page.url() !== url || views !== before.views || (await field.inputValue()) !== "10$") {
    throw new Error(`digits in the note's field: ${page.url()}, bookmarks ${views}, the field "${await field.inputValue()}"`);
  }
  ok('digits typed in the note\'s text field do nothing to the view: "10$" in the field, the address and the bookmarks unchanged');
}

// ---- Screenshots

async function screenshots() {
  await review(page, "/a/rig/v/1");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await openViews(page);
  await sleep(300);
  await shot(page, "views-menu-1440-light");
  await page.keyboard.press("Escape");
  await page.getByRole("radio", { name: "Dark" }).click();

  const own = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const p = await newPage(own);
  try {
    await review(p, "/a/rig/v/1");
    await toolbar(p).getByRole("button", { name: "Views" }).scrollIntoViewIfNeeded();
    await openViews(p);
    await sleep(300);
    await shot(p, "views-menu-390-dark");
    await item(p, "Feet").click();
    await until("preset=feet", async () => query(p).preset === "feet");
    if (await p.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  } finally {
    await own.close();
  }
  ok("screenshots views-menu-1440-dark, views-menu-1440-light and views-menu-390-dark in page/tests/out/; at 390 px Feet sets preset=feet");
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
  server = await startServer("views-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  const dir = fixtures();
  seedModel(server, "rig", { model: join(dir, "rig.glb") }, { name: "Rig" });
  seedModel(server, "box", { model: join(dir, "box.glb") }, { name: "Box" });
  LOOKS.fake = await recordLook("fake", await buildProfile("fake"));
  const older = join(SPIFFA, "page", "tests", "out", "profiles", "fake-profile-older");
  await build({ entryPoints: [join(SPIFFA, "page", "tests", "fixtures", "fake-profile-older", "index.js")], bundle: true, format: "esm", outdir: older, logLevel: "warning" });
  LOOKS.fakeOlder = await recordLook("fake-older", join(older, "index.js"));
  LOOKS.legacy = await recordLook("legacy", await buildProfile("pixels"));
  // the legacy mark, as recorded legacy builds' rows hold it
  const db = new DatabaseSync(join(server.env.SPIFFA_HOME, "spiffa.db"));
  db.exec("PRAGMA busy_timeout = 10000");
  db.prepare("UPDATE profile_builds SET meta = ? WHERE profile_id = 'legacy'").run(JSON.stringify({ legacy: true }));
  db.close();

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();

  await menuAndThroat();
  await bookmarks();
  await home();
  await sunAndBelow();
  await bodyViews();
  await pins();
  await screenshots();
  await typing();

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
