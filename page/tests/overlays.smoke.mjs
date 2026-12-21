// The Rig X-ray, the concept picture and the Show popover (ui-spec.md section 26), and the SVG layers in captures
// (section 18, Capture mode), in headless Chromium drawing WebGL2 on SwiftShader, against a seeded server of its own: rig
// (rig.glb: 16 bones, hands hand_L and hand_R, the clip wave lifting the right arm), box (box.glb, no rig), parts
// (parts-v1.glb, a 1.7 m figure) linked made_from concept (an image asset of concept_front.png and concept_back.png:
// a figure red on its right side, the picture's left, blue on its left), and three looks recorded by the owner:
// fake-profile-older (poseModel, an older build's stand-in), the pixels-only fixture (tests/profiles/pixels) and the
// same fixture recorded as a legacy build (meta.legacy on its build row, as recorded legacy builds are marked).
//   flock ~/.cache/spiffa-test/locks/overlays.smoke.lock node page/tests/overlays.smoke.mjs      (in the checkout)
// It checks:
//   - X on the canvas and the Show popover's Rig X-ray switch set xray=1 (and X again drops it);
//   - the X-ray of rig.glb: 16 joints and 15 bones, hand_L stroke-danger, hand_R stroke-accent, spine stroke-warning;
//     joint hand_R within 2 px of where the camera puts its bone's world point (posed here in Node by three) at wave
//     1.0 s, and again at 1.5 s, having moved; hovering it names it "hand_R";
//   - box.glb: the switch disabled with "This model has no rig", nothing drawn; fake-profile-older, the pixels-only
//     look and the legacy build: enabled, 16 joints;
//   - spiffaViewer.capture() with xray=1 differs from it without, and in capture mode it agrees with an element
//     screenshot of the canvas box (within 2 % of the pixels, each channel within 8);
//   - a pin written with X-ray on keeps view.xray: true, and its Go to this note's view from xray off sets xray=1;
//   - at 390 px Show is in the toolbar's More menu and opens the Show popover;
//   - the concept picture: C on parts sets concept=0.5 and the figure's pixels turn red on its right side and blue on
//     its left; the camera dragged behind the model shows the back picture (red still on the figure's right side, now
//     on the screen's right); ready() waits for the picture, and opacity 1 and 0.2 capture apart; rig (no link): Concept disabled with its reason, and C
//     does nothing; the pixels-only look and the legacy build: disabled with "This look hands back finished pictures:
//     switch to Three.js"; fake-profile-older: enabled; a pin written at concept=0.5 keeps view.concept: 0.5, and its
//     Go to this note's view from Concept off sets concept=0.5 (a lineup's reason is lineup.smoke.mjs's);
//   - screenshots at 1440 × 900 dark and light and 390 × 844 dark into page/tests/out/overlays-*.png.
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { build } from "esbuild";
import { AnimationMixer, Vector3 } from "three";
import { GLTFLoader } from "three/addons/loaders/GLTFLoader.js";
import { defaultSceneOnly, stampNodePaths } from "../src/render/node-paths.js";
import { addProfile, buildProfile, camOf, SPIFFA, dragFrom, fixtures, OUT, launch, notOk, ok, project, run, seedModel, sharp, shot, sleep, startServer } from "./harness.mjs";

// this test's ports (8043–8045); no test reads a live tunnel's metrics (port 1)
const PORT = 8043;
const TUNNEL_PORT = 8044;
const BASE = `http://127.0.0.1:${PORT}`;
const NO_RIG = "This model has no rig";
const NO_CONCEPT = "No linked concept picture (link one with made_from)";
const PICTURES = "This look hands back finished pictures: switch to Three.js";
// the camera the joints are measured from: before the figure, its raised right arm in view
const CAMERA = { position: [-0.3, 1.2, 3], target: [-0.3, 1.2, 0], fov: 40, projection: "perspective" };
const CAM = [...CAMERA.position, ...CAMERA.target, CAMERA.fov].join(",");
// the camera before the figure of parts-v1, and two points on its body's front, on its right side (glTF's -x: the
// concept picture's red) and its left (blue)
const FRONT = { position: [0, 0.9, 3], target: [0, 0.9, 0], fov: 40, projection: "perspective" };
const FRONT_CAM = [...FRONT.position, ...FRONT.target, FRONT.fov].join(",");
const RIGHT_SIDE = [-0.1, 1, 0.11];
const LEFT_SIDE = [0.1, 1, 0.11];

let server;
let rigFile;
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
const joints = (p) => viewerBox(p).locator('[data-panel="A"] [data-xray] [data-joint]');
const bones = (p) => viewerBox(p).locator('[data-panel="A"] [data-xray] [data-bone]');
const joint = (p, name) => viewerBox(p).locator(`[data-panel="A"] [data-xray] [data-joint="${name}"]`);
const xraySwitch = (p) => p.getByRole("dialog", { name: "Show" }).getByRole("switch", { name: "Rig X-ray" });
const conceptSwitch = (p) => p.getByRole("dialog", { name: "Show" }).getByRole("switch", { name: "Concept picture" });
// the tooltip trigger that holds a Show switch, whose reason it shows
const reasonOf = (p, name) => p.getByRole("dialog", { name: "Show" }).locator('[data-slot="tooltip-trigger"]').filter({ has: p.getByRole("switch", { name }) });

async function review(p, path) {
  await p.goto(BASE + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
  await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await p.evaluate(() => window.spiffaViewer.ready());
}

// panel A as spiffaViewer captures it, after everything asked for is drawn
async function capture(p, size = { width: 480, height: 360 }) {
  const url = await p.evaluate((s) => window.spiffaViewer.capture(s), size);
  return Buffer.from(url.slice(url.indexOf(",") + 1), "base64");
}

// the share of two pictures' pixels that differ by more than 8 in some channel
async function differing(a, b) {
  const [x, y] = await Promise.all([a, b].map((png) => sharp(png).ensureAlpha().raw().toBuffer()));
  if (x.length !== y.length) throw new Error(`pictures of two sizes: ${x.length / 4} and ${y.length / 4} pixels`);
  let n = 0;
  for (let i = 0; i < x.length; i += 4) {
    if (Math.max(Math.abs(x[i] - y[i]), Math.abs(x[i + 1] - y[i + 1]), Math.abs(x[i + 2] - y[i + 2]), Math.abs(x[i + 3] - y[i + 3])) > 8) n++;
  }
  return n / (x.length / 4);
}

async function until(what, check, timeout = 10_000) {
  for (const end = Date.now() + timeout; !(await check()); await sleep(100)) {
    if (Date.now() > end) throw new Error(`waited ${timeout / 1000} s for ${what}`);
  }
}

// the scrub Slider at `value` of 1000: Home, then PageUp in steps of 100
async function scrubTo(p, value) {
  const slider = p.getByRole("toolbar", { name: "Animation" }).getByRole("slider", { name: "Time" });
  await slider.focus();
  await p.keyboard.press("Home");
  for (let i = 0; i < value / 100; i++) await p.keyboard.press("PageUp");
}

async function openShow(p) {
  await toolbar(p).getByRole("button", { name: "Show" }).click();
  await p.getByRole("dialog", { name: "Show" }).waitFor({ timeout: 5000 });
}

// rig.glb's bone `name` posed in Node by three, as Spiffa poses it (its AnimationMixer at `time` of `clip`): its world
// point
async function boneAt(name, clip, time) {
  const bytes = readFileSync(rigFile);
  const gltf = await new GLTFLoader().register(defaultSceneOnly).parseAsync(bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength), "");
  stampNodePaths(gltf);
  const root = gltf.scene;
  const mixer = new AnimationMixer(root);
  mixer.clipAction(gltf.animations.find((c) => c.name === clip)).play();
  mixer.setTime(time);
  root.updateMatrixWorld(true);
  let bone = null;
  root.traverse((o) => (bone ??= o.isBone && o.name === name ? o : null));
  return bone.getWorldPosition(new Vector3()).toArray();
}

// how far joint `name`'s middle is from where CAMERA puts `point` on panel A's canvas, in px; and its middle on the page
async function jointOff(p, name, point) {
  const [j, c] = await Promise.all([joint(p, name).boundingBox(), canvasOf(p).boundingBox()]);
  if (!j) return { off: Infinity };
  const at = project(CAMERA, point, c);
  const middle = { x: j.x + j.width / 2, y: j.y + j.height / 2 };
  return { off: Math.hypot(middle.x - (c.x + at.x), middle.y - (c.y + at.y)), middle };
}

// ---- X and the Show switch

async function switching() {
  await review(page, "/a/rig/v/1");
  await viewerBox(page).focus();
  await page.keyboard.press("x");
  if (query(page).xray !== "1") throw new Error(`X: ${page.url()}`);
  await until("16 joints", async () => (await joints(page).count()) === 16);
  await page.keyboard.press("x");
  if ("xray" in query(page)) throw new Error(`X again: ${page.url()}`);
  await until("no joints", async () => (await joints(page).count()) === 0);
  await openShow(page);
  await xraySwitch(page).click({ force: true });
  if (query(page).xray !== "1") throw new Error(`the Show switch: ${page.url()}`);
  await page.keyboard.press("Escape");
  ok("X on the canvas sets xray=1 and X again drops it; the Show popover's Rig X-ray switch sets xray=1");
}

// ---- The skeleton, where its joints sit, and a joint's name

async function skeleton() {
  await review(page, `/a/rig/v/1?xray=1&clip=wave&t=1&cam=${CAM}`);
  await until("16 joints", async () => (await joints(page).count()) === 16);
  const counts = { joints: await joints(page).count(), bones: await bones(page).count() };
  if (counts.bones !== 15) throw new Error(`the X-ray: ${JSON.stringify(counts)}`);
  const tones = {};
  for (const name of ["hand_L", "hand_R", "spine"]) tones[name] = await joint(page, name).getAttribute("class");
  if (!tones.hand_L.includes("stroke-danger") || !tones.hand_R.includes("stroke-accent") || !tones.spine.includes("stroke-warning")) {
    throw new Error(`the joints' tones: ${JSON.stringify(tones)}`);
  }
  ok(`rig.glb's X-ray has 16 joints and 15 bones; hand_L "${tones.hand_L}", hand_R "${tones.hand_R}", spine "${tones.spine}"`);

  const at1 = await boneAt("hand_R", "wave", 1);
  await until("joint hand_R at its bone at wave 1.0 s", async () => (await jointOff(page, "hand_R", at1)).off <= 2);
  const first = await jointOff(page, "hand_R", at1);
  await scrubTo(page, 700);
  await viewerBox(page).focus();
  for (let i = 0; i < 3; i++) await page.keyboard.press("ArrowRight");
  if (query(page).t !== "1.500") throw new Error(`the scrub to 1.5 s: ${page.url()}`);
  const at15 = await boneAt("hand_R", "wave", 1.5);
  await until("joint hand_R at its bone at wave 1.5 s", async () => (await jointOff(page, "hand_R", at15)).off <= 2);
  const later = await jointOff(page, "hand_R", at15);
  const moved = Math.hypot(later.middle.x - first.middle.x, later.middle.y - first.middle.y);
  if (!(moved > 20)) throw new Error(`joint hand_R moved ${moved.toFixed(1)} px from 1.0 s to 1.5 s`);
  ok(`joint hand_R sits ${first.off.toFixed(2)} px from its bone's world point at wave 1.0 s and ${later.off.toFixed(2)} px at 1.5 s, having moved ${moved.toFixed(0)} px`);

  await page.mouse.move(later.middle.x + 4, later.middle.y + 3);
  const label = viewerBox(page).locator('[data-panel="A"] [data-xray] [data-joint-label]');
  await until("the label hand_R", async () => (await label.count()) === 1 && (await label.textContent()) === "hand_R");
  await page.mouse.move(later.middle.x + 30, later.middle.y + 30);
  await until("the label gone", async () => (await label.count()) === 0);
  ok('hovering 5 px from joint hand_R names it "hand_R"; 42 px away the name goes');
}

// ---- A model with no rig, and other looks

async function otherModels() {
  await review(page, "/a/box/v/1?xray=1");
  await openShow(page);
  const off = (await xraySwitch(page).isDisabled()) && !(await xraySwitch(page).isChecked());
  await reasonOf(page, "Rig X-ray").hover();
  await page.getByText(NO_RIG, { exact: true }).waitFor({ timeout: 5000 });
  await page.keyboard.press("Escape");
  if (!off || (await viewerBox(page).locator("[data-xray] [data-joint]").count())) throw new Error(`box.glb: the switch ${off ? "off" : "on or enabled"}`);
  await viewerBox(page).focus();
  const was = page.url();
  await page.keyboard.press("x");
  if (page.url() !== was) throw new Error(`X on box.glb changed the address: ${page.url()}`);
  ok(`box.glb: Rig X-ray off and disabled with "${NO_RIG}", nothing drawn, and X does nothing`);

  for (const [name, look] of [
    ["fake-profile-older", LOOKS.fakeOlder],
    ["the pixels-only look", LOOKS.pixels],
    ["the recorded legacy build", LOOKS.legacy],
  ]) {
    await review(page, `/a/rig/v/1?profile=${look}&xray=1`);
    await until(`16 joints on ${name}`, async () => (await joints(page).count()) === 16);
    await openShow(page);
    if ((await xraySwitch(page).isDisabled()) || !(await xraySwitch(page).isChecked())) throw new Error(`Rig X-ray on ${name} is off or disabled`);
    await page.keyboard.press("Escape");
  }
  ok("fake-profile-older, the pixels-only look and the recorded legacy build: Rig X-ray enabled, 16 joints drawn");
}

// ---- Captures

async function captures() {
  await review(page, `/a/rig/v/1?cam=${CAM}`);
  const plain = await capture(page);
  await review(page, `/a/rig/v/1?cam=${CAM}&xray=1`);
  const xray = await capture(page);
  const share = await differing(plain, xray);
  if (!(share > 0.001)) throw new Error(`the X-ray changed ${(share * 100).toFixed(3)} % of the capture`);
  ok(`spiffaViewer.capture() with xray=1 differs from it without in ${(share * 100).toFixed(2)} % of the pixels`);

  // the SVG composed into capture() against the page's own picture of the box in capture mode
  const own = await browser.newContext({ viewport: { width: 640, height: 480 }, deviceScaleFactor: 1 });
  const p = await newPage(own);
  try {
    await p.goto(`${BASE}/a/rig/v/1?capture=1&size=480x360&xray=1&clip=wave&t=1&cam=${CAM}`);
    await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
    await p.evaluate(() => window.spiffaViewer.ready());
    await until("16 joints in capture mode", async () => (await p.locator("[data-xray] [data-joint]").count()) === 16);
    await sleep(300);
    const composed = await capture(p);
    const element = await viewerBox(p).screenshot();
    mkdirSync(OUT, { recursive: true });
    writeFileSync(join(OUT, "overlays-spike-capture.png"), composed);
    writeFileSync(join(OUT, "overlays-spike-element.png"), element);
    // the capture's background is clear, which the page shows over the slot's colour (its top middle, by the model)
    const { data: pixels, info } = await sharp(element).raw().toBuffer({ resolveWithObject: true });
    const at = (20 * info.width + info.width / 2) * info.channels;
    const background = { r: pixels[at], g: pixels[at + 1], b: pixels[at + 2] };
    const onSlot = (png) => sharp(png).flatten({ background }).png().toBuffer();
    const apart = await differing(await onSlot(composed), element);
    if (!(apart <= 0.02)) throw new Error(`capture() and the element screenshot differ in ${(apart * 100).toFixed(2)} % of the pixels`);
    // a capture of another shape than the box keeps each joint where the picture's own camera puts it: hand_R's spot
    // there changes with the X-ray, as the box's view is not stretched to it
    const wide = { width: 960, height: 540 };
    const withXray = await capture(p, wide);
    await p.goto(`${BASE}/a/rig/v/1?capture=1&size=480x360&clip=wave&t=1&cam=${CAM}`);
    await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
    await p.evaluate(() => window.spiffaViewer.ready());
    const plainWide = await capture(p, wide);
    const spot = project(CAMERA, await boneAt("hand_R", "wave", 1), wide);
    const [x, y] = await Promise.all([withXray, plainWide].map((png) => sharp(png).ensureAlpha().raw().toBuffer()));
    const i = (Math.round(spot.y) * wide.width + Math.round(spot.x)) * 4;
    const change = Math.max(...[0, 1, 2].map((c) => Math.abs(x[i + c] - y[i + c])));
    if (!(change > 24)) throw new Error(`at 960 × 540 hand_R's spot (${spot.x.toFixed(0)}, ${spot.y.toFixed(0)}) changes by ${change} with the X-ray`);
    ok(`in capture mode spiffaViewer.capture() with the X-ray composed agrees with an element screenshot of the box: ${(apart * 100).toFixed(2)} % of the pixels differ by more than 8; at 960 × 540 the joint hand_R is drawn where that picture's camera puts it (its pixel changes by ${change})`);
  } finally {
    await own.close();
  }
}

// ---- A pin keeps the X-ray, and Go to view brings it back

async function pins() {
  await review(page, `/a/rig/v/1?xray=1&cam=${CAM}`);
  const canvas = await canvasOf(page).boundingBox();
  const chest = project(CAMERA, [0, 1.25, 0.1], canvas);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await page.mouse.click(canvas.x + chest.x, canvas.y + chest.y);
  const composer = page.getByRole("region", { name: /^New note on / });
  await composer.waitFor({ timeout: 5000 });
  await composer.getByRole("textbox", { name: "Note" }).fill("The spine's joint");
  await composer.getByRole("button", { name: "Send" }).click();
  await composer.waitFor({ state: "detached", timeout: 10_000 });
  const [t] = await server.owner("GET", "/api/assets/rig/-/threads");
  if (t?.anchor.view?.xray !== true) throw new Error(`the pin sent: ${JSON.stringify(t?.anchor)}`);

  await review(page, `/a/rig/v/1?cam=${CAM}`);
  await viewerBox(page).locator('[data-panel="A"] [data-pin="1"]').click();
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await until("xray=1", async () => query(page).xray === "1");
  await until("16 joints", async () => (await joints(page).count()) === 16);
  ok("a pin written with X-ray on keeps view.xray: true, and its Go to this note's view from xray off sets xray=1 and draws the X-ray");
}

// ---- The phone's More menu, and screenshots

async function narrowAndScreenshots() {
  await review(page, `/a/rig/v/1?xray=1&clip=wave&t=1.24&cam=${CAM}`);
  const hand = await jointOff(page, "hand_R", await boneAt("hand_R", "wave", 1.24));
  await page.mouse.move(hand.middle.x + 3, hand.middle.y + 3);
  await sleep(300);
  await shot(page, "overlays-1440-dark");
  await openShow(page);
  await sleep(300);
  await shot(page, "overlays-show-1440-dark");
  await page.keyboard.press("Escape");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await page.mouse.move(hand.middle.x + 3, hand.middle.y + 3);
  await sleep(300);
  await shot(page, "overlays-1440-light");
  await page.getByRole("radio", { name: "Dark" }).click();

  const own = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const p = await newPage(own);
  try {
    await review(p, "/a/rig/v/1?xray=1");
    if (await toolbar(p).getByRole("button", { name: "Show" }).count()) throw new Error("Show stays in the toolbar at 390 px");
    await toolbar(p).getByRole("button", { name: "More" }).click();
    const menu = p.getByRole("menu", { name: "More" });
    const items = (await menu.getByRole("menuitem").or(menu.getByRole("menuitemcheckbox")).allInnerTexts()).map((x) => x.trim());
    if (items.join() !== "Section,Show,Lineup,Stand,Turntable,Notes") throw new Error(`the More menu at 390 px: ${JSON.stringify(items)}`);
    await menu.getByRole("menuitem", { name: "Show" }).click();
    await p.getByRole("dialog", { name: "Show" }).waitFor({ timeout: 5000 });
    if (!(await xraySwitch(p).isChecked())) throw new Error("the Show popover at 390 px has Rig X-ray off");
    await p.evaluate(() => scrollTo(0, 0));
    await sleep(300);
    await shot(p, "overlays-show-390-dark");
    if (await p.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  } finally {
    await own.close();
  }
  ok("at 390 px Show is in the More menu (Section, Show, Lineup, Stand, Turntable, Notes) and opens the Show popover; screenshots overlays-1440-dark, overlays-show-1440-dark, overlays-1440-light and overlays-show-390-dark in page/tests/out/");
}

// ---- The concept picture

// the colour panel A's canvas shows where `camera` puts `point`: [r, g, b]
async function colourAt(p, camera, point) {
  const canvas = canvasOf(p);
  const box = await canvas.boundingBox();
  const { data, info } = await sharp(await canvas.screenshot()).raw().toBuffer({ resolveWithObject: true });
  const at = project(camera, point, box);
  const i = (Math.round(at.y) * info.width + Math.round(at.x)) * info.channels;
  return [data[i], data[i + 1], data[i + 2]];
}
// how much redder than blue, and bluer than red, a colour is
const redness = ([r, , b]) => r - b;
const blueness = ([r, , b]) => b - r;

async function conceptPicture() {
  await review(page, `/a/parts/v/1?cam=${FRONT_CAM}`);
  const before = { right: await colourAt(page, FRONT, RIGHT_SIDE), left: await colourAt(page, FRONT, LEFT_SIDE) };
  await viewerBox(page).focus();
  await page.keyboard.press("c");
  if (query(page).concept !== "0.5") throw new Error(`C: ${page.url()}`);
  let after;
  await until("the concept picture over the figure", async () => {
    after = { right: await colourAt(page, FRONT, RIGHT_SIDE), left: await colourAt(page, FRONT, LEFT_SIDE) };
    return redness(after.right) - redness(before.right) > 30 && blueness(after.left) - blueness(before.left) > 30;
  });
  ok(`C sets concept=0.5 and the figure's box changes: its right side ${JSON.stringify(before.right)} → ${JSON.stringify(after.right)}, its left ${JSON.stringify(before.left)} → ${JSON.stringify(after.left)}`);

  // the back picture, red on the figure's right side as the front's is: seen from behind, on the screen's right
  await review(page, `/a/parts/v/1?cam=${FRONT_CAM}&concept=1`);
  await canvasOf(page).scrollIntoViewIfNeeded();
  const box = await canvasOf(page).boundingBox();
  const middle = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  // each drag of an eighth of the canvas's height turns the camera about 45° round the model
  for (let i = 0; i < 6 && !(camOf(query(page).cam).position[2] < -1); i++) {
    const was = query(page).cam;
    await dragFrom(page, middle, { x: middle.x + box.height / 8, y: middle.y });
    await until("the camera at rest in the address", async () => query(page).cam !== was, 5000);
  }
  const behind = camOf(query(page).cam);
  if (!(behind.position[2] < -1)) throw new Error(`the camera did not get behind the model: ${query(page).cam}`);
  let back;
  await until("the back picture", async () => {
    back = { right: await colourAt(page, behind, RIGHT_SIDE), left: await colourAt(page, behind, LEFT_SIDE) };
    return redness(back.right) > 80 && blueness(back.left) > 80;
  });
  const onScreen = project(behind, RIGHT_SIDE, box).x > project(behind, LEFT_SIDE, box).x;
  if (!onScreen) throw new Error("from behind, the figure's right side is not on the screen's right");
  ok(`with the camera behind the model (${query(page).cam}) the back picture shows: the figure's right side, on the screen's right, ${JSON.stringify(back.right)}, its left ${JSON.stringify(back.left)}`);

  // ready() (in review) waits for the picture, which comes in late here (its version read a second after the model):
  // it is drawn on ready()'s answer, with no wait on the canvas's pixels
  const late = /\/api\/assets\/concept\/-\/versions\//;
  await page.route(late, async (route) => {
    await sleep(1000);
    await route.continue();
  });
  await review(page, `/a/parts/v/1?cam=${FRONT_CAM}&concept=1`);
  const fullAt = await colourAt(page, FRONT, RIGHT_SIDE);
  if (!(redness(fullAt) > 120)) throw new Error(`ready() answered before the picture at opacity 1 was drawn: ${JSON.stringify(fullAt)}`);
  const full = await capture(page);
  await review(page, `/a/parts/v/1?cam=${FRONT_CAM}&concept=0.2`);
  const faintAt = await colourAt(page, FRONT, RIGHT_SIDE);
  if (!(redness(faintAt) > redness(before.right) + 10)) throw new Error(`ready() answered before the picture at opacity 0.2 was drawn: ${JSON.stringify(faintAt)}`);
  const faint = await capture(page);
  await page.unroute(late);
  const share = await differing(full, faint);
  if (!(share > 0.01)) throw new Error(`opacity 1 and 0.2 differ in ${(share * 100).toFixed(3)} % of the capture`);
  ok(`spiffaViewer.ready() waits for the concept picture (drawn on its answer: ${JSON.stringify(fullAt)} at opacity 1, ${JSON.stringify(faintAt)} at 0.2), and capture() at concept=1 and concept=0.2 differ in ${(share * 100).toFixed(2)} % of the pixels`);
}

// whether the Show popover's Concept switch is disabled with `reason` (null: enabled), on the page open
async function conceptState(p, reason) {
  await openShow(p);
  const disabled = await conceptSwitch(p).isDisabled();
  if (reason) {
    await reasonOf(p, "Concept picture").hover();
    await p.getByText(reason, { exact: true }).waitFor({ timeout: 5000 });
  }
  await p.keyboard.press("Escape");
  return disabled === Boolean(reason);
}

async function conceptOff() {
  await review(page, "/a/rig/v/1");
  if (!(await conceptState(page, NO_CONCEPT))) throw new Error("rig: Concept is not disabled");
  await viewerBox(page).focus();
  await page.keyboard.press("c");
  if ("concept" in query(page)) throw new Error(`C on rig changed the address: ${page.url()}`);
  ok(`rig, with no concept linked: Concept picture disabled with "${NO_CONCEPT}", and C does nothing`);

  for (const [name, look, reason] of [
    ["the pixels-only look", LOOKS.pixels, PICTURES],
    ["the recorded legacy build", LOOKS.legacy, PICTURES],
    ["fake-profile-older", LOOKS.fakeOlder, null],
  ]) {
    await review(page, `/a/parts/v/1?profile=${look}&cam=${FRONT_CAM}`);
    await until(`${name} drawn`, async () => (await canvasOf(page).count()) === 1);
    if (!(await conceptState(page, reason))) throw new Error(`Concept on ${name}: expected ${reason ? `disabled with "${reason}"` : "enabled"}`);
  }
  ok(`parts in the pixels-only look and the recorded legacy build: Concept disabled with "${PICTURES}"; in fake-profile-older enabled`);
}

async function conceptPins() {
  await review(page, `/a/parts/v/1?concept=0.5&cam=${FRONT_CAM}`);
  const drawn = await colourAt(page, FRONT, RIGHT_SIDE);
  if (!(redness(drawn) > 40)) throw new Error(`ready() answered before the concept picture was drawn: ${JSON.stringify(drawn)}`);
  const canvas = await canvasOf(page).boundingBox();
  const chest = project(FRONT, [0, 1.2, 0.11], canvas);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await page.mouse.click(canvas.x + chest.x, canvas.y + chest.y);
  const composer = page.getByRole("region", { name: /^New note on / });
  await composer.waitFor({ timeout: 5000 });
  await composer.getByRole("textbox", { name: "Note" }).fill("Over the concept");
  await composer.getByRole("button", { name: "Send" }).click();
  await composer.waitFor({ state: "detached", timeout: 10_000 });
  const [t] = await server.owner("GET", "/api/assets/parts/-/threads");
  if (t?.anchor.view?.concept !== 0.5) throw new Error(`the pin sent: ${JSON.stringify(t?.anchor)}`);

  await review(page, `/a/parts/v/1?cam=${FRONT_CAM}`);
  await viewerBox(page).locator('[data-panel="A"] [data-pin="1"]').click();
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await until("concept=0.5", async () => query(page).concept === "0.5");
  await until("the concept picture back", async () => redness(await colourAt(page, FRONT, RIGHT_SIDE)) > 40);
  ok("a pin written at concept=0.5 keeps view.concept: 0.5, and its Go to this note's view from Concept off sets concept=0.5 and draws the picture");

  await openShow(page);
  await sleep(300);
  await shot(page, "overlays-concept-show-1440-dark");
  await page.keyboard.press("Escape");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await openShow(page);
  await sleep(300);
  await shot(page, "overlays-concept-show-1440-light");
  await page.keyboard.press("Escape");
  await page.getByRole("radio", { name: "Dark" }).click();
  ok("screenshots overlays-concept-show-1440-dark and overlays-concept-show-1440-light in page/tests/out/");
}

// ---- The server: models and looks

// publishes `slug`'s next version as Claude Code from `files` ([[role, path]], copied under the server's files first),
// with `more` arguments
function publish(slug, kind, files, more = []) {
  const dir = join(server.files, slug);
  mkdirSync(dir, { recursive: true });
  const args = ["publish", slug, "--kind", kind, "--as", "claude-code", ...more];
  for (const [role, path] of files) {
    copyFileSync(path, join(dir, basename(path)));
    args.push("--file", `${role}=${join(dir, basename(path))}`);
  }
  run(server.bin, args, { cwd: server.home, env: server.env });
}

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
  server = await startServer("overlays-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  const dir = fixtures();
  rigFile = join(dir, "rig.glb");
  seedModel(server, "rig", { model: rigFile }, { name: "Rig" });
  seedModel(server, "box", { model: join(dir, "box.glb") }, { name: "Box" });
  publish("concept", "image", [
    ["image", join(dir, "concept_front.png")],
    ["image", join(dir, "concept_back.png")],
  ]);
  publish("parts", "model", [["model", join(dir, "parts-v1.glb")]], ["--link", "made_from=concept"]);
  const older = join(SPIFFA, "page", "tests", "out", "profiles", "fake-profile-older");
  await build({ entryPoints: [join(SPIFFA, "page", "tests", "fixtures", "fake-profile-older", "index.js")], bundle: true, format: "esm", outdir: older, logLevel: "warning" });
  LOOKS.fakeOlder = await recordLook("fake-older", join(older, "index.js"));
  const pixels = await buildProfile("pixels");
  LOOKS.pixels = await recordLook("pixels", pixels);
  LOOKS.legacy = await recordLook("legacy", pixels);
  // the legacy mark, as recorded legacy builds' rows hold it
  const db = new DatabaseSync(join(server.env.SPIFFA_HOME, "spiffa.db"));
  db.exec("PRAGMA busy_timeout = 10000");
  db.prepare("UPDATE profile_builds SET meta = ? WHERE profile_id = 'legacy'").run(JSON.stringify({ legacy: true }));
  db.close();

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();

  await switching();
  await skeleton();
  await otherModels();
  await captures();
  await pins();
  await narrowAndScreenshots();
  await conceptPicture();
  await conceptOff();
  await conceptPins();

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
