// The animation bar and its one clock (ui-spec.md section 25), and the viewer's keys in one place (section 18, Keys),
// in headless Chromium drawing WebGL2 on SwiftShader, against a seeded server of its own: rig (rig.glb, the clips idle
// 1.0 s and wave 2.0 s and the shapes Grip.L, Grip.R and HatOff, with a parts file for Adjust), rig-noclip
// (rig-noclip.glb: only idle), and three looks recorded by the owner: the fake profile (poseModel and ruledMorphs
// Grip.L and Grip.R), fake-profile-older (poseModel without ruledMorphs: an older build's stand-in) and a recorded
// legacy build: the pixels-only fixture (tests/profiles/pixels) recorded, then marked legacy in its build row's meta as
// recorded legacy builds are marked (the flag is Spiffa's, never detected).
//   flock ~/.cache/spiffa-test/locks/anim.smoke.lock node page/tests/anim.smoke.mjs      (in the checkout)
// It checks:
//   - the bar: "Rest pose", "idle · 1.00 s", "wave · 2.00 s"; wave scrubbed to 500 writes clip=wave&t=1.000 and changes
//     the picture; K plays (t grows) and pauses; ↓ and ↑ the next and the previous clip; ← a step back while paused;
//     0.5× writes speed=0.5;
//   - K, ↓, Digit1 and X with the focus in the general composer, the Screenshot overlay's note and its drawing surface
//     (Freehand), and the Adjust note, change no address key and no pixel; Space flips A/B in flip mode;
//   - shapes: on Three.js no Shapes Select and Manual sliders Grip.L, Grip.R, HatOff (one writes mo); on the fake
//     profile the Select, "Other shapes" with HatOff alone (it writes mo, no shapes; HatOff keeps its weight under the
//     look's poseModel, which hears jump after a scrub and dt while playing, and nothing under Manual);
//   - a reload keeps clip, time, speed and mo; Rest pose gives the first picture again;
//   - "No clip wave" on a panel of rig-noclip, and in the clip Select of rig-noclip alone at clip=wave; the legacy build's panel stays at rest with its line, its picture the
//     same at any t, and alone it disables the bar; fake-profile-older lists all three shapes with the note, and its
//     Rest pose gives its first picture;
//   - pins on the posed surface (ui-spec.md section 18, Pins), on posed (v1 rig.glb, v2 rig-noclip.glb,
//     v3 box.glb): a pin on hand_R paused at wave 1.0 is titled "New note on hand_R_box · wave 1.00 s", its anchor has the
//     pose and its thread's words "pose wave 1.000 s"; at t=1.5 its marker follows the surface (within 2 px of where
//     the pose puts the pin's triangle, posed here in Node by three) at 50 % opacity; Go to this note's view sets
//     t=1.000 and full opacity; a Screenshot keeps the pose; on v2 Go to view toasts "This version has no clip wave:
//     showing the rest pose" with the marker at the rest pose's spot; on v3 (Outdated) the marker is at the stored
//     point;
//   - screenshots at 1440 × 900 dark and light and 390 × 844 dark into page/tests/out/anim-*.png.
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { build } from "esbuild";
import { AnimationMixer, Box3, Vector3 } from "three";
import { GLTFLoader } from "three/addons/loaders/GLTFLoader.js";
import { surfaceAt } from "../src/render/kit.js";
import { defaultSceneOnly, stampNodePaths } from "../src/render/node-paths.js";
import { addProfile, BLANK, buildProfile, SPIFFA, fixtures, launch, notOk, ok, pngInfo, project, run, seedModel, sharp, shot, sleep, startServer } from "./harness.mjs";

// this test's ports (8040–8042); no test reads a live tunnel's metrics (port 1)
const PORT = 8040;
const TUNNEL_PORT = 8041;
const BASE = `http://127.0.0.1:${PORT}`;
const LEGACY_POSE = "This recorded build keeps its own pose: switch to Three.js to play clips";
const NO_RULED = "This look does not say which shapes its rules drive: those follow the rules";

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
const bar = (p) => p.getByRole("toolbar", { name: "Animation" });
const query = (p) => Object.fromEntries(new URL(p.url()).searchParams);
// a Select's trigger is named by its value, then the Select ("wave · 2.00 s Clip")
const select = (p, name) => p.getByRole("button", { name: new RegExp(`. ${name}$`) });

async function review(p, path) {
  await p.goto(BASE + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
  await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await p.evaluate(() => window.spiffaViewer.ready());
}

// panel A as spiffaViewer captures it, after everything asked for is drawn
async function capture(p) {
  const url = await p.evaluate(() => window.spiffaViewer.capture({ width: 480, height: 360 }));
  return Buffer.from(url.slice(url.indexOf(",") + 1), "base64");
}

// the share of two pictures' pixels that differ by more than 8 in some channel
async function differing(a, b) {
  const [x, y] = await Promise.all([a, b].map((png) => sharp(png).ensureAlpha().raw().toBuffer()));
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

async function chooseClip(p, words) {
  await select(p, "Clip").click();
  await p.getByRole("listbox", { name: "Clip" }).getByRole("option", { name: words, exact: true }).click();
}

// the scrub Slider at `value` of 1000: Home, then PageUp in steps of 100
async function scrubTo(p, value) {
  const slider = bar(p).getByRole("slider", { name: "Time" });
  await slider.focus();
  await p.keyboard.press("Home");
  for (let i = 0; i < value / 100; i++) await p.keyboard.press("PageUp");
}

// the time as the bar writes it, "1.24 / 2.00 s"
const timeShown = async (p) => Number((await bar(p).getByText(/^[0-9.]+ \/ [0-9.]+ s$/).innerText()).split(" / ")[0]);

// ---- The bar, its clips, scrub, keys and speed

async function theBar() {
  await review(page, "/a/rig/v/1");
  const first = await capture(page);
  if (!((await pngInfo(first)).spread > BLANK)) throw new Error("rig v1 is blank");
  await select(page, "Clip").click();
  const options = await page.getByRole("listbox", { name: "Clip" }).getByRole("option").allInnerTexts();
  await page.keyboard.press("Escape");
  if (options.map((o) => o.trim()).join(" | ") !== "Rest pose | idle · 1.00 s | wave · 2.00 s") throw new Error(`the clips listed: ${JSON.stringify(options)}`);
  await chooseClip(page, "wave · 2.00 s");
  await scrubTo(page, 500);
  const q = query(page);
  if (q.clip !== "wave" || q.t !== "1.000") throw new Error(`after the scrub: ${page.url()}`);
  const scrubbed = await capture(page);
  const share = await differing(first, scrubbed);
  if (!(share > 0.002)) throw new Error(`wave at 1.0 s changed ${(share * 100).toFixed(2)} % of the pixels`);
  ok(`the bar lists Rest pose, idle · 1.00 s and wave · 2.00 s; wave scrubbed to 500 writes clip=wave&t=1.000 and changes ${(share * 100).toFixed(1)} % of the pixels`);

  await viewerBox(page).focus();
  await page.keyboard.press("k");
  await until("play=1", () => query(page).play === "1");
  await sleep(400);
  const playing = await timeShown(page);
  await page.keyboard.press("k");
  await until("the pause", () => !("play" in query(page)));
  const paused = Number(query(page).t);
  if (!(playing > 1 && paused > 1)) throw new Error(`K played from 1.00 to ${playing} and paused at ${paused}`);
  ok(`K plays (the time shown grew to ${playing.toFixed(2)} s) and pauses (t=${query(page).t})`);

  await page.keyboard.press("ArrowUp");
  if (query(page).clip !== "idle") throw new Error(`↑ from wave: ${page.url()}`);
  await page.keyboard.press("ArrowDown");
  if (query(page).clip !== "wave") throw new Error(`↓ from idle: ${page.url()}`);
  await scrubTo(page, 500);
  await viewerBox(page).focus();
  await page.keyboard.press("ArrowLeft");
  if (query(page).t !== "0.967") throw new Error(`← from 1.000: ${page.url()}`);
  await bar(page).getByRole("radio", { name: "0.5×" }).click();
  if (query(page).speed !== "0.5") throw new Error(`0.5×: ${page.url()}`);
  await bar(page).getByRole("radio", { name: "1×" }).click();
  if ("speed" in query(page)) throw new Error(`1×: ${page.url()}`);
  ok("on the canvas ↑ goes to idle and ↓ back to wave, ← steps back to t=0.967 while paused; 0.5× writes speed=0.5 and 1× drops it");
}

// ---- Keys typed where they are text, or drawn

async function keysLeftAlone() {
  await review(page, "/a/rig/v/1?clip=wave&t=1");
  const before = await capture(page);
  const press = async (where) => {
    const was = page.url();
    for (const key of ["k", "ArrowDown", "Digit1", "x"]) await page.keyboard.press(key);
    await sleep(300);
    if (page.url() !== was) throw new Error(`keys typed in ${where} changed the address: ${was} → ${page.url()}`);
    const share = await differing(before, await capture(page));
    if (share > 0) throw new Error(`keys typed in ${where} changed ${(share * 100).toFixed(2)} % of the pixels`);
  };

  const general = page.getByRole("textbox", { name: "Add a comment" });
  await general.focus();
  await press("the general composer");
  await general.fill("");

  await page.getByRole("toolbar", { name: "3D viewer" }).getByRole("button", { name: "Screenshot" }).click();
  const overlay = page.getByRole("dialog", { name: "Screenshot" });
  await overlay.waitFor({ timeout: 10_000 });
  await overlay.getByRole("textbox", { name: "Note" }).focus();
  await press("the Screenshot overlay's note");
  await overlay.getByRole("textbox", { name: "Note" }).fill("");
  await overlay.getByRole("radio", { name: "Freehand" }).click();
  const picture = overlay.getByRole("img").first();
  const b = await picture.boundingBox();
  await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
  await press("the Screenshot overlay's drawing surface (Freehand)");
  await overlay.getByRole("button", { name: "Cancel" }).click();
  await overlay.waitFor({ state: "detached" });

  await page.getByRole("toolbar", { name: "3D viewer" }).getByRole("button", { name: "Adjust" }).click();
  const card = page.getByRole("region", { name: "Adjust" });
  await card.getByRole("textbox").first().focus();
  await press("the Adjust note");
  await card.getByRole("textbox").first().fill("");
  await page.getByRole("toolbar", { name: "3D viewer" }).getByRole("button", { name: "Adjust" }).click();
  ok("K, ↓, Digit1 and X in the general composer, the Screenshot overlay's note and drawing surface, and the Adjust note change no address key and no pixel");

  await review(page, "/a/rig/v/1?panels=2&cmp=flip&clip=wave&t=1");
  await viewerBox(page).focus();
  await page.keyboard.press("Space");
  await until("the B chip", async () => (await page.locator("[data-flip]").innerText()).trim() === "B");
  ok("with 2 panels in A/B flip, Space still flips to B");
}

// ---- Shapes

async function shapes() {
  await review(page, "/a/rig/v/1?clip=wave&t=1");
  if (await select(page, "Shapes").count()) throw new Error("the Shapes Select shows on Spiffa's Three.js");
  const names = await page.locator("label").filter({ hasText: /^(Grip\.L|Grip\.R|HatOff)$/ }).allInnerTexts();
  if (names.sort().join(" ") !== "Grip.L Grip.R HatOff") throw new Error(`the Manual sliders: ${JSON.stringify(names)}`);
  await page.getByRole("slider", { name: "Grip.R" }).focus();
  await page.keyboard.press("End");
  const mo = JSON.parse(Buffer.from(query(page).mo ?? "", "base64url").toString() || "{}");
  if (mo["Grip.R"] !== 1) throw new Error(`Grip.R at 1: ${page.url()}`);
  ok("on Three.js no Shapes Select; Manual sliders Grip.L, Grip.R and HatOff; Grip.R at 1 writes mo");

  await review(page, `/a/rig/v/1?profile=${LOOKS.fake}&clip=wave&t=1`);
  if ((await select(page, "Shapes").count()) !== 1) throw new Error("no Shapes Select on the fake profile");
  await page.getByRole("button", { name: "Other shapes" }).waitFor();
  const others = await page.locator("label").filter({ hasText: /^(Grip\.L|Grip\.R|HatOff)$/ }).allInnerTexts();
  if (others.join(" ") !== "HatOff") throw new Error(`Other shapes under the look's rules: ${JSON.stringify(others)}`);
  const before = await capture(page);
  await page.getByRole("slider", { name: "HatOff" }).focus();
  await page.keyboard.press("End");
  const q = query(page);
  const weights = JSON.parse(Buffer.from(q.mo ?? "", "base64url").toString() || "{}");
  if (weights.HatOff !== 1 || "shapes" in q) throw new Error(`HatOff at 1: ${page.url()}`);
  const share = await differing(before, await capture(page));
  if (!(share > 0)) throw new Error("HatOff at 1 under the look's rules changed no pixel");
  ok(`on the fake profile the Shapes Select shows, Other shapes lists HatOff alone, and HatOff at 1 writes mo, no shapes, and keeps its weight under the look's poseModel (${(share * 100).toFixed(2)} % of the pixels changed)`);

  const poses = () => page.evaluate(() => window.__fakePoses ?? []);
  await page.evaluate(() => (window.__fakePoses = []));
  await scrubTo(page, 300);
  await until("poseModel after the scrub", async () => (await poses()).length > 0);
  const scrubbed = await poses();
  if (!scrubbed.every((c) => c.jump === true && c.clip === "wave")) throw new Error(`poseModel after a scrub: ${JSON.stringify(scrubbed)}`);
  await page.evaluate(() => (window.__fakePoses = []));
  await viewerBox(page).focus();
  await page.keyboard.press("k");
  await sleep(500);
  await page.keyboard.press("k");
  // the pause is a jump to the time the last advance reached: the look settles there, as a reload at that t would
  await until("poseModel hears the pause as a jump", async () => (await poses()).at(-1)?.jump === true);
  const played = await poses();
  if (!played.some((c) => c.jump === false && c.dt > 0)) throw new Error(`poseModel while playing: ${JSON.stringify(played)}`);
  await select(page, "Shapes").click();
  await page.getByRole("listbox", { name: "Shapes" }).getByRole("option", { name: "Manual", exact: true }).click();
  if (query(page).shapes !== "manual") throw new Error(`Manual: ${page.url()}`);
  await page.evaluate(() => (window.__fakePoses = []));
  await scrubTo(page, 700);
  await sleep(300);
  if ((await poses()).length) throw new Error(`poseModel under Manual: ${JSON.stringify(await poses())}`);
  ok(`the fake's poseModel hears jump: true after a scrub, dt while playing and jump: true at the K pause (${played.filter((c) => !c.jump).length} frames), and nothing under Manual (shapes=manual)`);
}

// ---- A reload, and Rest pose

async function reloadAndRest() {
  await review(page, "/a/rig/v/1");
  const first = await capture(page);
  await chooseClip(page, "wave · 2.00 s");
  await scrubTo(page, 500);
  await bar(page).getByRole("radio", { name: "0.5×" }).click();
  await page.getByRole("slider", { name: "HatOff" }).focus();
  await page.keyboard.press("End");
  const kept = query(page);
  const posed = await capture(page);
  await page.reload();
  await page.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await page.evaluate(() => window.spiffaViewer.ready());
  const again = query(page);
  if (JSON.stringify(again) !== JSON.stringify(kept)) throw new Error(`after the reload: ${JSON.stringify(again)}, before ${JSON.stringify(kept)}`);
  if ((await timeShown(page)) !== 1 || (await bar(page).getByRole("radio", { name: "0.5×" }).getAttribute("aria-checked")) !== "true") throw new Error("the bar after the reload");
  const share = await differing(posed, await capture(page));
  if (share > 0) throw new Error(`the reload changed ${(share * 100).toFixed(2)} % of the pixels`);
  ok(`a reload keeps clip, time, speed and mo (${new URL(page.url()).search}) and draws the same picture`);

  await page.getByRole("slider", { name: "HatOff" }).focus();
  await page.keyboard.press("Home");
  await chooseClip(page, "Rest pose");
  if ("clip" in query(page) || "t" in query(page)) throw new Error(`Rest pose: ${page.url()}`);
  const rest = await capture(page);
  if (!rest.equals(first)) throw new Error(`Rest pose differs from the first picture in ${((await differing(first, rest)) * 100).toFixed(3)} % of the pixels`);
  ok("Rest pose drops clip and t and gives the first load's picture byte for byte");
}

// ---- Panels whose model lacks the clip, a recorded legacy build, an older build

async function otherPanels() {
  await review(page, "/a/rig/v/1?panels=2&p2=rig-noclip~1~model~three&clip=wave&t=1");
  await page.getByRole("group", { name: "Panel B" }).getByText("No clip wave", { exact: true }).waitFor();
  ok('panel B on rig-noclip says "No clip wave" in its header');

  // one panel whose model lacks the clip: the clip Select says so, the time waits for a clip, scrub and play are off
  await review(page, "/a/rig-noclip/v/1?clip=wave&t=1.000");
  const chosen = (await select(page, "Clip").innerText()).trim();
  const time = (await bar(page).getByText(/^[0-9.]+ \/ [0-9.]+ s$/).innerText()).trim();
  const off = [await bar(page).getByRole("slider", { name: "Time" }).isDisabled(), await bar(page).getByRole("button", { name: "Play" }).isDisabled()];
  if (!chosen.startsWith("No clip wave") || time !== "0.00 / 0.00 s" || off.some((x) => !x)) throw new Error(`one panel without wave: the Select shows ${JSON.stringify(chosen)}, the time ${time}, scrub and play disabled ${off}`);
  ok('one panel on rig-noclip at clip=wave: the clip Select shows "No clip wave", the time "0.00 / 0.00 s", scrub and play disabled');

  // panel A on the legacy build, beside panel B on Three.js
  const legacy = async (pose) => {
    await review(page, `/a/rig/v/1?profile=${LOOKS.legacy}&panels=2&p2=rig~1~model~three${pose}`);
    return capture(page);
  };
  const rest = await legacy("");
  if (!((await pngInfo(rest)).spread > BLANK)) throw new Error("the legacy panel is blank");
  const early = await legacy("&clip=wave&t=0.5");
  await page.getByRole("group", { name: "Panel A" }).getByText(LEGACY_POSE, { exact: true }).waitFor();
  const late = await legacy("&clip=wave&t=1.5");
  if (!early.equals(late)) throw new Error(`the legacy panel at t=0.5 and t=1.5 differs in ${((await differing(early, late)) * 100).toFixed(3)} % of the pixels`);
  if (!rest.equals(early)) throw new Error(`the legacy panel at wave differs from its rest pose in ${((await differing(rest, early)) * 100).toFixed(3)} % of the pixels`);
  await review(page, `/a/rig/v/1?profile=${LOOKS.legacy}&clip=wave&t=1`);
  if (!(await select(page, "Clip").isDisabled())) throw new Error("the Clip select is enabled with every panel on a recorded legacy build");
  ok(`a recorded legacy build's panel stays at the rest pose with "${LEGACY_POSE}" in its header, the same picture at any t; alone, it disables the bar`);

  await review(page, `/a/rig/v/1?profile=${LOOKS.fakeOlder}`);
  const first = await capture(page);
  await page.getByRole("button", { name: "Other shapes" }).waitFor();
  const listed = await page.locator("label").filter({ hasText: /^(Grip\.L|Grip\.R|HatOff)$/ }).allInnerTexts();
  await page.getByText(NO_RULED, { exact: true }).waitFor();
  if (listed.sort().join(" ") !== "Grip.L Grip.R HatOff") throw new Error(`Other shapes on fake-profile-older: ${JSON.stringify(listed)}`);
  await chooseClip(page, "wave · 2.00 s");
  await scrubTo(page, 500);
  await chooseClip(page, "Rest pose");
  const restOlder = await capture(page);
  if (!restOlder.equals(first)) throw new Error(`fake-profile-older's Rest pose differs from its first picture in ${((await differing(first, restOlder)) * 100).toFixed(3)} % of the pixels`);
  ok("fake-profile-older lists Grip.L, Grip.R and HatOff under Other shapes with the note, and its Rest pose gives its first picture byte for byte");
}

// ---- Pins on the posed surface

// the camera the posed pins are seen from: close on the right arm, whose hand wave lifts
const PIN_CAMERA = { position: [-0.5, 1.4, 2.5], target: [-0.5, 1.4, 0], fov: 40, projection: "perspective" };
const PIN_CAM = [...PIN_CAMERA.position, ...PIN_CAMERA.target, PIN_CAMERA.fov].join(",");
const NO_WAVE = "This version has no clip wave: showing the rest pose";

const toolbar = (p) => p.getByRole("toolbar", { name: "3D viewer" });
const details = (p) => p.getByRole("complementary", { name: "Details" });
const canvasOf = (p) => viewerBox(p).locator('[data-panel="A"] canvas').first();
const marker = (p, n) => viewerBox(p).locator(`[data-panel="A"] [data-pin="${n}"]`);
const threadsOf = (slug) => server.owner("GET", `/api/assets/${slug}/-/threads`);
// a marker's opacity on the page: its own and its wrappers'
const opacityOf = (locator) =>
  locator.evaluate((el) => {
    let o = 1;
    for (let e = el; e; e = e.parentElement) o *= Number(getComputedStyle(e).opacity);
    return o;
  });

// rig.glb posed in Node by three, as Spiffa poses it (its AnimationMixer at `time` of `clip`; null: the rest pose):
// {centre (hand_R's box's middle), locate(pin) (where the pose puts a pin's triangle and barycentric)}
async function rigAt(clip, time) {
  const bytes = readFileSync(rigFile);
  const gltf = await new GLTFLoader().register(defaultSceneOnly).parseAsync(bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength), "");
  stampNodePaths(gltf);
  const root = gltf.scene;
  if (clip) {
    const mixer = new AnimationMixer(root);
    mixer.clipAction(gltf.animations.find((c) => c.name === clip)).play();
    mixer.setTime(time);
  }
  root.updateMatrixWorld(true);
  root.traverse((o) => o.isSkinnedMesh && o.skeleton.update());
  let hand = null;
  root.traverse((o) => (hand ??= o.isMesh && o.userData.spiffaNode === "hand_R_box" ? o : null));
  return {
    centre: new Box3().setFromObject(hand, true).getCenter(new Vector3()).toArray(),
    locate: (pin) => surfaceAt(root, pin).point,
  };
}

// how far marker n's middle is from where `camera` puts `point` on panel A's canvas, in px
async function markerOff(p, n, camera, point) {
  const [m, c] = await Promise.all([marker(p, n).boundingBox(), canvasOf(p).boundingBox()]);
  if (!m) return Infinity;
  const at = project(camera, point, c);
  return Math.hypot(m.x + m.width / 2 - (c.x + at.x), m.y + m.height / 2 - (c.y + at.y));
}

async function posedPins() {
  await review(page, `/a/posed/v/1?clip=wave&t=1&cam=${PIN_CAM}`);
  const canvas = await canvasOf(page).boundingBox();
  const hand = project(PIN_CAMERA, (await rigAt("wave", 1)).centre, canvas);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await page.mouse.click(canvas.x + hand.x, canvas.y + hand.y);
  const composer = page.getByRole("region", { name: /^New note on / });
  await composer.waitFor({ timeout: 5000 });
  const title = await composer.getByRole("heading").innerText();
  if (title !== "New note on hand_R_box · wave 1.00 s") throw new Error(`the composer's title: ${title}`);
  await composer.getByRole("textbox", { name: "Note" }).fill("The raised hand");
  await composer.getByRole("button", { name: "Send" }).click();
  await composer.waitFor({ state: "detached", timeout: 10_000 });
  const [t] = await threadsOf("posed");
  if (JSON.stringify(t?.anchor.pose) !== JSON.stringify({ clip: "wave", time: 1, shapes: "manual" }) || !t.words.includes("pose wave 1.000 s"))
    throw new Error(`the pin sent: ${JSON.stringify(t)}`);
  ok(`a pin on hand_R paused at wave 1.0: the composer "${title}", its anchor's pose ${JSON.stringify(t.anchor.pose)}, words "${t.words}"`);

  // to 1.4 s, then three steps of 1/30 s on the canvas
  await scrubTo(page, 700);
  await viewerBox(page).focus();
  for (let i = 0; i < 3; i++) await page.keyboard.press("ArrowRight");
  if (query(page).t !== "1.500") throw new Error(`the scrub to 1.5 s: ${page.url()}`);
  const later = (await rigAt("wave", 1.5)).locate(t.anchor.pin);
  await until("marker 1 at wave 1.5 s's spot, at 50 %", async () => (await markerOff(page, 1, PIN_CAMERA, later)) <= 2 && (await opacityOf(marker(page, 1))) === 0.5);
  const followed = await markerOff(page, 1, PIN_CAMERA, later);
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await until("t=1.000 and full opacity", async () => query(page).t === "1.000" && (await opacityOf(marker(page, 1))) === 1);
  const back = await markerOff(page, 1, t.anchor.camera, t.anchor.pin.point);
  if (!(back <= 2)) throw new Error(`back at the note's view marker 1 is ${back.toFixed(2)} px from its point`);
  ok(`at t=1.5 marker 1 follows the surface (${followed.toFixed(2)} px from where the pose puts its triangle) at 50 %; Go to this note's view sets t=1.000, full opacity, the marker on its point (${back.toFixed(2)} px)`);

  await toolbar(page).getByRole("button", { name: "Screenshot" }).click();
  const overlay = page.getByRole("dialog", { name: "Screenshot" });
  await overlay.waitFor({ timeout: 10_000 });
  await overlay.getByRole("textbox", { name: "Note" }).fill("At the top of the wave");
  await overlay.getByRole("button", { name: "Send" }).click();
  await overlay.waitFor({ state: "detached", timeout: 15_000 });
  const shotThread = (await threadsOf("posed")).find((x) => x.anchor.screenshot);
  if (JSON.stringify(shotThread?.anchor.pose) !== JSON.stringify({ clip: "wave", time: 1, shapes: "manual" })) throw new Error(`the Screenshot sent: ${JSON.stringify(shotThread)}`);
  ok(`a Screenshot at that pose keeps it in its anchor; its words "${shotThread.words}"`);

  // v2 lacks wave: Go to view toasts and shows the rest pose, the marker where the rest pose puts the pin
  await review(page, `/a/posed/v/2?cam=${PIN_CAM}`);
  await marker(page, 1).click();
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await page.getByText(NO_WAVE, { exact: true }).waitFor({ timeout: 5000 });
  const rest = (await rigAt(null)).locate(t.anchor.pin);
  await until("marker 1 at the rest pose's spot", async () => (await markerOff(page, 1, t.anchor.camera, rest)) <= 2);
  if ("clip" in query(page)) throw new Error(`Go to view on v2: ${page.url()}`);
  ok(`on v2 (rig-noclip.glb) Go to this note's view toasts "${NO_WAVE}", stays at the rest pose, and marker 1 sits at the rest pose's spot (${(await markerOff(page, 1, t.anchor.camera, rest)).toFixed(2)} px)`);

  // v3's box lacks hand_R: the pin is Outdated, drawn at its stored point (with Notes on)
  await review(page, `/a/posed/v/3?cam=${PIN_CAM}`);
  await toolbar(page).getByRole("button", { name: "Notes" }).click();
  await until("marker 1 at the stored point", async () => (await markerOff(page, 1, PIN_CAMERA, t.anchor.pin.point)) <= 2);
  ok(`on v3 (box.glb, Outdated) marker 1 sits at the pin's stored point (${(await markerOff(page, 1, PIN_CAMERA, t.anchor.pin.point)).toFixed(2)} px)`);
}

// ---- Screenshots

async function screenshots() {
  await review(page, `/a/rig/v/1?profile=${LOOKS.fake}&clip=wave&t=1.24`);
  // the bar under the canvas, at the window's foot
  await page.evaluate(() => document.querySelector('[aria-label="Animation"]').scrollIntoView({ block: "center" }));
  await shot(page, "anim-1440-dark");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, "anim-1440-light");
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => window.spiffaViewer.ready());
  await sleep(600);
  await bar(page).scrollIntoViewIfNeeded();
  await shot(page, "anim-390-dark");
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  await page.setViewportSize({ width: 1440, height: 900 });
  ok("screenshots anim-1440-dark, anim-1440-light and anim-390-dark in page/tests/out/ (390 px: no sideways scroll)");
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
  server = await startServer("anim-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  const dir = fixtures();
  const parts = join(server.files, "rig-parts.json");
  writeFileSync(parts, JSON.stringify({ spiffaParts: 1, parts: [{ name: "head", nodes: ["head_box"], pivot: [0, 1.6, 0], axes: "body" }] }));
  seedModel(server, "rig", { model: join(dir, "rig.glb"), parts }, { name: "Rig" });
  seedModel(server, "rig-noclip", { model: join(dir, "rig-noclip.glb") }, { name: "Rig without wave" });
  rigFile = join(dir, "rig.glb");
  for (const file of ["rig.glb", "rig-noclip.glb", "box.glb"]) seedModel(server, "posed", { model: join(dir, file) }, { name: "Posed pins" });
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

  await theBar();
  await keysLeftAlone();
  await shapes();
  await reloadAndRest();
  await otherPanels();
  await posedPins();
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
