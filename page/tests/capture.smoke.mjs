// derive/capture.mjs, which drives the viewer through window.spiffaViewer with a plan on stdin, and derive/shot.mjs on the
// launcher they share (derive/browser.mjs), against a seeded server of its own: rig (rig.glb), box (box.glb), bad
// (corrupt.glb) and a look registered with a build command and no build.
//   flock ~/.cache/spiffa-test/locks/capture.smoke.lock node page/tests/capture.smoke.mjs      (in the checkout)
// It checks:
//   - one shot: a PNG of its size, not blank, and the answer's line for it;
//   - two shots in one page load: loads 1, and the clay shot differs from the material one;
//   - the answer's readouts: each shot's panels (info()), the console (warnings only here) and no request elsewhere;
//     overlays false leaves a lineup's names out of the picture;
//   - corrupt.glb: exit 1 naming model-failed and "Couldn't load this model", no file, and no chrome-headless-shell
//     process with the run's profile folder left (nor the folder);
//   - a look with no build: exit 1, asked for it but drew three, with its no-build Alert's words; no file;
//   - a ready page whose measure runs out of time: exit 1 naming the call and that the page was ready; no file;
//   - a server, and a DevTools address, that take the connection and never answer: the one-line words of a page not
//     ready in time (loading);
//   - a headless shell the test starts with --remote-debugging-port, captured with cdp: the picture, and afterwards the
//     shell still answers /json/version and holds no context of the capture's;
//   - that shell gone during a shot: exit 1 with one line on stderr, no file;
//   - the GPU route's draw path, on WebGPU (a headless shell with WebGPU on SwiftShader, over cdp): shots that set a
//     view after the first make the panels anew on the page's shared WebGPU renderer, clay is captured twice and then
//     another view, and each is still captured;
//   - on that WebGPU shell, a look whose mesh the GPU refuses (tests/profiles/gpu-error, recorded as gpu-error): exit 1
//     with one line naming model-failed, "Couldn't draw this view" and the GPU's words, no file, and with --measure no
//     time;
//   - shot.mjs still writes its 256 × 256 PNG, and leaves no profile folder.
import { spawn, spawnSync } from "node:child_process";
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { createServer } from "node:net";
import { join } from "node:path";
import { addProfile, BLANK, CHROMIUM, chromiumPath, SPIFFA, buildProfile, fixtures, notOk, ok, playwright, pngInfo, run, seedModel, sharp, sleep, startServer } from "./harness.mjs";

// this test's ports (8061–8063): the server, its remote listener, and the headless shell's DevTools
const PORT = 8061;
const TUNNEL_PORT = 8062;
const DEVTOOLS_PORT = 8063;
const BASE = `http://127.0.0.1:${PORT}`;
const CAPTURE = join(SPIFFA, "derive", "capture.mjs");
const SHOT = join(SPIFFA, "derive", "shot.mjs");

let server;
let shell;
// the recorded gpu-error look, as an address's profile names it
let GPU_ERROR;
const owner = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });

// a folder of the run's own, removed when the test ends
const scratch = mkdtempSync(join(tmpdir(), "spiffa-capture-smoke-"));
const folder = (name) => {
  const dir = join(scratch, name);
  mkdirSync(dir);
  return dir;
};

// node <script> with `input` on stdin and TMPDIR a folder of its own (where a launched browser keeps its profile):
// {status, stdout, stderr, tmp}
function node(script, args, input, env = {}) {
  const tmp = folder(`tmp-${Math.random().toString(36).slice(2)}`);
  const r = spawnSync(process.execPath, [script, ...args], {
    input,
    env: { ...process.env, SPIFFA_CHROMIUM: CHROMIUM, TMPDIR: tmp, ...env },
    timeout: 120_000,
  });
  return { status: r.status, stdout: r.stdout.toString(), stderr: r.stderr.toString().trim(), tmp };
}
const capture = (plan) => node(CAPTURE, [], JSON.stringify({ timeoutMs: 60_000, ...plan }));

// the browsers still running whose command line names `dir`
function browsersIn(dir) {
  return spawnSync("ps", ["-eo", "args"])
    .stdout.toString()
    .split("\n")
    .filter((line) => line.includes("chrome-headless-shell") && line.includes(dir));
}
function nothingLeft(r) {
  const left = browsersIn(r.tmp);
  if (left.length) throw new Error(`browsers left with the run's profile folder: ${left.join(" | ")}`);
  // the profile folder browser.mjs makes (Chromium's own temp files, such as a renderer's empty shared-memory file
  // left when its process is ended, are Chromium's)
  const profiles = readdirSync(r.tmp).filter((name) => name.startsWith("spiffa-browser-"));
  if (profiles.length) throw new Error(`the run's profile folder is left: ${profiles.join(", ")}`);
}

const pixels = (path) => sharp(readFileSync(path)).ensureAlpha().raw().toBuffer();
// the share of two pictures' pixels that differ by more than 8 in some channel
function differing(x, y) {
  let n = 0;
  for (let i = 0; i < x.length; i += 4) {
    if (Math.max(...[0, 1, 2, 3].map((c) => Math.abs(x[i + c] - y[i + c]))) > 8) n++;
  }
  return n / (x.length / 4);
}
const answer = (r) => {
  if (r.status !== 0) throw new Error(`capture.mjs exited ${r.status}: ${r.stderr}`);
  return JSON.parse(r.stdout);
};

// ---- pictures

async function oneShot() {
  const out = join(folder("one"), "front.png");
  const r = capture({ url: `${BASE}/a/rig/v/1?capture=1&size=320x240`, slug: "rig", n: 1, shots: [{ name: "front", view: { preset: "front" }, out }] });
  const said = answer(r);
  const png = await pngInfo(readFileSync(out));
  if (png.width !== 320 || png.height !== 240 || png.spread <= BLANK) throw new Error(`front.png is ${png.width} × ${png.height}, grey spread ${png.spread.toFixed(2)}`);
  const [s] = said.shots;
  if (said.loads !== 1 || said.backend !== "webgl2" || said.adapter !== null || s?.name !== "front" || s.out !== out || s.width !== 320 || s.height !== 240) {
    throw new Error(`capture.mjs answered ${r.stdout}`);
  }
  nothingLeft(r);
  ok(`one shot: a 320 × 240 PNG, not blank (grey spread ${png.spread.toFixed(1)}), answered ${JSON.stringify({ ...said, shots: said.shots.map(({ panels, ...shot }) => shot) })}, and no browser or profile folder left`);
}

async function twoShots() {
  const dir = folder("two");
  const shots = [
    { name: "material", view: { preset: "front" }, out: join(dir, "material.png") },
    { name: "clay", view: { preset: "front", o: "clay" }, size: "320x240", out: join(dir, "clay.png") },
  ];
  const said = answer(capture({ url: `${BASE}/a/rig/v/1?capture=1&size=320x240`, slug: "rig", n: 1, shots }));
  if (said.loads !== 1 || said.shots.map((s) => s.name).join(",") !== "material,clay") throw new Error(`capture.mjs answered ${JSON.stringify(said)}`);
  const share = differing(await pixels(shots[0].out), await pixels(shots[1].out));
  if (share < 0.01) throw new Error(`the clay shot differs from the material one in ${(share * 100).toFixed(3)} % of its pixels`);
  ok(`two shots in one page load (loads ${said.loads}): the clay shot differs from the material one in ${(share * 100).toFixed(1)} % of its pixels`);
}

// the answer's readouts: each shot's panels as info() tells of them, the page's console and its requests elsewhere; and
// overlays false leaves a lineup's names out of the picture
async function readouts() {
  const dir = folder("readouts");
  const line = Buffer.from(JSON.stringify([{ asset: "rig", version: 1, label: "Rig" }, { asset: "box", version: 1, label: "Box" }])).toString("base64url");
  const url = `${BASE}/a/rig/v/1?capture=1&size=320x240&line=${line}`;
  const named = answer(capture({ url, slug: "rig", n: 1, shots: [{ name: "named", out: join(dir, "named.png") }] }));
  const bare = answer(capture({ url, slug: "rig", n: 1, overlays: false, shots: [{ name: "bare", out: join(dir, "bare.png") }] }));
  const [panel] = bare.shots[0].panels;
  if (panel?.label !== "A" || panel.state !== "ready" || panel.profile !== "three" || !Array.isArray(named.shots[0].panels)) throw new Error(`the shot's panels: ${JSON.stringify(bare.shots[0].panels)}`);
  for (const said of [named, bare]) {
    if (!Array.isArray(said.console) || said.console.some((m) => !["error", "warning", "pageerror"].includes(m.type) || typeof m.text !== "string")) throw new Error(`the console: ${JSON.stringify(said.console)}`);
    if (said.console.some((m) => m.type !== "warning")) throw new Error(`errors on the page: ${JSON.stringify(said.console)}`);
    if (!Array.isArray(said.offOrigin) || said.offOrigin.length) throw new Error(`requests elsewhere: ${JSON.stringify(said.offOrigin)}`);
  }
  const share = differing(await pixels(join(dir, "named.png")), await pixels(join(dir, "bare.png")));
  if (!(share > 0)) throw new Error("overlays false: the lineup's names are still in the picture");
  ok(`the answer's readouts: panel A ${panel.state} in ${panel.profile}, ${bare.console.length} console warnings and no error, no request elsewhere; overlays false leaves the lineup's names out (${(share * 100).toFixed(2)} % of the pixels differ)`);
}

// ---- failures

async function failed() {
  const out = join(folder("bad"), "bad.png");
  const r = capture({ url: `${BASE}/a/bad/v/1?capture=1&size=320x240`, slug: "bad", n: 1, shots: [{ name: "bad", out }] });
  const want = "capture: bad v1 is not ready: model-failed: Couldn't load this model";
  if (r.status !== 1 || r.stderr !== want || r.stdout !== "") throw new Error(`corrupt.glb: exit ${r.status}, stderr ${JSON.stringify(r.stderr)}, stdout ${JSON.stringify(r.stdout)}`);
  if (existsSync(out)) throw new Error("corrupt.glb: a picture was written");
  nothingLeft(r);
  ok(`corrupt.glb: exit 1 with "${r.stderr}", no file, and no browser or profile folder left`);

  const none = join(folder("none"), "none.png");
  const n = capture({ url: `${BASE}/a/rig/v/1?capture=1&size=320x240&profile=unbuilt`, slug: "rig", n: 1, shots: [{ name: "none", out: none }] });
  const fallback = "capture: rig v1 asked for unbuilt but drew three: The Unbuilt look has no build yet";
  if (n.status !== 1 || n.stderr !== fallback) throw new Error(`a look with no build: exit ${n.status}, stderr ${JSON.stringify(n.stderr)}`);
  if (existsSync(none)) throw new Error("a look with no build: a Three.js picture was written in its place");
  nothingLeft(n);
  ok(`a look with no build: exit 1 with "${n.stderr}", and no file`);
}

// a page that was ready and then ran out of time (a measure longer than the run's time) says so, and which call:
// exit 1, one line, no file
async function lateAfterReady() {
  const out = join(folder("late-measure"), "front.png");
  const r = capture({ url: `${BASE}/a/rig/v/1?capture=1&size=320x240`, slug: "rig", n: 1, timeoutMs: 20_000, measure: 1_000_000, shots: [{ name: "front", out }] });
  const want = /^capture: rig v1 ran out of time after 20 s in measure\(\), after the page was ready: ready$/;
  if (r.status !== 1 || !want.test(r.stderr) || r.stdout !== "") throw new Error(`a late measure: exit ${r.status}, stderr ${JSON.stringify(r.stderr)}, stdout ${JSON.stringify(r.stdout)}`);
  if (existsSync(out)) throw new Error("a late measure: a picture was written");
  nothingLeft(r);
  ok(`a ready page whose measure runs out of time: exit 1 with "${r.stderr}", no file`);
}

// a server, or a DevTools address, that takes the connection and never answers: page.goto, or connectOverCDP, runs
// out of time, and the words are the one-line state words of a page not ready in time
async function silentServers() {
  const silent = createServer(() => {});
  await new Promise((resolve) => silent.listen(0, "127.0.0.1", resolve));
  const { port } = silent.address();
  try {
    const out = join(folder("silent"), "silent.png");
    const r = capture({ url: `http://127.0.0.1:${port}/a/box/v/1?capture=1&size=320x240`, slug: "box", n: 1, timeoutMs: 4000, shots: [{ name: "silent", out }] });
    const want = "capture: box v1 was not ready after 4 s: loading: The 3D viewer is not on screen.";
    if (r.status !== 1 || r.stderr !== want) throw new Error(`a server that never answers: exit ${r.status}, stderr ${JSON.stringify(r.stderr)}`);
    if (existsSync(out)) throw new Error("a server that never answers: a picture was written");
    nothingLeft(r);
    ok(`a server that never answers: exit 1 with "${r.stderr}"`);

    const ws = `ws://127.0.0.1:${port}/devtools/browser/x`;
    const c = capture({ url: `${BASE}/a/box/v/1?capture=1&size=320x240`, slug: "box", n: 1, timeoutMs: 4000, cdp: ws, shots: [{ name: "silent", out }] });
    const cdpWant = `capture: box v1 was not ready after 4 s: loading: The browser at ${ws} did not answer.`;
    if (c.status !== 1 || c.stderr !== cdpWant) throw new Error(`a DevTools address that never answers: exit ${c.status}, stderr ${JSON.stringify(c.stderr)}`);
    ok(`a DevTools address that never answers: exit 1 with "${c.stderr}"`);
  } finally {
    silent.close();
    silent.closeAllConnections?.();
  }
}

// ---- a browser of the caller's, over CDP

// the DevTools version of the shell on DEVTOOLS_PORT, null while none answers
const version = async () => {
  try {
    return await (await fetch(`http://127.0.0.1:${DEVTOOLS_PORT}/json/version`)).json();
  } catch {
    return null;
  }
};

// a headless shell on DEVTOOLS_PORT with `flags` and a profile of its own (in `shell`): its DevTools ws address
async function startShell(name, flags) {
  shell = spawn(chromiumPath(), [`--remote-debugging-port=${DEVTOOLS_PORT}`, `--user-data-dir=${folder(name)}`, "--no-sandbox", ...flags, "about:blank"], { stdio: "ignore" });
  let ws;
  for (let i = 0; !(ws = (await version())?.webSocketDebuggerUrl); i++) {
    if (i > 100) throw new Error(`the headless shell did not answer on port ${DEVTOOLS_PORT}`);
    await sleep(100);
  }
  return ws;
}

// the shell in `shell` ended, and its port free for the next
async function stopShell() {
  const gone = new Promise((resolve) => shell.once("exit", resolve));
  shell.kill("SIGTERM");
  await gone;
  shell = null;
  for (let i = 0; await version(); i++) {
    if (i > 100) throw new Error(`port ${DEVTOOLS_PORT} still answers after the headless shell ended`);
    await sleep(100);
  }
}

async function overCDP() {
  const ws = await startShell("shell-profile", ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader"]);
  const out = join(folder("cdp"), "cdp.png");
  const said = answer(capture({ url: `${BASE}/a/rig/v/1?capture=1&size=320x240`, slug: "rig", n: 1, cdp: ws, shots: [{ name: "cdp", out }] }));
  const png = await pngInfo(readFileSync(out));
  if (png.width !== 320 || png.height !== 240 || png.spread <= BLANK) throw new Error(`cdp.png is ${png.width} × ${png.height}, grey spread ${png.spread.toFixed(2)}`);
  if (!(await version())) throw new Error("the headless shell no longer answers /json/version after the capture");
  const browser = await playwright().chromium.connectOverCDP(ws);
  const session = await browser.newBrowserCDPSession();
  const { browserContextIds } = await session.send("Target.getBrowserContexts");
  await browser.close();
  if (browserContextIds.length) throw new Error(`the headless shell still holds the contexts ${browserContextIds.join(", ")}`);
  ok(`over CDP: a 320 × 240 PNG on ${said.backend}, and the shell still answers /json/version with no context left over`);
  await stopShell();
}

// the browser over CDP gone during a shot (the GPU Chrome closed): exit 1 with one line on stderr, no stack trace
// from closing what is gone, and no file
async function goneDuringShot() {
  // the shell in a process group of its own, so that every process of it can be killed at once, as a browser that
  // crashes or is closed under the capture
  shell = spawn(chromiumPath(), [`--remote-debugging-port=${DEVTOOLS_PORT}`, `--user-data-dir=${folder("gone-profile")}`, "--no-sandbox", "--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "about:blank"], { stdio: "ignore", detached: true });
  let ws;
  for (let i = 0; !(ws = (await version())?.webSocketDebuggerUrl); i++) {
    if (i > 100) throw new Error(`the headless shell did not answer on port ${DEVTOOLS_PORT}`);
    await sleep(100);
  }
  const out = join(folder("gone"), "gone.png");
  const tmp = folder("tmp-gone");
  const child = spawn(process.execPath, [CAPTURE], { env: { ...process.env, SPIFFA_CHROMIUM: CHROMIUM, TMPDIR: tmp }, stdio: ["pipe", "pipe", "pipe"] });
  let stdout = "";
  let stderr = "";
  child.stdout.on("data", (d) => (stdout += d));
  child.stderr.on("data", (d) => (stderr += d));
  const ended = new Promise((resolve) => child.once("exit", resolve));
  child.stdin.end(JSON.stringify({ url: `${BASE}/a/rig/v/1?capture=1&size=320x240`, slug: "rig", n: 1, timeoutMs: 60_000, measure: 1_000_000, cdp: ws, shots: [{ name: "gone", out }] }));
  // time for the page to load and be ready (a few seconds here), then its measure of a million frames runs on
  await sleep(10_000);
  const killed = new Promise((resolve) => shell.once("exit", resolve));
  process.kill(-shell.pid, "SIGKILL");
  await killed;
  shell = null;
  const gone = Date.now();
  const status = await ended;
  const took = Date.now() - gone;
  const lines = stderr.trim().split("\n");
  if (status !== 1 || lines.length !== 1 || !lines[0].startsWith("capture: ") || stdout !== "" || took > 10_000) {
    throw new Error(`the browser gone during a shot: exit ${status} after ${took} ms, stderr ${JSON.stringify(stderr)}, stdout ${JSON.stringify(stdout)}`);
  }
  if (existsSync(out)) throw new Error("the browser gone during a shot: a picture was written");
  ok(`the browser over CDP gone during a shot: exit 1 within ${(took / 1000).toFixed(1)} s with one line, "${lines[0]}", and no file`);
}

// The GPU route draws on WebGPU, which the SwiftShader shells above do not give (they draw on WebGL2). Chrome's
// WebGPU on SwiftShader takes its place here: a shot that sets a view makes the panels anew, and the new panel must not
// be handed the page's shared WebGPU renderer that the panel before it let go of (a destroyed device: "The Device was
// lost before mapping was resolved"); and an override view (clay) captured, then captured again or followed by another
// view, must not leave the renderer drawing into its capture target (the next read finds a target never drawn).
async function onWebGPU() {
  const ws = await startShell("webgpu-profile", ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--enable-unsafe-webgpu", "--use-webgpu-adapter=swiftshader", "--enable-features=Vulkan", "--use-vulkan=swiftshader"]);
  const dir = folder("webgpu");
  const shots = [
    { name: "first", out: join(dir, "first.png") },
    { name: "front", view: { preset: "front" }, out: join(dir, "front.png") },
    { name: "clay", view: { preset: "front", o: "clay" }, out: join(dir, "clay.png") },
    { name: "clay-again", out: join(dir, "clay-again.png") },
    { name: "side", view: { preset: "side" }, out: join(dir, "side.png") },
  ];
  const said = answer(capture({ url: `${BASE}/a/rig/v/1?capture=1&size=320x240`, slug: "rig", n: 1, cdp: ws, shots }));
  if (said.backend !== "webgpu") throw new Error(`the WebGPU shell drew on ${said.backend}: ${JSON.stringify(said)}`);
  if (said.loads !== 1 || said.shots.map((s) => s.name).join(",") !== "first,front,clay,clay-again,side") throw new Error(`capture.mjs answered ${JSON.stringify(said)}`);
  const spreads = [];
  for (const s of shots) {
    const png = await pngInfo(readFileSync(s.out));
    if (png.width !== 320 || png.height !== 240 || png.spread <= BLANK) throw new Error(`${s.name}.png is ${png.width} × ${png.height}, grey spread ${png.spread.toFixed(2)}`);
    spreads.push(png.spread.toFixed(1));
  }
  const share = differing(await pixels(shots[1].out), await pixels(shots[2].out));
  if (share < 0.01) throw new Error(`on WebGPU the clay shot differs from the material one in ${(share * 100).toFixed(3)} % of its pixels`);
  ok(`on WebGPU (over CDP): five shots in one page load, three of them after setView and clay twice, each a 320 × 240 PNG (grey spreads ${spreads.join(", ")}); clay differs from material in ${(share * 100).toFixed(1)} %`);

  // a draw the GPU refuses is a frame that failed: no picture, no time, and one line naming it
  const refused = /^capture: rig v1 is not ready: model-failed: Couldn't draw this view \(The GPU refused a draw \(validation error\): [^\n]*[Vv]ertex buffer[^\n]*\)$/;
  for (const measure of [undefined, 30]) {
    const out = join(folder(`gpu-error-${measure ?? "shot"}`), "refused.png");
    const r = capture({ url: `${BASE}/a/rig/v/1?capture=1&size=320x240&profile=${GPU_ERROR}`, slug: "rig", n: 1, cdp: ws, ...(measure && { measure }), shots: [{ name: "refused", out }] });
    if (r.status !== 1 || !refused.test(r.stderr) || r.stdout !== "" || existsSync(out)) {
      throw new Error(`a look whose mesh the GPU refuses${measure ? ", measured" : ""}: exit ${r.status}, stderr ${JSON.stringify(r.stderr)}, stdout ${JSON.stringify(r.stdout)}, file ${existsSync(out)}`);
    }
    if (measure) ok(`on WebGPU, a look whose mesh the GPU refuses: exit 1 with "${r.stderr.slice(0, 140)}…", no file, and --measure gives no time`);
  }
  await stopShell();
}

// ---- shot.mjs

async function shotStill() {
  const out = join(folder("shot"), "thumb.png");
  const r = node(SHOT, [`${BASE}/a/box/v/1?capture=1&size=256x256&role=model&profile=three`, out, "60000"]);
  if (r.status !== 0 || !/^\{"tool":"node [^"]*playwright-core [^"]*"\}\n$/.test(r.stdout)) throw new Error(`shot.mjs: exit ${r.status}, ${r.stdout}${r.stderr}`);
  const png = await pngInfo(readFileSync(out));
  if (png.width !== 256 || png.height !== 256 || png.spread <= BLANK) throw new Error(`shot.mjs's picture is ${png.width} × ${png.height}, grey spread ${png.spread.toFixed(2)}`);
  nothingLeft(r);
  ok(`shot.mjs still writes its 256 × 256 PNG (grey spread ${png.spread.toFixed(1)}) and its tool line, and leaves no browser or profile folder`);
}

// ---- The server: models and a look with no build

try {
  server = await startServer("capture-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  const dir = fixtures();
  seedModel(server, "rig", { model: join(dir, "rig.glb") });
  seedModel(server, "box", { model: join(dir, "box.glb") });
  seedModel(server, "bad", { model: join(dir, "corrupt.glb") });
  const look = join(server.files, "unbuilt-folder");
  run("go", ["run", "./internal/derive/derivetest/fakeprofile", look], { cwd: SPIFFA });
  addProfile(server, "unbuilt", { form: "folder", path: look, build: ["node", "build.mjs", "--copy", "{copy}"], args: { copy: "main" }, out: "out", entry: "entry.js", title: "Unbuilt" });
  // a look whose stage holds a mesh the GPU refuses, recorded by the owner
  const refusing = join(server.files, "gpu-error-profile");
  mkdirSync(refusing);
  copyFileSync(await buildProfile("gpu-error"), join(refusing, "index.js"));
  addProfile(server, "gpu-error", { form: "file", path: join(refusing, "index.js"), entry: "index.js", title: "GPU error" });
  owner("profile", "record", "gpu-error", "--dir", refusing, "--entry", "index.js", "--source", JSON.stringify({ note: "gpu-error" }), "--owner");
  const [recorded] = await server.owner("GET", "/api/profiles/gpu-error/builds?limit=1");
  GPU_ERROR = `gpu-error:${recorded.build}`;

  await oneShot();
  await twoShots();
  await readouts();
  await failed();
  await lateAfterReady();
  await silentServers();
  await overCDP();
  await goneDuringShot();
  await onWebGPU();
  await shotStill();
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  shell?.kill("SIGTERM");
  await server?.stop(process.exitCode === 1);
  if (process.exitCode === 1) console.log(`# the run's files are kept: ${scratch}`);
  else rmSync(scratch, { recursive: true, force: true });
}
