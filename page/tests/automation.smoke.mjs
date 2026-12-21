// The automation contract (docs/automation.md): window.spiffaViewer's setCamera, setView, getView, info, measure and step,
// and each panel's state on its element, in headless Chromium drawing WebGL2 on SwiftShader, against a seeded server of
// its own: rig (rig.glb: clips idle and wave), bad (corrupt.glb), the fake profile recorded by the owner (its stage
// adds the sun, a DirectionalLight up and to the left of the model; it has createStand and ruledMorphs) and a look
// registered with a build command and no build.
//   flock ~/.cache/spiffa-test/locks/automation.smoke.lock node page/tests/automation.smoke.mjs      (in the checkout)
// It checks:
//   - setCamera with a quaternion and no target gives the same capture as the address's cam of getView().camera;
//   - setView({preset: 'front', o: 'clay'}) gives the capture, byte for byte, that loading ?preset=front&o=clay gives;
//   - info() on Spiffa's Three.js: backend webgl2, rig.glb's clips, state ready, alert null, wanted and profile three,
//     sun null; under the fake profile its hooks stand and ruled are the profile's, its sun is [-1, 1, 0]
//     normalised and its probes are there, the draw probe passed;
//   - a version whose model is corrupt.glb in capture mode: state model-failed, alert "Couldn't load this model", and
//     data-spiffa-state="model-failed" on panel A's element;
//   - a look with no build: wanted that look, profile three, state no-build with its Alert's title;
//   - step(0.5) while wave plays moves getView().state.t on by 0.500; measure({frames: 10}) answers its frames;
//   - after step(0) the panel setView makes anew stays held: under the fake profile with its stage ticking, the new
//     stage ticks only by 0 and two captures 0.4 s apart are the same, byte for byte;
//   - capture mode's hold=1 holds the clock from the start: under the fake profile with its stage ticking, every tick
//     is by 0 and two captures 0.4 s apart are the same, byte for byte; and the look's renderer was made for a capture
//     page (createRenderer's purpose 'capture'), where a page out of capture mode makes it for 'view';
//   - setView({panels: '1'}) from two panels, and from three, resolves once the one panel is ready (it never waited
//     on a panel gone), and setView({panels: '2'}) after it does too;
//   - none of an earlier tool's hooks (window.__fc, __panels, forest) is defined.
import { copyFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { addProfile, buildProfile, SPIFFA, fixtures, launch, notOk, ok, run, seedModel, sharp, startServer } from "./harness.mjs";

// this test's ports (8058–8060); no test reads a live tunnel's metrics (port 1)
const PORT = 8058;
const TUNNEL_PORT = 8059;
const BASE = `http://127.0.0.1:${PORT}`;
const SIZE = { width: 480, height: 360 };
const CAPTURE = `capture=1&size=${SIZE.width}x${SIZE.height}`;

let server;
let browser;
let context;
const problems = [];
const owner = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });

async function newPage() {
  const p = await context.newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  return p;
}

// a page at a version's address in capture mode, with window.spiffaViewer on it; `ready` waits for it to be ready
async function open(path, query = "", { ready = true } = {}) {
  const p = await newPage();
  await p.goto(`${BASE}${path}?${CAPTURE}${query ? `&${query}` : ""}`);
  await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  if (ready) await p.evaluate(() => window.spiffaViewer.ready());
  return p;
}

// panel A as spiffaViewer captures it: its RGBA pixels
async function pixels(p) {
  const url = await p.evaluate((s) => window.spiffaViewer.capture(s), SIZE);
  return sharp(Buffer.from(url.slice(url.indexOf(",") + 1), "base64"))
    .ensureAlpha()
    .raw()
    .toBuffer();
}
// the share of two pictures' pixels that differ by more than 8 in some channel
function differing(x, y) {
  let n = 0;
  for (let i = 0; i < x.length; i += 4) {
    if (Math.max(...[0, 1, 2, 3].map((c) => Math.abs(x[i + c] - y[i + c]))) > 8) n++;
  }
  return n / (x.length / 4);
}
const info = (p) => p.evaluate(() => window.spiffaViewer.info());
const close = (a, b) => a.length === b.length && a.every((v, i) => Math.abs(v - b[i]) < 1e-6);

// ---- setCamera and setView

async function cameras() {
  const p = await open("/a/rig/v/1");
  // a quarter turn round y from the front: looking along -x from x = 3 at the height of the chest
  const half = Math.SQRT1_2;
  await p.evaluate((q) => window.spiffaViewer.setCamera({ position: [3, 1.2, 0], quaternion: q, fov: 30 }), [0, half, 0, half]);
  const set = await pixels(p);
  const { camera, state } = await p.evaluate(() => window.spiffaViewer.getView());
  const way = camera.position.map((v, i) => camera.target[i] - v);
  if (!close(camera.position, [3, 1.2, 0]) || !(way[0] < 0) || Math.abs(way[1]) > 1e-6 || Math.abs(way[2]) > 1e-6 || state.preset !== null) {
    throw new Error(`getView() after setCamera: ${JSON.stringify({ camera, preset: state.preset })}`);
  }
  await p.close();
  const cam = [...camera.position, ...camera.target, camera.fov].map((v) => v.toFixed(3)).join(",");
  const loaded = await open("/a/rig/v/1", `cam=${cam}`);
  const share = differing(set, await pixels(loaded));
  await loaded.close();
  if (share > 0) throw new Error(`setCamera and cam=${cam} differ in ${(share * 100).toFixed(3)} % of the pixels`);
  ok(`setCamera with a quaternion and no target looks along it (getView().camera's target ${camera.target.map((v) => v.toFixed(3)).join(",")}), and gives the capture cam=${cam} gives`);

  const viewed = await open("/a/rig/v/1");
  await viewed.evaluate(() => window.spiffaViewer.setView({ preset: "front", o: "clay" }));
  const patched = await pixels(viewed);
  const { state: after } = await viewed.evaluate(() => window.spiffaViewer.getView());
  await viewed.close();
  const direct = await open("/a/rig/v/1", "preset=front&o=clay");
  const want = await pixels(direct);
  await direct.close();
  if (after.preset !== "front" || after.override !== "clay") throw new Error(`getView().state after setView: ${JSON.stringify(after)}`);
  if (Buffer.compare(patched, want) !== 0) throw new Error(`setView({preset: 'front', o: 'clay'}) and ?preset=front&o=clay differ in ${(differing(patched, want) * 100).toFixed(3)} % of the pixels`);
  ok("setView({preset: 'front', o: 'clay'}) gives the capture ?preset=front&o=clay gives, byte for byte");
}

// ---- setView to fewer panels

async function fewerPanels() {
  // setView, or a failure when it has not resolved in 20 s
  const timed = (p, patch) =>
    p.evaluate(
      (patch) =>
        Promise.race([
          window.spiffaViewer.setView(patch).then(() => "resolved"),
          new Promise((resolve) => setTimeout(() => resolve("timeout"), 20_000)),
        ]),
      patch,
    );
  for (const from of ["2", "3"]) {
    const p = await open("/a/rig/v/1", `panels=${from}`);
    const lowered = await timed(p, { panels: "1" });
    const { panels } = await info(p);
    if (lowered !== "resolved") throw new Error(`setView({panels: '1'}) from ${from} panels never resolved (info(): ${panels.length} panel(s), ${panels.map((x) => x.state).join(", ")})`);
    if (panels.length !== 1 || panels[0].state !== "ready") throw new Error(`after setView({panels: '1'}) from ${from}: ${JSON.stringify(panels.map((x) => x.state))}`);
    const raised = await timed(p, { panels: "2" });
    if (raised !== "resolved" || (await info(p)).panels.length !== 2) throw new Error(`setView({panels: '2'}) after it: ${raised}`);
    await p.close();
  }
  ok("setView({panels: '1'}) from two and from three panels resolves with the one panel ready, and setView({panels: '2'}) after it");
}

// ---- info(), and the panels' states

async function infos(fake) {
  const p = await open("/a/rig/v/1");
  const three = await info(p);
  const [a] = three.panels;
  const clips = a.models[0]?.clips.map((c) => c.name).join(",");
  if (three.backend !== "webgl2" || a.state !== "ready" || a.alert !== null || a.wanted !== "three" || a.profile !== "three" || a.sun !== null || clips !== "idle,wave") {
    throw new Error(`info() on Spiffa's Three.js: ${JSON.stringify(three)}`);
  }
  if ((await p.locator('[data-panel="A"]').getAttribute("data-spiffa-state")) !== "ready") throw new Error("panel A's element is not data-spiffa-state=ready");
  const hooks = await p.evaluate(() => [typeof window.__fc, typeof window.__panels, typeof window.forest]);
  if (hooks.some((t) => t !== "undefined")) throw new Error(`an earlier tool's hooks: ${hooks.join(", ")}`);
  await p.close();
  ok(`info() on Spiffa's Three.js: backend ${three.backend}, clips ${clips}, state ready, alert null, wanted and profile three, sun null; window.__fc, __panels and forest are undefined`);

  const look = await open("/a/rig/v/1", `profile=${fake}`);
  const [f] = (await info(look)).panels;
  await look.close();
  const sun = [-Math.SQRT1_2, Math.SQRT1_2, 0];
  if (f.hooks?.stand !== "profile" || f.hooks?.ruled !== "profile" || !close(f.sun ?? [], sun) || f.profile !== "fake" || f.wanted !== "fake" || f.build !== fake.split(":")[1] || f.probes?.draw?.ok !== true || !["frame", "clipping"].every((k) => k in (f.probes ?? {}))) {
    throw new Error(`info() under the fake profile: ${JSON.stringify(f)}`);
  }
  ok(`under the fake profile info() reports its hooks stand and ruled as the profile's, sun ${f.sun.map((v) => v.toFixed(4)).join(",")}, its build, and its probes (draw ok)`);

  const bad = await open("/a/bad/v/1", "", { ready: false });
  const failed = await bad.evaluate(() => window.spiffaViewer.ready().then(() => null, (e) => e.message));
  const [b] = (await info(bad)).panels;
  const marked = await bad.locator('[data-panel="A"][data-spiffa-state="model-failed"]').count();
  await bad.close();
  if (failed === null || b.state !== "model-failed" || b.alert !== "Couldn't load this model" || marked !== 1) throw new Error(`corrupt.glb in capture mode: ${JSON.stringify({ failed, b, marked })}`);
  ok(`corrupt.glb in capture mode: ready() fails, info() says model-failed with "${b.alert}", and panel A's element carries data-spiffa-state="model-failed"`);

  const none = await open("/a/rig/v/1", "profile=unbuilt");
  const [n] = (await info(none)).panels;
  const noneMarked = await none.locator('[data-panel="A"]').getAttribute("data-spiffa-state");
  await none.close();
  if (n.wanted !== "unbuilt" || n.profile !== "three" || n.state !== "no-build" || n.alert !== "The Unbuilt look has no build yet" || noneMarked !== "no-build") {
    throw new Error(`a look with no build: ${JSON.stringify({ n, noneMarked })}`);
  }
  ok(`a look with no build: wanted unbuilt, profile three, state no-build, alert "${n.alert}"`);
}

// ---- step and measure

async function stepAndMeasure() {
  const p = await open("/a/rig/v/1", "clip=wave&play=1");
  // the first step holds the clock, which moves on only by steps from then on
  await p.evaluate(() => window.spiffaViewer.step(0));
  const t0 = await p.evaluate(() => window.spiffaViewer.getView().state.t);
  await p.evaluate(() => window.spiffaViewer.step(0.5));
  const t1 = await p.evaluate(() => window.spiffaViewer.getView().state.t);
  // wave is 2 s long and loops
  const moved = (t1 - t0 + 2) % 2;
  if (moved.toFixed(3) !== "0.500") throw new Error(`step(0.5) moved t from ${t0} to ${t1}`);
  const measured = await p.evaluate(() => window.spiffaViewer.measure({ frames: 10 }));
  await p.close();
  if (measured.frames !== 10 || !(measured.msPerFrame > 0) || measured.backend !== "webgl2") throw new Error(`measure({frames: 10}): ${JSON.stringify(measured)}`);
  ok(`step(0.5) while wave plays moves t from ${t0.toFixed(3)} to ${t1.toFixed(3)}; measure({frames: 10}) answers ${measured.msPerFrame.toFixed(2)} ms a frame on ${measured.backend}`);
}

// a ticking look: step(0) holds the clock, and the panel setView makes anew keeps it held, so two captures a while apart
// are the same and the new stage only ever ticks by 0
async function heldThroughSetView(fake) {
  const p = await newPage();
  await p.addInitScript(() => (globalThis.__fakeAnimate = true));
  await p.goto(`${BASE}/a/rig/v/1?${CAPTURE}&profile=${fake}`);
  await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await p.evaluate(() => window.spiffaViewer.ready());
  await p.evaluate(() => window.spiffaViewer.step(0));
  const before = await p.evaluate(() => Math.max(...window.__fakeTicks.map(([stage]) => stage)));
  await p.evaluate(() => window.spiffaViewer.setView({ preset: "front" }));
  const first = await pixels(p);
  await p.waitForTimeout(400);
  const second = await pixels(p);
  const ticks = await p.evaluate((old) => window.__fakeTicks.filter(([stage]) => stage > old).map(([, , dt]) => dt), before);
  await p.close();
  if (ticks.length === 0) throw new Error("after step(0) and setView the new stage never ticked");
  if (ticks.some((dt) => dt !== 0)) throw new Error(`after step(0) and setView the new stage ticked by ${ticks.filter((dt) => dt !== 0).join(", ")} s`);
  if (Buffer.compare(first, second) !== 0) throw new Error(`after step(0) and setView two captures 0.4 s apart differ in ${(differing(first, second) * 100).toFixed(3)} % of the pixels`);
  ok(`step(0), then setView({preset: 'front'}) on a ticking look: the new panel's stage ticks ${ticks.length} times, each by 0, and two captures 0.4 s apart are the same, byte for byte`);
}

// capture mode's hold=1: a ticking look's stage never moves from the start, two captures a while apart are the same,
// and capture mode makes the look's renderer for a capture page
async function heldFromStart(fake) {
  const p = await newPage();
  await p.addInitScript(() => (globalThis.__fakeAnimate = true));
  await p.goto(`${BASE}/a/rig/v/1?${CAPTURE}&hold=1&profile=${fake}`);
  await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await p.evaluate(() => window.spiffaViewer.ready());
  const first = await pixels(p);
  await p.waitForTimeout(400);
  const second = await pixels(p);
  const { ticks, purposes } = await p.evaluate(() => ({ ticks: (window.__fakeTicks ?? []).map(([, , dt]) => dt), purposes: window.__fakePurposes ?? [] }));
  await p.close();
  if (ticks.length === 0) throw new Error("with hold=1 the stage never ticked");
  if (ticks.some((dt) => dt !== 0)) throw new Error(`with hold=1 the stage ticked by ${ticks.filter((dt) => dt !== 0).join(", ")} s`);
  if (Buffer.compare(first, second) !== 0) throw new Error(`with hold=1 two captures 0.4 s apart differ in ${(differing(first, second) * 100).toFixed(3)} % of the pixels`);
  if (purposes.length === 0 || purposes.some((purpose) => purpose !== "capture")) throw new Error(`capture mode made the look's renderers for ${JSON.stringify(purposes)}`);
  // out of capture mode the same look is made for a view
  const q = await newPage();
  await q.goto(`${BASE}/a/rig/v/1?profile=${fake}`);
  await q.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await q.evaluate(() => window.spiffaViewer.ready());
  const viewed = await q.evaluate(() => window.__fakePurposes ?? []);
  await q.close();
  if (viewed.length === 0 || viewed.some((purpose) => purpose !== "view")) throw new Error(`the viewer made the look's renderers for ${JSON.stringify(viewed)}`);
  ok(`hold=1 on a ticking look: its stage ticks ${ticks.length} times from the start, each by 0, two captures 0.4 s apart are the same, byte for byte; capture mode makes its renderer for 'capture', the viewer for 'view'`);
}

// ---- The server: models and looks

try {
  server = await startServer("automation-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  const dir = fixtures();
  seedModel(server, "rig", { model: join(dir, "rig.glb") }, { name: "Rig" });
  seedModel(server, "bad", { model: join(dir, "corrupt.glb") }, { name: "Bad" });
  // the fake profile, recorded by the owner
  const fakeDir = join(server.files, "fake-profile");
  mkdirSync(fakeDir);
  copyFileSync(await buildProfile("fake"), join(fakeDir, "index.js"));
  addProfile(server, "fake", { form: "file", path: join(fakeDir, "index.js"), entry: "index.js", title: "Fake" });
  owner("profile", "record", "fake", "--dir", fakeDir, "--entry", "index.js", "--source", JSON.stringify({ note: "fake" }), "--owner");
  const [recorded] = await server.owner("GET", "/api/profiles/fake/builds?limit=1");
  // a look Spiffa builds, never built
  const folder = join(server.files, "unbuilt-folder");
  run("go", ["run", "./internal/derive/derivetest/fakeprofile", folder], { cwd: SPIFFA });
  addProfile(server, "unbuilt", { form: "folder", path: folder, build: ["node", "build.mjs", "--copy", "{copy}"], args: { copy: "main" }, out: "out", entry: "entry.js", title: "Unbuilt" });

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 640, height: 480 }, deviceScaleFactor: 1 });

  await cameras();
  await fewerPanels();
  await infos(`fake:${recorded.build}`);
  await stepAndMeasure();
  await heldThroughSetView(`fake:${recorded.build}`);
  await heldFromStart(`fake:${recorded.build}`);

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  if (problems.length) console.log(`# the console: ${problems.join(" | ")}`);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
