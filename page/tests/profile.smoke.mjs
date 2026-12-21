// The profile smoke: Spiffa's own checks of its renderer, the panel, the profile fixtures and `spiffa profile check`, on
// the check page (derive/profile-check.html with the page build's /dist/profile-check.js) that the command opens.
// Headless Chromium draws WebGL2 on SwiftShader.
//
//   node page/tests/profile.smoke.mjs                       (in the checkout) its defaults on box.glb, parts-v1.glb,
//                                                           names.glb, skinned.glb and a KTX2 GLB, each fixture of
//                                                           tests/profiles/, a lost device, a look that draws nothing,
//                                                           looks whose frame cannot be graded, a look whose grain
//                                                           changes with three's time, one with fresh grain on every
//                                                           picture (judged above its noise floor, alone, and too
//                                                           loud to see through), the kit (override views, layers,
//                                                           hits, hits on a skinned hero posed by a clip, sections and
//                                                           caps), rig.glb's clips, morphs and rest pose, a look's
//                                                           poseModel under its rules, and hits and locate on its posed
//                                                           surface, the unlit override view, the figure and concept
//                                                           picture layers (refused by the pixels-only form), frame
//                                                           cost, no sun on Spiffa's defaults, stands refused with their
//                                                           words and made again on a settings change, the probes as a
//                                                           panel runs them (orthographic first, a canvas with no size
//                                                           yet, a capture hook after a failed frame probe, a clipping
//                                                           probe that cannot tell), profiles that fail to start,
//                                                           pickLod asked about the version's model file whichever
//                                                           file is drawn, Spiffa's shared renderer on WebGPU
//                                                           (SwiftShader's), a module Worker a profile starts from its
//                                                           build's own files (the build added on the test Spiffa), the
//                                                           viewer page giving a look every file of the version by
//                                                           role; then the conformance checks (derive/profile-check.mjs
//                                                           checkProfile, the one implementation `spiffa profile check`
//                                                           runs) of a module with pickLod and of Spiffa's defaults, and
//                                                           on rig.glb of the fake profile (a stand, the sun, models
//                                                           side by side, hits under two settings, poses by two paths)
//                                                           and of Spiffa's defaults (8 models, the rest pose); and `spiffa
//                                                           profile check` itself on the test Spiffa: the fake look
//                                                           recorded there and three pass, a look that draws nothing
//                                                           fails with its words and exit 1, and nothing is written
//
// It starts a test Spiffa of its own (harness.mjs startServer, ports 7763-7765). The fixtures are served on that Spiffa's
// own origin through Playwright routes under /__harness/, so a module and its chunks import same-origin (Spiffa sends no
// CORS headers). SPIFFA_TEST_KTX2_GLB and SPIFFA_TEST_SKINNED_GLB name the KTX2 GLB and the skinned figure Spiffa's own
// checks read (by default tests/fixtures/ktx2-box.glb and the fixtures' rig.glb).
// Hold its lock: flock ~/.cache/spiffa-test/locks/profile.smoke.lock node page/tests/profile.smoke.mjs
import { execFileSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { basename, extname, join } from "node:path";
import { build } from "esbuild";
import { checkProfile, openCheckPage } from "../../derive/profile-check.mjs";
import { addProfile, SPIFFA, OUT, buildProfile, fixtures, glb, launch, launchWebGPU, notOk, ok, run, seedModel, sleep, startServer } from "./harness.mjs";

const PORTS = { port: 7763, tunnelPort: 7764, metrics: 7765 };
const PAGE = join(SPIFFA, "page");
const TESTS = join(PAGE, "tests");
const KTX2_GLB = process.env.SPIFFA_TEST_KTX2_GLB ?? join(TESTS, "fixtures", "ktx2-box.glb");
// a skinned figure with clips, for hits on a posed surface: the fixtures' rig.glb unless SPIFFA_TEST_SKINNED_GLB names one
const SKINNED_GLB = process.env.SPIFFA_TEST_SKINNED_GLB;
// the pose its hits are checked in: at 1 s of wave the rig's right upper arm is lifted out to its side, where nothing
// is at rest
const POSE = { clip: process.env.SPIFFA_TEST_SKINNED_CLIP ?? "wave", time: Number(process.env.SPIFFA_TEST_SKINNED_TIME ?? 1) };
// a picture whose grey levels spread less than this is blank
const BLANK = 4;
const MULTIPLE_THREES = "Multiple instances of Three.js";
// the words a check expects (src/render/detect.js WORDS)
const NOT_GRADED = "Captures from this look are not graded: Spiffa uses the plain render";
const CANNOT_DRAW = "This look could not draw Spiffa's model";
const ON_CLAY = "This look ignores clipping: the section shows clay";
// the profile popover's section rows (render/detect.js describe)
const SECTIONS_ON_CLAY = "Sections: drawn on clay";
const SECTIONS_UNCHECKED = "Sections: in the look (not checked: the look's picture changes on its own)";
// the profile popover's line in a browser that lets Spiffa read no canvas of the look (the headless shell's WebGPU)
const CANVAS_UNREAD = "This browser does not let Spiffa read the look's canvas: captures use the plain render";
const NOISY = "This look changes too much from picture to picture for Spiffa to check it: Spiffa keeps the look";
const PICTURES = "This look hands back finished pictures: switch to Three.js";
const THREE_NO_STAND = "Spiffa's Three.js draws no stand: choose a look that draws one";
// the fake profile as its build leaves it (selfTest serves it), and the pixels-only fixture
const FAKE = "/__harness/profiles/fake/index.js";
const PIXELS = "/__harness/profiles/pixels/index.js";
// a section through box.glb's middle that cuts away its right half (x < 0: the left of the first view's picture)
const CUT = [[1, 0, 0, 0]];
// kit.js CAP, the caps' flat colour, as sRGB bytes
const CAP = [0xe0, 0x38, 0x9f];
const sharp = createRequire(import.meta.url)(join(SPIFFA, "derive", "node_modules", "sharp"));

// ---- The fixtures the page imports

const MIME = { ".js": "text/javascript", ".mjs": "text/javascript", ".html": "text/html", ".json": "application/json", ".wasm": "application/wasm", ".ktx2": "image/ktx2", ".png": "image/png" };

async function bundle(entry) {
  const out = await build({ entryPoints: [entry], bundle: true, format: "esm", write: false, logLevel: "warning", outdir: "/" });
  return Buffer.from(out.outputFiles[0].contents);
}

// What /__harness/ serves, by path: the fixtures, each bundled with its own copy of three. Each value is a function
// answering the bytes or a promise of them.
const served = new Map();

// ---- Pictures

async function pngInfo(png) {
  const { width, height } = await sharp(png).metadata();
  const { data } = await sharp(png).greyscale().raw().toBuffer({ resolveWithObject: true });
  let sum = 0;
  let squares = 0;
  for (const v of data) {
    sum += v;
    squares += v * v;
  }
  const mean = sum / data.length;
  return { width, height, spread: Math.sqrt(squares / data.length - mean * mean) };
}

// a PNG's RGBA pixels, top row first
async function rgba(png) {
  const { data, info } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  return { data, width: info.width, height: info.height };
}

// whether anything is drawn (alpha above 0) within `reach` pixels of (x, y)
function drawnNear({ data, width, height }, x, y, reach = 2) {
  for (let dy = -reach; dy <= reach; dy++) {
    for (let dx = -reach; dx <= reach; dx++) {
      const [px, py] = [Math.round(x) + dx, Math.round(y) + dy];
      if (px >= 0 && py >= 0 && px < width && py < height && data[(py * width + px) * 4 + 3] > 0) return true;
    }
  }
  return false;
}

// a picture that must show something, kept in OUT as profile-<what>.png to be looked at
async function notBlank(png, what) {
  mkdirSync(OUT, { recursive: true });
  writeFileSync(join(OUT, `profile-${what.replace(/[^\w.-]+/g, "-")}.png`), png);
  const info = await pngInfo(png);
  if (!(info.spread > BLANK)) throw new Error(`${what}: the picture is blank (grey levels spread ${info.spread.toFixed(2)})`);
  return info;
}

// ---- A Spiffa to run against, and blobs on it

let server;
let browser;
let base;

const uploaded = new Map();

async function upload(path) {
  if (!uploaded.has(path)) {
    if (statSync(path).size > 50 << 20) throw new Error(`${path} is over 50 MB, Spiffa's limit for an upload`);
    const res = await fetch(`${base}/api/blobs?name=${encodeURIComponent(basename(path))}`, { method: "POST", headers: { "X-Spiffa": "1" }, body: readFileSync(path) });
    if (!res.ok) throw new Error(`uploading ${path}: ${res.status} ${await res.text()}`);
    const { hash } = await res.json();
    uploaded.set(path, `/api/blobs/${hash}?name=${encodeURIComponent(basename(path))}`);
  }
  return uploaded.get(path);
}

// the stats tool's node paths of a GLB, which ModelInfo must repeat
function statsNodes(path) {
  const dir = mkdtempSync(join(tmpdir(), "spiffa-stats-"));
  try {
    run(process.execPath, [join(SPIFFA, "derive", "stats.mjs"), path, join(dir, "stats.json")]);
    return JSON.parse(readFileSync(join(dir, "stats.json"), "utf8")).meshes.map((m) => m.node);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

// ---- Every file of the version reaches the look (render-profiles.md, prepareModel's ctx.files)

// A model published with a far file, a flow map and one mesh's flow map, opened in the viewer page in the fake
// profile's recorded build: its prepareModel is given every file of the version by role, As in the game off and on.
async function lookFiles() {
  const cli = (...params) => run(server.bin, params, { cwd: server.home, env: server.env });
  const folder = join(server.files, "fake-profile");
  mkdirSync(folder);
  copyFileSync(await buildProfile("fake"), join(folder, "index.js"));
  addProfile(server, "fake", { form: "file", path: join(folder, "index.js"), entry: "index.js", title: "Fake look" });
  cli("profile", "record", "fake", "--dir", folder, "--entry", "index.js", "--source", '{"note":"the fake profile"}', "--owner");
  const [{ build: recorded }] = await (await fetch(`${base}/api/profiles/fake/builds?limit=1`)).json();
  const maps = join(server.home, "flow-maps");
  mkdirSync(maps);
  const flowMap = (name, red) => {
    const path = join(maps, name);
    return sharp({ create: { width: 4, height: 4, channels: 4, background: { r: red, g: 128, b: 128, alpha: 1 } } })
      .png()
      .toFile(path)
      .then(() => path);
  };
  const dir = fixtures();
  const { slug, n } = seedModel(server, "look-files", {
    model: join(dir, "parts-v1.glb"),
    "lod:far": join(dir, "box.glb"),
    flow: await flowMap("flow.png", 200),
    "flow:box": await flowMap("flow-box.png", 60),
  });
  const version = await (await fetch(`${base}/api/assets/${slug}/-/versions/${n}`)).json();
  const roles = version.files.map((f) => f.role).sort();
  const p = await browser.newPage({ viewport: { width: 1300, height: 1000 } });
  const problems = [];
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && !m.text().includes(MULTIPLE_THREES) && problems.push(m.text()));
  for (const [what, query] of [
    ["As in the game off", ""],
    ["As in the game on", "&lod=game"],
  ]) {
    await p.goto(`${base}/a/${slug}/v/${n}?profile=fake:${recorded}${query}`);
    const tab = p.getByRole("tab", { name: /^Review/ });
    await tab.waitFor();
    if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
    await p.waitForFunction(() => window.spiffaViewer);
    await p.evaluate(() => window.spiffaViewer.ready());
    const files = await p.evaluate(() => globalThis.__fakeFiles ?? null);
    const given = Object.keys(files ?? {}).sort();
    const wrong = version.files.filter((f) => !files?.[f.role]?.includes(f.hash));
    if (JSON.stringify(given) !== JSON.stringify(roles) || wrong.length) {
      throw new Error(`${what}: prepareModel was given ${JSON.stringify(files)}, not the version's ${roles.join(", ")}`);
    }
    for (const role of ["flow", "flow:box"]) {
      const res = await fetch(base + files[role]);
      if (!res.ok || res.headers.get("content-type") !== "image/png") throw new Error(`${what}: ${role} at ${files[role]} answers ${res.status} ${res.headers.get("content-type")}`);
    }
  }
  if (problems.length) throw new Error(`the viewer page in the fake look: ${problems.join(" | ")}`);
  ok(`the viewer page gives the fake look's prepareModel every file of the version by role (${roles.join(", ")}), As in the game off and on`);

  // a flow map per game size (--file-meta NAME={"models":[…]}): As in the game, the file pickLod chooses (the fake's far
  // file from 10 m) is prepared with the flow map whose meta.models names its role
  const sized = join(server.files, "look-flows");
  mkdirSync(sized);
  const sizedFiles = {
    model: join(dir, "parts-v1.glb"),
    "lod:far": join(dir, "box.glb"),
    near: await flowMap("flow-near.png", 30),
    far: await flowMap("flow-far.png", 230),
  };
  for (const path of Object.values(sizedFiles)) copyFileSync(path, join(sized, basename(path)));
  const at = (name) => join(sized, basename(sizedFiles[name]));
  const said = cli(
    ...["publish", "look-flows", "--kind", "model", "--name", "look-flows", "--as", "claude-code"],
    ...["--file", `model=${at("model")}`, "--file", `lod:far=${at("lod:far")}`, "--file", `flow=${at("near")}`, "--file", `flow=${at("far")}`],
    ...["--file-meta", 'flow-near.png={"models":["model"]}', "--file-meta", 'flow-far.png={"models":["lod:far"]}'],
  );
  const sizedN = Number(said.match(/^Published \S+ v(\d+)/m)?.[1]);
  const sizedVersion = await (await fetch(`${base}/api/assets/look-flows/-/versions/${sizedN}`)).json();
  const hashOf = (name) => sizedVersion.files.find((f) => f.name === name)?.hash;
  for (const [distance, drawn, flow] of [
    [3, "model", "flow-near.png"],
    [30, "lod:far", "flow-far.png"],
  ]) {
    await p.goto(`${base}/a/look-flows/v/${sizedN}?profile=fake:${recorded}&lod=game&d=${distance}`);
    const tab = p.getByRole("tab", { name: /^Review/ });
    await tab.waitFor();
    if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
    await p.waitForFunction(() => window.spiffaViewer);
    await p.evaluate(() => window.spiffaViewer.ready());
    const files = await p.evaluate(() => globalThis.__fakeFiles ?? null);
    if (!hashOf(flow) || !files?.flow?.includes(hashOf(flow))) {
      throw new Error(`As in the game at ${distance} m (${drawn} drawn): prepareModel's flow is ${files?.flow}, not ${flow} (${hashOf(flow)})`);
    }
  }
  if (problems.length) throw new Error(`the viewer page in the fake look, a flow map per game size: ${problems.join(" | ")}`);
  ok("As in the game, the file pickLod chooses is prepared with the flow map whose meta.models names it: the model's at 3 m, the far file's at 30 m");
  await p.close();
}

// ---- Pages: each a fresh check page on Spiffa's origin (profile-check.mjs openCheckPage, watching the console and every
// request), with the fixtures under /__harness/

const harnessRoutes = (page) =>
  page.route(`${base}/__harness/**`, async (route) => {
    const path = decodeURIComponent(new URL(route.request().url()).pathname.slice("/__harness/".length));
    let body;
    try {
      body = await served.get(path)?.();
    } catch (e) {
      page.problems.push(`/__harness/${path}: ${e.message}`);
      return route.fulfill({ status: 500, body: "" });
    }
    if (!body) return route.fulfill({ status: 404, body: "" });
    await route.fulfill({ status: 200, contentType: MIME[extname(path)] ?? "application/octet-stream", body });
  });

const freshPage = (on = browser) => openCheckPage(on, base, { route: harnessRoutes });

function clean(page, what) {
  if (page.problems.length) throw new Error(`${what}: ${page.problems.join(" | ")}`);
}

const open = (page, options) => page.evaluate((o) => window.harness.open(o), options);
const setModels = (page, on, items) => page.evaluate(([o, i]) => window.harness.panels[o].setModels(i), [on, items]);
const capture = async (page, on, size) => {
  const shot = await page.evaluate(([o, s]) => window.harness.capture(o, s), [on, size]);
  return { ...shot, png: Buffer.from(shot.png, "base64") };
};
const panelCall = (page, on, method, ...params) => page.evaluate(([o, m, p]) => window.harness.panels[o][m](...p), [on, method, params]);

// ---- A module Worker from a build's own files

// The worker fixture added on the test Spiffa as a prebuilt folder (index.js as its build leaves it, worker.js and
// word.js beside it), so Spiffa serves its files as a build's (files.ServeBuildFile), and opened in a panel: the
// Worker its factory starts from worker.js runs, and imports word.js beside it.
async function workerFromBuild() {
  const dir = join(server.files, "worker-profile");
  mkdirSync(dir, { recursive: true });
  copyFileSync(await buildProfile("worker"), join(dir, "index.js"));
  for (const name of ["worker.js", "word.js"]) copyFileSync(join(TESTS, "profiles", "worker", name), join(dir, name));
  addProfile(server, "worker", { form: "folder", path: dir, entry: "index.js" });
  const { current } = (await (await fetch(`${base}/api/profiles`)).json()).find((p) => p.id === "worker");
  const workerUrl = new URL("worker.js", base + current.entryUrl);
  const policy = (await fetch(workerUrl)).headers.get("content-security-policy");
  const p = await freshPage();
  await open(p, { entryUrl: current.entryUrl });
  const said = await p.evaluate(() => Promise.race([globalThis.__workerSaid, new Promise((resolve) => setTimeout(() => resolve("no word in a minute"), 60_000))]));
  if (said !== "the worker ran") throw new Error(`a Worker from the build's worker.js (${workerUrl.pathname}, Content-Security-Policy: ${policy ?? "none"}): ${said}`);
  ok(`a module Worker the profile starts from its build's own worker.js runs in the headless shell and imports word.js beside it (the build's scripts are served with Content-Security-Policy: ${policy ?? "none"})`);
  clean(p, "a Worker from the build's files");
  await p.close();
}

// ---- Conformance runs: the checks `spiffa profile check` makes (profile-check.mjs checkProfile), on a fixture module
// (null: Spiffa's defaults) with run's model and cases; each check a line, and a failed one fails the smoke

async function conformance(entryUrl, run = {}) {
  console.log(`# conformance: ${entryUrl ?? "Spiffa's defaults"}${run.model ? ` on ${basename(run.model)}` : ""}`);
  const { checks } = await checkProfile({ browser, base, look: { entryUrl }, run, route: harnessRoutes });
  const failed = checks.filter((c) => c.status === "fail");
  for (const c of checks) if (c.status !== "fail") ok(`${c.name}${c.status === "skip" ? " (skipped)" : ""}: ${c.words}`);
  if (failed.length) throw new Error(failed.map((c) => `${c.name}: ${c.words}`).join(" | "));
}

// ---- `spiffa profile check` on the test Spiffa: the fake look recorded there (lookFiles) and Spiffa's own Three.js pass, a
// look that draws nothing fails with its words and exit 1; the profiles, their builds and the assets are as they were

async function profileCheckCommand() {
  const said = (...params) => {
    try {
      return { status: 0, out: execFileSync(server.bin, params, { cwd: server.home, env: server.env, stdio: "pipe" }).toString() };
    } catch (e) {
      return { status: e.status, out: `${e.stdout ?? ""}${e.stderr ?? ""}` };
    }
  };
  const blind = join(server.files, "blind-profile");
  mkdirSync(blind);
  writeFileSync(join(blind, "index.js"), await served.get("profiles/blind/index.js")());
  addProfile(server, "blind", { form: "file", path: join(blind, "index.js"), entry: "index.js", title: "Blind look" });
  const state = async () =>
    JSON.stringify(
      await Promise.all(["/api/profiles", "/api/profiles/fake/builds", "/api/profiles/blind/builds", "/api/assets"].map(async (path) => (await fetch(base + path)).json())),
    );
  const before = await state();
  for (const look of ["fake", "three"]) {
    const { status, out } = said("profile", "check", look);
    const lines = out.split("\n").filter((line) => /^  (pass|fail|skip)  /.test(line));
    if (status !== 0 || lines.some((line) => line.startsWith("  fail")) || !lines.some((line) => line.startsWith("  pass  capture:"))) {
      throw new Error(`spiffa profile check ${look}: exit ${status}\n${out}`);
    }
    ok(`spiffa profile check ${look}: exit 0, ${lines.length} checks (${lines.filter((l) => l.startsWith("  pass")).length} passed)`);
  }
  const { status, out } = said("profile", "check", "blind");
  if (status !== 1 || !/^  fail  draws: Spiffa draws in its own Three\.js in the look's place: This look could not draw Spiffa's model$/m.test(out)) {
    throw new Error(`spiffa profile check blind: exit ${status}\n${out}`);
  }
  ok(`spiffa profile check blind: exit 1, "fail  draws: … This look could not draw Spiffa's model"`);
  const json = said("profile", "check", "fake", "--json");
  const answer = JSON.parse(json.out);
  if (json.status !== 0 || answer.ok !== true || answer.profile !== "fake" || !answer.checks?.length) throw new Error(`spiffa profile check fake --json: exit ${json.status}\n${json.out}`);
  ok(`spiffa profile check fake --json: ok, ${answer.checks.length} checks, build ${answer.build.slice(0, 12)}`);
  if ((await state()) !== before) throw new Error("spiffa profile check changed the profiles, their builds or the assets");
  ok("spiffa profile check changed nothing on the Spiffa: the profiles, their builds and the assets are as they were");
}

// ---- The kit (src/render/kit.js): override views on Spiffa's own renderer (B), layers in the look's one
// render call (C), readback (D), and the renderer state it puts back

async function kit(urls, fixturePanel) {
  const size = { width: 640, height: 480 };

  // override views on Spiffa's defaults: normals changes the centre pixel, none gives the first capture back byte for
  // byte, and clay, matcap and the UV checker each change it
  {
    const p = await freshPage();
    await open(p, { clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const first = await capture(p, "a", size);
    const shots = {};
    for (const kind of ["normals", "clay", "matcap", "uv-checker"]) {
      await panelCall(p, "a", "setOverride", kind);
      shots[kind] = (await capture(p, "a", size)).png;
      await notBlank(shots[kind], `override ${kind}`);
    }
    await panelCall(p, "a", "setOverride", "none");
    const back = await capture(p, "a", size);
    const centre = async (png) => {
      const { data, width } = await rgba(png);
      return [...data.subarray((240 * width + 320) * 4, (240 * width + 320) * 4 + 4)].join(",");
    };
    if ((await centre(first.png)) === (await centre(shots.normals))) throw new Error(`normals: the centre pixel stays ${await centre(first.png)}`);
    if (!back.png.equals(first.png)) throw new Error("setOverride('none'): the capture is not the first one");
    for (const kind of ["clay", "matcap", "uv-checker"]) if (shots[kind].equals(first.png)) throw new Error(`${kind}: the capture did not change`);
    ok("override views on Spiffa's defaults: normals changes the centre pixel; clay, matcap and the UV checker change the capture; none gives the first capture back byte for byte");
    clean(p, "override views");
    await p.close();
  }

  // an override view Spiffa cannot make (its canvas gets no graphics context, as when the browser has none to spare)
  // fails its call and leaves the panel in its look, capturing it as before; once one can be made it shows
  {
    const p = await freshPage();
    await open(p, { entryUrl: FAKE, clock: 0 });
    await setModels(p, "a", [{ id: "parts", url: urls["parts-v1"] }]);
    const look = await capture(p, "a", size);
    const refused = await p.evaluate(async () => {
      const getContext = HTMLCanvasElement.prototype.getContext;
      HTMLCanvasElement.prototype.getContext = function (kind, ...rest) {
        if (this.hidden && kind !== "2d") throw new Error("The browser has no graphics context to spare");
        return getContext.call(this, kind, ...rest);
      };
      try {
        await window.harness.panels.a.setOverride("normals");
        return null;
      } catch (e) {
        return e.message;
      } finally {
        HTMLCanvasElement.prototype.getContext = getContext;
      }
    });
    const { override } = await panelCall(p, "a", "diagnostics");
    const kept = await capture(p, "a", size).catch((e) => ({ error: e.message }));
    if (refused !== "The browser has no graphics context to spare" || override !== "none" || !kept.png?.equals(look.png)) {
      throw new Error(`an override view that cannot be made: ${JSON.stringify({ refused, override, kept: kept.error ?? "a capture" })}`);
    }
    await panelCall(p, "a", "setOverride", "normals");
    const normals = await capture(p, "a", size);
    await notBlank(normals.png, "normals after a refused one");
    if (normals.png.equals(look.png) || (await panelCall(p, "a", "diagnostics")).override !== "normals") throw new Error("normals after a refused one does not show");
    ok("an override view whose canvas gets no graphics context fails setOverride and leaves the panel in its look (override none, the look's capture byte for byte); normals then shows once it can be made");
    clean(p, "an override view that cannot be made");
    await p.close();
  }

  // a redraw no caller asked for (the panel's canvas resized) that fails says so in diagnostics().redrawError, until one
  // draws again
  {
    const p = await freshPage();
    await open(p, { clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    await panelCall(p, "a", "settle");
    const resize = (width, broken) =>
      p.evaluate(
        ([w, b]) => {
          window.__failDraws = b;
          if (!window.__drawsBreakable) {
            window.__drawsBreakable = true;
            for (const name of ["drawElements", "drawArrays", "drawElementsInstanced", "drawArraysInstanced"]) {
              const draw = WebGL2RenderingContext.prototype[name];
              WebGL2RenderingContext.prototype[name] = function (...args) {
                if (window.__failDraws) throw new Error("The draw call failed");
                return draw.apply(this, args);
              };
            }
          }
          document.getElementById("a").style.width = `${w}px`;
        },
        [width, broken],
      );
    const redrawError = async (wanted) => {
      for (const end = Date.now() + 5000; Date.now() < end; await sleep(100)) {
        const { redrawError: now } = await panelCall(p, "a", "diagnostics");
        if (now === wanted) return now;
      }
      return (await panelCall(p, "a", "diagnostics")).redrawError;
    };
    const before = (await panelCall(p, "a", "diagnostics")).redrawError;
    await resize(600, true);
    const failed = await redrawError("The draw call failed");
    await resize(640, false);
    const again = await redrawError(null);
    if (before !== null || failed !== "The draw call failed" || again !== null) throw new Error(`a resize's redraw: ${JSON.stringify({ before, failed, again })}`);
    ok('a redraw after a resize that fails says so in diagnostics().redrawError ("The draw call failed"), and null once one draws again');
    await p.close();
  }

  // the wireframe follows the pose: after the morph flares the skinned box's top, wires reach its corners, on Spiffa's
  // defaults and on the fake profile's rehomed model (Spiffa's original graph posed from it)
  for (const [entryUrl, what] of [
    [undefined, "Spiffa's defaults"],
    [FAKE, "the fake profile"],
  ]) {
    const p = await freshPage();
    await open(p, { entryUrl, clock: 0 });
    await setModels(p, "a", [{ id: "skinned", url: urls.skinned }]);
    await panelCall(p, "a", "setOverride", "wireframe");
    const restPng = (await capture(p, "a", size)).png;
    await panelCall(p, "a", "setPose", { morphs: { flare: 1 } });
    const posedPng = (await capture(p, "a", size)).png;
    await notBlank(restPng, `wireframe at rest, ${what}`);
    await notBlank(posedPng, `wireframe posed, ${what}`);
    const [rest, posed] = [await rgba(restPng), await rgba(posedPng)];
    // the flared top's corners; the leftmost and rightmost lie beyond the box at rest
    const corners = await panelCall(p, "a", "project", [
      [0.4, 1, 0.4],
      [-0.4, 1, 0.4],
      [0.4, 1, -0.4],
      [-0.4, 1, -0.4],
    ]);
    const outer = [...corners].sort((a, b) => a.x - b.x).filter((_, i) => i === 0 || i === 3);
    if (!corners.every((c) => c.visible && drawnNear(posed, c.x, c.y)) || outer.some((c) => drawnNear(rest, c.x, c.y))) {
      throw new Error(`${what}, wireframe on skinned.glb: corners ${JSON.stringify(corners)}`);
    }
    ok(`${what}: the wireframe on skinned.glb follows setPose with the morph at 1 (wires at the flared corners, none there at rest)`);
    clean(p, `wireframe, ${what}`);
    await p.close();
  }

  // vertex colours: a mesh without COLOR_0 is listed, one with it is not
  {
    const p = await freshPage();
    await open(p, { clock: 0 });
    await panelCall(p, "a", "setOverride", "vertex-colors");
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const box = (await panelCall(p, "a", "diagnostics")).notices;
    await setModels(p, "a", [{ id: "parts", url: urls["parts-v1"] }]);
    const parts = (await panelCall(p, "a", "diagnostics")).notices;
    const listed = (notices, node) => notices.some((n) => n.kind === "no-vertex-colors" && n.node === node);
    if (!listed(box, "box") || listed(parts, "figure/body") || !listed(parts, "figure/head")) throw new Error(`vertex colours: ${JSON.stringify({ box, parts })}`);
    await notBlank((await capture(p, "a", size)).png, "override vertex-colors");
    ok("vertex colours: box.glb lists no-vertex-colors for box; parts-v1.glb lists it for head, not for body");
    clean(p, "vertex colours");
    await p.close();
  }

  // the fake profile: the override fills the panel on Spiffa's canvas in its place, and a setting the look takes does not
  // reach it
  {
    const { page: p } = await fixturePanel("fake");
    const look = await capture(p, "a", size);
    await panelCall(p, "a", "setOverride", "normals");
    const normals = await capture(p, "a", size);
    const shown = await p.evaluate(() => ({ hidden: document.getElementById("a").hidden, over: document.querySelector("#a + canvas")?.hidden === false }));
    const over = await pngInfo(await p.locator("#a + canvas").screenshot());
    await panelCall(p, "a", "setSettings", { tint: "red" });
    const red = await capture(p, "a", size);
    await panelCall(p, "a", "setOverride", "none");
    const tinted = await capture(p, "a", size);
    if (!shown.hidden || !shown.over || !(over.spread > BLANK)) throw new Error(`the fake profile, normals: ${JSON.stringify({ shown, spread: over.spread })}`);
    if (!red.png.equals(normals.png)) throw new Error("the fake profile: setSettings({tint: 'red'}) changed the normals capture");
    if (tinted.png.equals(look.png)) throw new Error("the fake profile: the tint did not reach the look");
    ok("the fake profile: normals draws on Spiffa's canvas in the panel's place, and setSettings({tint: 'red'}) leaves its capture as it was (the look takes the tint)");
    clean(p, "the fake profile, normals");
    await p.close();
  }

  // the fake's renderer draws its canvas once a frame and never clears it, with layers on too; while an override fills
  // the panel it is not drawn with at all. Its look is three's pass() as it comes, which draws its scene once per frame
  // of the renderer's animation loop: three frames in a row and a capture right after them (one task) each draw it
  // anew, and the probes, with and without the models, pass
  {
    const { page: p, diagnostics: d } = await fixturePanel("fake");
    if (d.drawsIn !== "profile" || d.probes?.draw.ok !== true || d.probes?.frame.ok !== true) throw new Error(`the fake profile's probes: ${JSON.stringify(d)}`);
    await p.evaluate(async (url) => {
      const { THREE } = await import(url);
      const prototype = THREE.WebGPURenderer.prototype;
      const { render, clear } = prototype;
      const onCanvas = (renderer) => renderer.getRenderTarget() === null && renderer.getOutputRenderTarget() === null;
      // the panel's scene, which the look's pass draws (the pipeline's own draws are of its quad)
      const looksScene = (scene) => !!scene?.isScene && scene.children.some((child) => child.name === "spiffa-models");
      window.spied = { render: 0, clear: 0, scene: 0 };
      prototype.render = function (...args) {
        if (onCanvas(this)) window.spied.render++;
        if (looksScene(args[0])) window.spied.scene++;
        return render.apply(this, args);
      };
      prototype.clear = function (...args) {
        if (onCanvas(this)) window.spied.clear++;
        return clear.apply(this, args);
      };
    }, FAKE);
    const frames = () =>
      p.evaluate(async (size) => {
        Object.assign(window.spied, { render: 0, clear: 0, scene: 0 });
        for (let i = 0; i < 3; i++) await window.harness.panels.a.render();
        const drawn = { ...window.spied };
        await window.harness.panels.a.capture(size);
        return { ...drawn, captured: window.spied.scene - drawn.scene };
      }, size);
    const plain = await frames();
    const bare = await capture(p, "a", size);
    await panelCall(p, "a", "setGhost", { id: "ghost", url: urls["parts-v2"] });
    await panelCall(p, "a", "setWireOver", true);
    const layered = await frames();
    const withLayers = await capture(p, "a", size);
    await panelCall(p, "a", "setOverride", "clay");
    const overridden = await frames();
    const counts = { plain, layered, overridden };
    const drawing = { render: 3, clear: 0, scene: 3, captured: 1 };
    if (JSON.stringify(counts) !== JSON.stringify({ plain: drawing, layered: drawing, overridden: { render: 0, clear: 0, scene: 0, captured: 0 } })) {
      throw new Error(`the fake's renderer over 3 frames and a capture: ${JSON.stringify(counts)}`);
    }
    await notBlank(bare.png, "the fake profile");
    await notBlank(withLayers.png, "the fake profile with a ghost and the wireframe over the look");
    if (withLayers.png.equals(bare.png)) throw new Error("the ghost and the wireframe over the look do not show in its capture");
    ok(
      "the fake profile: one render call on its canvas a frame and no clear(), the ghost and the wireframe over the look in that one call; none while an override fills the panel; its pass() (once per animation frame) draws its scene anew in each of three frames in a row and in a capture right after them, and its draw and frame probes pass",
    );
    clean(p, "the fake's render calls");
    await p.close();
  }

  // withState's fields of the fake's renderer and scene read the same after the probes, an override, a ghost layer, a
  // capture and a section with caps as before them
  {
    const p = await freshPage();
    await open(p, { entryUrl: FAKE, clock: 0 });
    const state = async () => JSON.stringify((await panelCall(p, "a", "diagnostics")).state);
    const before = await state();
    const after = {};
    await setModels(p, "a", [{ id: "parts", url: urls["parts-v1"] }]);
    after.probes = await state();
    await panelCall(p, "a", "setOverride", "matcap");
    await panelCall(p, "a", "setOverride", "none");
    after.override = await state();
    await panelCall(p, "a", "setGhost", { id: "ghost", url: urls["parts-v2"] });
    after.ghost = await state();
    await capture(p, "a", size);
    after.capture = await state();
    await p.evaluate(async () => {
      const picture = await createImageBitmap(new ImageData(new Uint8ClampedArray(2 * 4 * 4).fill(255), 2, 4));
      await window.harness.panels.a.setFigure({ at: [1, 0, 0] });
      await window.harness.panels.a.setConcept({ image: picture, box: [0, 0, 2, 4], side: "front", bounds: { min: [-0.5, 0, -0.5], max: [0.5, 1.7, 0.5] }, opacity: 0.5 });
    });
    await capture(p, "a", size);
    await panelCall(p, "a", "setFigure", null);
    await panelCall(p, "a", "setConcept", null);
    after.figureAndConcept = await state();
    await panelCall(p, "a", "setClipping", CUT, { caps: true });
    await capture(p, "a", size);
    await panelCall(p, "a", "setClipping", []);
    after.section = await state();
    await panelCall(p, "a", "setGhost", null);
    const fields = Object.keys(JSON.parse(before)).sort().join(",");
    const want = "autoClear,clearAlpha,clearColor,clipping,kit,layers,localClippingEnabled,materialPlanes,outputColorSpace,outputRenderTarget,pixelRatio,renderTarget,scene,scissor,scissorTest,shadowMap,size,toneMapping,toneMappingExposure,viewport";
    const moved = Object.entries(after).filter(([, s]) => s !== before);
    if (fields !== want || moved.length) throw new Error(`withState's fields: ${fields}; ${JSON.stringify({ before, moved })}`);
    ok("withState's fields of the fake's renderer and scene read the same after the probes, an override, a ghost layer, a capture, the figure and concept layers, and a section with caps");
    clean(p, "withState's fields");
    await p.close();
  }

  // a setting changed while kit state is on (a section with caps, a ghost and the wireframe over the look), then all of
  // it turned off, gives the capture of a fresh panel with that setting
  {
    const { page: p } = await fixturePanel("fake");
    await panelCall(p, "a", "setClipping", CUT, { caps: true });
    await panelCall(p, "a", "setGhost", { id: "ghost", url: urls["parts-v2"] });
    await panelCall(p, "a", "setWireOver", true);
    await panelCall(p, "a", "setSettings", { tint: "blue" });
    await panelCall(p, "a", "setClipping", []);
    await panelCall(p, "a", "setGhost", null);
    await panelCall(p, "a", "setWireOver", false);
    const changed = await capture(p, "a", size);
    const fresh = await fixturePanel("fake", { settings: { tint: "blue" } });
    const want = await capture(fresh.page, "a", size);
    if (!changed.png.equals(want.png)) throw new Error("a setting changed under kit layers: the capture differs from a fresh panel's");
    ok("a setting changed while a section, a ghost and the wireframe over the look are on, all then off: the capture of a fresh panel with that setting");
    for (const [page, what] of [
      [p, "settings under layers"],
      [fresh.page, "a fresh panel"],
    ]) {
      clean(page, what);
      await page.close();
    }
  }
}

// ---- Hits (render-profiles.md, *Hits*): a CPU raycast of Spiffa's own original graph, posed as the panel's
// instance, so no profile helps and every look gives the same answer

// whether two lists of numbers agree within tolerance
const near = (a, b, tolerance = 1e-6) => Array.isArray(a) && Array.isArray(b) && a.length === b.length && a.every((v, i) => Math.abs(v - b[i]) <= tolerance);

async function hits(urls) {
  // box.glb's centre pixel on Spiffa's defaults, on the fake profile (rehomed, with its own materials) and in the
  // pixels-only form
  const answers = [];
  for (const [entryUrl, what] of [
    [undefined, "Spiffa's defaults"],
    [FAKE, "the fake profile"],
    [PIXELS, "the pixels-only form"],
  ]) {
    const p = await freshPage();
    await open(p, { entryUrl, clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    // a model placed is not indexed for hits until the viewer's notes ask for it (indexHits), or a hit needs it
    await p.waitForTimeout(300);
    const unasked = (await panelCall(p, "a", "diagnostics")).hitIndex;
    if (unasked !== "off") throw new Error(`${what}: box.glb placed and no index asked for, diagnostics().hitIndex is ${JSON.stringify(unasked)}`);
    // asked for, the index is built in idle time, and the hit uses it
    await panelCall(p, "a", "indexHits");
    await p.waitForFunction(() => window.harness.panels.a.diagnostics().hitIndex === "built");
    const got = await panelCall(p, "a", "hit", 320, 240);
    const sum = got?.barycentric?.reduce((a, b) => a + b, 0);
    const inside = got?.point?.every((v) => Math.abs(v) <= 0.5 + 1e-6);
    if (got?.model !== "box" || got.mesh !== "box" || got.node !== "box" || !(Number.isInteger(got.triangle) && got.triangle >= 0) || !(Math.abs(sum - 1) <= 1e-5) || !inside) {
      throw new Error(`${what}: hit(320, 240) on box.glb is ${JSON.stringify(got)}`);
    }
    answers.push([what, got]);
    clean(p, `hits, ${what}`);
    await p.close();
  }
  const [[, spiffa], ...others] = answers;
  for (const [what, got] of others) {
    const same = got.triangle === spiffa.triangle && ["barycentric", "point", "normal"].every((key) => near(got[key], spiffa[key]));
    if (!same) throw new Error(`${what}: hit(320, 240) is ${JSON.stringify(got)}, Spiffa's defaults' ${JSON.stringify(spiffa)}`);
  }
  ok(
    `hit(320, 240) on box.glb: mesh box, node box, triangle ${spiffa.triangle}, barycentric summing to 1, a point inside the box; the same on the fake profile and in the pixels-only form; no hits' index until indexHits(), then built in idle time`,
  );

  // names.glb: node paths, and a node of two primitives whose second one's triangles follow the first's 12
  const p = await freshPage();
  await open(p, { clock: 0 });
  await setModels(p, "a", [{ id: "names", url: urls.names }]);
  const nodes = statsNodes(join(fixtures(), "names.glb"));
  const centre = await panelCall(p, "a", "hit", 320, 240);
  const [upper] = await panelCall(p, "a", "project", [[1.5, 0.25, 0.5]]);
  const second = await panelCall(p, "a", "hit", upper.x, upper.y);
  for (const got of [centre, second]) {
    const at = await panelCall(p, "a", "locate", got);
    if (!nodes.includes(got?.node) || !near(at?.point, got.point) || !near(at?.normal, got.normal)) throw new Error(`names.glb: ${JSON.stringify({ got, at, nodes })}`);
  }
  if (centre.node === second.node || second.mesh !== "cube_two_parts" || !(second.triangle >= 12)) throw new Error(`names.glb, two primitives: ${JSON.stringify({ centre, second })}`);
  const nowhere = await panelCall(p, "a", "locate", { ...centre, node: "no such node" });
  if (nowhere !== null) throw new Error(`locate of a node the model lacks is ${JSON.stringify(nowhere)}`);
  ok(`names.glb: hits name stats node paths (${centre.node}, ${second.node}); the second primitive's triangle ${second.triangle} counts on from the first's 12; locate of each hit gives its point and normal back within 1e-6, and null for a node the model lacks`);
  clean(p, "hits, names.glb");
  await p.close();

  // While Spiffa's override view shows in the look's place, the look draws nothing, so no render places the panel's own
  // camera: in orthographic, which nothing else places, a hit asked before project() (which places it) meets what the
  // view shows. The middle ray comes from +X along the view and meets box.glb's +X face, which the section keeps.
  const ortho = { position: [3, 0.1, 0.1], target: [0.25, 0.1, 0.1], projection: "orthographic" };
  for (const [entryUrl, what, overridden] of [
    [PIXELS, "the pixels-only form with a section (on clay)", (page) => panelCall(page, "a", "setClipping", CUT, { caps: true })],
    [FAKE, "the fake profile in the clay override view", (page) => panelCall(page, "a", "setOverride", "clay")],
  ]) {
    const page = await freshPage();
    await open(page, { entryUrl, clock: 0 });
    await setModels(page, "a", [{ id: "box", url: urls.box }]);
    await overridden(page);
    await panelCall(page, "a", "setCamera", ortho);
    const got = await panelCall(page, "a", "hit", 320, 240);
    if (got?.node !== "box" || !near(got.point, [0.5, 0.1, 0.1], 1e-5) || !near(got.normal, [1, 0, 0], 1e-5)) throw new Error(`${what}, orthographic: hit(320, 240) is ${JSON.stringify(got)}`);
    clean(page, `hits, ${what}`);
    await page.close();
  }
  ok("hits in orthographic while an override view shows (the pixels-only form's section on clay, the fake's clay view): hit(320, 240) meets box.glb's +X face at [0.5, 0.1, 0.1]");

  // A skinned figure posed by a clip, in the fake profile, which rehomes it: a hit meets the posed surface (three's
  // Mesh.raycast of Spiffa's own graph, posed as the panel's instance), where the pose moved an arm and nothing is at
  // rest, and locate of the hit gives its point back under that pose
  {
    const page = await freshPage();
    await open(page, { entryUrl: FAKE, clock: 0 });
    const [info] = await setModels(page, "a", [{ id: "figure", url: urls.posed }]);
    const size = { width: 640, height: 480 };
    const rest = await rgba((await capture(page, "a", size)).png);
    await panelCall(page, "a", "setPose", POSE);
    const posed = await rgba((await capture(page, "a", size)).png);
    const at = movedInto(posed, rest);
    if (!at) throw new Error(`${basename(SKINNED_GLB ?? "rig.glb")}: the ${POSE.clip} pose moved nothing into an empty place`);
    const got = await panelCall(page, "a", "hit", at.x, at.y);
    const back = got && (await panelCall(page, "a", "locate", got));
    await panelCall(page, "a", "setPose", {});
    const atRest = await panelCall(page, "a", "hit", at.x, at.y);
    const skinned = info.meshes.map((m) => m.node);
    if (!skinned.includes(got?.node) || !near(back?.point, got.point, 1e-5) || !near(back?.normal, got.normal, 1e-5) || atRest !== null) {
      throw new Error(`${basename(SKINNED_GLB ?? "rig.glb")} posed ${JSON.stringify(POSE)} at (${at.x}, ${at.y}): ${JSON.stringify({ got, back, atRest, skinned })}`);
    }
    clean(page, "hits on a posed skinned figure");
    await page.close();
    ok(
      `${basename(SKINNED_GLB ?? "rig.glb")} posed ${POSE.clip} at ${POSE.time} s in the fake profile (rehomed): hit(${at.x}, ${at.y}), where the pose moved an arm, meets ${got.node} (triangle ${got.triangle}), nothing there at rest; locate gives its point and normal back`,
    );
  }
}

// a pixel of `posed` the model covers with room round it, where `rest` shows the background, nothing near: {x, y}, or
// null. The background is each picture's top left pixel.
function movedInto(posed, rest) {
  const background = (picture) => picture.data.subarray(0, 4);
  const drawn = (picture, x, y) => {
    const i = (y * picture.width + x) * 4;
    return background(picture).some((v, c) => Math.abs(picture.data[i + c] - v) > 8);
  };
  const around = (picture, x, y, reach, test) => {
    for (let dy = -reach; dy <= reach; dy++) for (let dx = -reach; dx <= reach; dx++) if (!test(picture, x + dx, y + dy)) return false;
    return true;
  };
  for (let y = 8; y < posed.height - 8; y++) {
    for (let x = 8; x < posed.width - 8; x++) {
      if (around(posed, x, y, 2, drawn) && around(rest, x, y, 6, (picture, px, py) => !drawn(picture, px, py))) return { x, y };
    }
  }
  return null;
}

// ---- The pose on rig.glb (derive/testfixtures/fixtures.mjs): Spiffa's AnimationMixer, morphs by name, the rest pose,
// the look's poseModel only under its rules, and hits and locate on the posed, morphed surface

// a camera that has the whole figure in view with its right arm raised
const RIG_CAMERA = { position: [0, 1.1, 4.5], target: [0, 1.1, 0] };
// where the right shoulder turns the arm (fixtures.mjs RIG upperarm_R)
const SHOULDER_R = [-0.22, 1.42, 0];
// hand_R's box at rest (fixtures.mjs RIG), and the middle of its front face with Grip.R at 1 (its bottom up 8 cm and
// forward 4 cm)
const HAND_R = { min: [-0.25, 0.7, -0.03], max: [-0.19, 0.88, 0.03] };
const GRIPPED_FRONT = [-0.22, 0.83, 0.05];

// a point turned `degrees` about the z axis through `pivot`
function turnZ(point, pivot, degrees) {
  const a = (degrees * Math.PI) / 180;
  const [x, y] = [point[0] - pivot[0], point[1] - pivot[1]];
  return [pivot[0] + x * Math.cos(a) - y * Math.sin(a), pivot[1] + x * Math.sin(a) + y * Math.cos(a), point[2]];
}

// the pixels where two pictures of one size differ: {count, box: [x0, y0, x1, y1]}
function differing(a, b) {
  let count = 0;
  const box = [Infinity, Infinity, -Infinity, -Infinity];
  for (let y = 0; y < a.height; y++) {
    for (let x = 0; x < a.width; x++) {
      const i = (y * a.width + x) * 4;
      if ([0, 1, 2, 3].every((c) => a.data[i + c] === b.data[i + c])) continue;
      count++;
      box[0] = Math.min(box[0], x);
      box[1] = Math.min(box[1], y);
      box[2] = Math.max(box[2], x);
      box[3] = Math.max(box[3], y);
    }
  }
  return { count, box };
}

// the morph weight `name` on the panel's first placed model, as Spiffa's original graph holds it after the copy-back
const weightOf = (page, name) =>
  page.evaluate((morph) => {
    let weight = null;
    window.harness.panels.a.objects().roots[0].traverse((o) => {
      const i = o.morphTargetDictionary?.[morph];
      if (i !== undefined) weight = o.morphTargetInfluences[i];
    });
    return weight;
  }, name);

async function rig(urls, rules) {
  const size = { width: 640, height: 480 };
  for (const [entryUrl, what] of [
    [undefined, "Spiffa's defaults"],
    [FAKE, "the fake profile (rehomed)"],
  ]) {
    const p = await freshPage();
    await open(p, { entryUrl, clock: 0 });
    const [info] = await setModels(p, "a", [{ id: "rig", url: urls.rig }]);
    const clips = JSON.stringify(info.clips);
    const morphs = JSON.stringify([...info.morphs].sort());
    if (clips !== JSON.stringify([{ name: "idle", duration: 1 }, { name: "wave", duration: 2 }]) || morphs !== JSON.stringify(["Grip.L", "Grip.R", "HatOff"])) {
      throw new Error(`${what}, rig.glb: clips ${clips}, morphs ${morphs}`);
    }
    await panelCall(p, "a", "setCamera", RIG_CAMERA);
    const first = await capture(p, "a", size);
    await panelCall(p, "a", "setPose", { clip: "wave", time: 0 });
    const lowered = await capture(p, "a", size);
    await panelCall(p, "a", "setPose", { clip: "wave", time: 1 });
    const raised = await capture(p, "a", size);
    if (lowered.png.equals(raised.png)) throw new Error(`${what}, rig.glb: the captures at wave 0.0 s and 1.0 s are the same`);
    await panelCall(p, "a", "setPose", { clip: "wave", time: 1, morphs: { "Grip.R": 1, HatOff: 1 } });
    await panelCall(p, "a", "setPose", { clip: null });
    const rest = await capture(p, "a", size);
    if (!rest.png.equals(first.png)) throw new Error(`${what}, rig.glb: clip null after wave 1.0 s with Grip.R and HatOff at 1 is not the first load's capture`);

    // Grip.R changes the pixels of the right hand alone
    await panelCall(p, "a", "setPose", { morphs: { "Grip.R": 1 } });
    const gripped = differing(await rgba(first.png), await rgba((await capture(p, "a", size)).png));
    const corners = [];
    for (const x of [HAND_R.min[0], HAND_R.max[0]]) for (const y of [HAND_R.min[1], HAND_R.max[1]]) for (const z of [HAND_R.min[2], HAND_R.max[2]]) corners.push([x, y, z]);
    const hand = await panelCall(p, "a", "project", corners);
    const reach = 3;
    const handBox = [Math.min(...hand.map((h) => h.x)) - reach, Math.min(...hand.map((h) => h.y)) - reach, Math.max(...hand.map((h) => h.x)) + reach, Math.max(...hand.map((h) => h.y)) + reach];
    const inHand = gripped.box[0] >= handBox[0] && gripped.box[1] >= handBox[1] && gripped.box[2] <= handBox[2] && gripped.box[3] <= handBox[3];
    if (!gripped.count || !inHand) throw new Error(`${what}, rig.glb: Grip.R at 1 changed ${gripped.count} pixels in ${JSON.stringify(gripped.box)}, the hand is in ${JSON.stringify(handBox)}`);

    // a hit on the posed, gripped hand, located again at that pose and at another
    await panelCall(p, "a", "setPose", { clip: "wave", time: 1, morphs: { "Grip.R": 1 } });
    const centre = turnZ(GRIPPED_FRONT, SHOULDER_R, -120);
    const [at] = await panelCall(p, "a", "project", [centre]);
    const got = await panelCall(p, "a", "hit", at.x, at.y);
    const back = got && (await panelCall(p, "a", "locate", got));
    if (got?.node !== "hand_R_box" || !near(got.point, centre, 1e-4) || !near(back?.point, got.point, 1e-4)) {
      throw new Error(`${what}, rig.glb at wave 1.0 s with Grip.R at 1: hit at hand_R's middle ${JSON.stringify(centre)} is ${JSON.stringify(got)}, located ${JSON.stringify(back)}`);
    }
    await panelCall(p, "a", "setPose", { clip: "wave", time: 1.5, morphs: { "Grip.R": 1 } });
    const moved = await panelCall(p, "a", "locate", got);
    const [there] = moved ? await panelCall(p, "a", "project", [moved.point]) : [null];
    const fresh = there && (await panelCall(p, "a", "hit", there.x, there.y));
    if (!moved || near(moved.point, got.point, 1e-2) || !near(fresh?.point, moved.point, 1e-4)) {
      throw new Error(`${what}, rig.glb at wave 1.5 s: locate of the 1.0 s hit is ${JSON.stringify(moved)}, a fresh hit at its pixel ${JSON.stringify(fresh)}`);
    }
    const nowhere = await panelCall(p, "a", "locate", { ...got, node: "no such node" });
    if (nowhere !== null) throw new Error(`${what}, rig.glb: locate of a node the model lacks is ${JSON.stringify(nowhere)}`);
    clean(p, `rig.glb, ${what}`);
    await p.close();
    ok(
      `${what}, rig.glb: clips idle 1.0 s and wave 2.0 s, morphs Grip.L, Grip.R, HatOff; wave 0.0 s and 1.0 s capture differently; clip null gives the first load's capture byte for byte; Grip.R at 1 changes ${gripped.count} pixels, all on the right hand; at wave 1.0 s with Grip.R a hit at the hand's posed middle meets hand_R_box there and locate gives its point back within 1e-4 m; at 1.5 s locate of that triangle lands within 1e-4 m of a fresh hit at its pixel; locate of a node the model lacks is null`,
    );
  }

  // rig-noclip.glb lists only idle; eight copies of rig.glb in one panel are eight models
  {
    const p = await freshPage();
    await open(p, { clock: 0 });
    const [noclip] = await setModels(p, "a", [{ id: "noclip", url: urls["rig-noclip"] }]);
    if (JSON.stringify(noclip.clips) !== JSON.stringify([{ name: "idle", duration: 1 }])) throw new Error(`rig-noclip.glb: clips ${JSON.stringify(noclip.clips)}`);
    const items = Array.from({ length: 8 }, (_, i) => ({ id: `rig-${i}`, url: urls.rig, position: [i * 0.7 - 2.45, 0, 0] }));
    const infos = await setModels(p, "a", items);
    if (JSON.stringify(infos.map((m) => m.id)) !== JSON.stringify(items.map((m) => m.id))) throw new Error(`eight copies of rig.glb: ${JSON.stringify(infos.map((m) => m.id))}`);
    await panelCall(p, "a", "setPose", { clip: "wave", time: 1 });
    await notBlank((await capture(p, "a", size)).png, "rig-eight");
    clean(p, "rig-noclip.glb and eight rigs");
    await p.close();
    ok("rig-noclip.glb lists only idle 1.0 s; a panel with eight copies of rig.glb lists the eight models, posed by one setPose");
  }

  // the look's poseModel runs after Spiffa's pose only under its rules: with dt while the clock plays, a jump without it;
  // it may overwrite the shapes it rules. Manual shapes (or none named) set the weights and skip it.
  {
    const p = await freshPage();
    await open(p, { entryUrl: rules, clock: 0 });
    await setModels(p, "a", [{ id: "rig", url: urls.rig }]);
    const calls = () => p.evaluate(() => (window.__poseCalls ?? []).splice(0));
    await calls();
    const steps = [
      [{ clip: "wave", time: 0.5, shapes: "rules", morphs: { HatOff: 0 } }, [{ clip: "wave", time: 0.5, dt: 0, jump: true }], 1],
      [{ clip: "wave", time: 0.6, shapes: "rules", dt: 0.1, morphs: { HatOff: 0 } }, [{ clip: "wave", time: 0.6, dt: 0.1, jump: false }], 1],
      [{ clip: "wave", time: 0.7, shapes: "manual", morphs: { HatOff: 0.5 } }, [], 0.5],
      [{ clip: "wave", time: 0.8, morphs: { HatOff: 0.25 } }, [], 0.25],
    ];
    for (const [pose, want, hatOff] of steps) {
      await panelCall(p, "a", "setPose", pose);
      const heard = await calls();
      const weight = await weightOf(p, "HatOff");
      if (JSON.stringify(heard) !== JSON.stringify(want) || weight !== hatOff) {
        throw new Error(`setPose(${JSON.stringify(pose)}) on a look with poseModel: it heard ${JSON.stringify(heard)} (want ${JSON.stringify(want)}), HatOff is ${weight} (want ${hatOff})`);
      }
    }
    // a replay of the stored pose with no clock step (setModels placing the models again) is a jump for every model,
    // never the last setPose's dt over again
    await panelCall(p, "a", "setPose", { clip: "wave", time: 0.9, shapes: "rules", dt: 0.1 });
    await calls();
    await setModels(p, "a", [
      { id: "rig", url: urls.rig },
      { id: "rig-2", url: urls.rig, position: [0.7, 0, 0] },
    ]);
    const replayed = await calls();
    const jump = { clip: "wave", time: 0.9, dt: 0, jump: true };
    if (JSON.stringify(replayed) !== JSON.stringify([jump, jump])) {
      throw new Error(`setModels after setPose with dt 0.1 under the rules: poseModel heard ${JSON.stringify(replayed)} (want two jumps ${JSON.stringify(jump)})`);
    }
    clean(p, "poseModel under the look's rules");
    await p.close();
    ok(
      "a look's poseModel is called after Spiffa's pose only with shapes 'rules': {clip, time, dt: 0, jump: true} without dt, {dt: 0.1, jump: false} with it, and its HatOff at 1 overwrites the morph given; manual shapes, or none named, set HatOff and call it not; setModels after a setPose with dt 0.1 replays it as a jump for both models",
    );
  }
}

// ---- The kit's additions: the unlit override view, the figure and concept layers, frame cost, the sun Spiffa finds in
// the stage, and a stand from a look's createStand

// the RGBA of a picture's pixel
const pixelOf = ({ data, width }, x, y) => [...data.subarray((Math.round(y) * width + Math.round(x)) * 4, (Math.round(y) * width + Math.round(x)) * 4 + 4)];

// what a panel call that a look may refuse says: "done", or the words it was refused with (the first line of the
// page's error, without Playwright's prefix)
const refusal = (call) =>
  call.then(
    () => "done",
    (e) => e.message.split("\n")[0].replace(/^page\.evaluate: Error: /, ""),
  );

// a concept picture in the page: a w × h ImageBitmap of one colour
const conceptPicture = (page, spec) =>
  page.evaluate(async ({ w, h, rgba, ...rest }) => {
    const picture = await createImageBitmap(new ImageData(new Uint8ClampedArray(w * h * 4).map((_, i) => rgba[i % 4]), w, h));
    return window.harness.panels.a.setConcept({ image: picture, ...rest });
  }, spec);

async function kitAdditions(urls, fakeOlder) {
  const size = { width: 640, height: 480 };

  // unlit on textured.glb: the model's own colours with no light, unlike the look and clay; none gives the look back
  {
    const p = await freshPage();
    await open(p, { clock: 0 });
    await setModels(p, "a", [{ id: "textured", url: urls.textured }]);
    const look = await capture(p, "a", size);
    await panelCall(p, "a", "setOverride", "clay");
    const clay = await capture(p, "a", size);
    await panelCall(p, "a", "setOverride", "unlit");
    const unlit = await capture(p, "a", size);
    await notBlank(unlit.png, "override unlit");
    await panelCall(p, "a", "setOverride", "none");
    const back = await capture(p, "a", size);
    if (unlit.png.equals(look.png) || unlit.png.equals(clay.png) || !back.png.equals(look.png)) {
      throw new Error(`unlit on textured.glb: ${JSON.stringify({ sameAsLook: unlit.png.equals(look.png), sameAsClay: unlit.png.equals(clay.png), lookBack: back.png.equals(look.png) })}`);
    }
    ok("unlit on textured.glb differs from the look and from clay, and none gives the look's capture back byte for byte");
    clean(p, "unlit");
    await p.close();
  }

  // the figure at [1, 0, 0] beside box.glb: clay pixels right of the box, and gone again with null
  {
    const p = await freshPage();
    await open(p, { clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const bare = await capture(p, "a", size);
    await panelCall(p, "a", "setFigure", { at: [1, 0, 0] });
    const withFigure = await capture(p, "a", size);
    const [centre, chest] = await panelCall(p, "a", "project", [
      [0, 0, 0],
      [1, 0.9, 0],
    ]);
    const added = differing(await rgba(bare.png), await rgba(withFigure.png));
    const [r, g, b] = pixelOf(await rgba(withFigure.png), chest.x, chest.y);
    const clay = Math.max(r, g, b) - Math.min(r, g, b) < 24 && r > 60;
    await panelCall(p, "a", "setFigure", null);
    const gone = await capture(p, "a", size);
    if (!added.count || added.box[0] <= centre.x || !clay || !gone.png.equals(bare.png)) {
      throw new Error(`the figure at [1, 0, 0]: ${JSON.stringify({ added, centre, chest: [r, g, b], gone: gone.png.equals(bare.png) })}`);
    }
    ok(`the figure at [1, 0, 0] adds ${added.count} pixels, all right of box.glb's centre, clay at its chest (${r}, ${g}, ${b}); null takes it away byte for byte`);
    clean(p, "the figure");
    await p.close();
  }

  // a 2 × 4 red concept picture over parts-v1.glb: its centre pixel red at opacity 1, as it was at 0
  {
    const p = await freshPage();
    await open(p, { clock: 0 });
    const [info] = await setModels(p, "a", [{ id: "parts", url: urls["parts-v1"] }]);
    const { min, max } = info.bounds;
    const [middle] = await panelCall(p, "a", "project", [min.map((v, i) => (v + max[i]) / 2)]);
    const bare = pixelOf(await rgba((await capture(p, "a", size)).png), middle.x, middle.y);
    const red = { w: 2, h: 4, rgba: [255, 0, 0, 255], box: [0, 0, 2, 4], side: "front", bounds: info.bounds };
    await conceptPicture(p, { ...red, opacity: 1 });
    const over = pixelOf(await rgba((await capture(p, "a", size)).png), middle.x, middle.y);
    await conceptPicture(p, { ...red, opacity: 0 });
    const clear = pixelOf(await rgba((await capture(p, "a", size)).png), middle.x, middle.y);
    if (!(over[0] > 240 && over[1] < 16 && over[2] < 16) || clear.join() !== bare.join()) throw new Error(`the concept picture over parts-v1.glb: ${JSON.stringify({ bare, over, clear })}`);
    ok(`a 2 x 4 red concept picture over parts-v1.glb turns its centre pixel red at opacity 1 (${over.join(", ")}) and leaves it as it was at 0 (${clear.join(", ")})`);
    clean(p, "the concept picture");
    await p.close();
  }

  // the pixels-only form keeps its render call to itself: the figure and the concept picture are refused with words
  {
    const p = await freshPage();
    await open(p, { entryUrl: PIXELS, clock: 0 });
    const [info] = await setModels(p, "a", [{ id: "parts", url: urls["parts-v1"] }]);
    const before = await capture(p, "a", size);
    const figure = await refusal(panelCall(p, "a", "setFigure", { at: [1, 0, 0] }));
    const concept = await refusal(conceptPicture(p, { w: 2, h: 4, rgba: [255, 0, 0, 255], box: [0, 0, 2, 4], side: "front", bounds: info.bounds, opacity: 1 }));
    const after = await capture(p, "a", size);
    if (figure !== PICTURES || concept !== PICTURES || !after.png.equals(before.png)) throw new Error(`the pixels-only form: the figure "${figure}", the concept picture "${concept}"`);
    ok(`the pixels-only form refuses the figure and the concept picture: "${PICTURES}"`);
    clean(p, "layers on the pixels-only form");
    await p.close();
  }

  // a layer that cannot be made (a figure with no `at`, a concept picture whose bitmap is closed) fails, and leaves
  // none asked for: the layer it replaced is gone, the panel draws bare, and a good spec after it shows again
  {
    const p = await freshPage();
    await open(p, { clock: 0 });
    const [info] = await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const bare = await capture(p, "a", size);
    await panelCall(p, "a", "setFigure", { at: [1, 0, 0] });
    const withFigure = await capture(p, "a", size);
    const figure = await refusal(panelCall(p, "a", "setFigure", {}));
    const afterFigure = await capture(p, "a", size);
    await conceptPicture(p, { w: 2, h: 4, rgba: [255, 0, 0, 255], box: [0, 0, 2, 4], side: "front", bounds: info.bounds, opacity: 1 });
    const concept = await refusal(
      p.evaluate(async (bounds) => {
        const picture = await createImageBitmap(new ImageData(new Uint8ClampedArray(2 * 4 * 4).fill(255), 2, 4));
        picture.close();
        return window.harness.panels.a.setConcept({ image: picture, box: [0, 0, 2, 4], side: "front", bounds, opacity: 1 });
      }, info.bounds),
    );
    const afterConcept = await capture(p, "a", size);
    await panelCall(p, "a", "setFigure", { at: [1, 0, 0] });
    const again = await capture(p, "a", size);
    if (figure === "done" || concept === "done" || !afterFigure.png.equals(bare.png) || !afterConcept.png.equals(bare.png) || !again.png.equals(withFigure.png)) {
      throw new Error(
        `layers that cannot be made: ${JSON.stringify({ figure, concept, figureGone: afterFigure.png.equals(bare.png), conceptGone: afterConcept.png.equals(bare.png), figureAgain: again.png.equals(withFigure.png) })}`,
      );
    }
    ok(`a figure with no at ("${figure}") and a concept picture whose bitmap is closed ("${concept}") fail and leave the panel bare byte for byte; a good figure after them shows again`);
    clean(p, "layers that cannot be made");
    await p.close();
  }

  // a concept picture whose bitmap is closed after it was set: the fall-back to Three.js (a look that draws nothing)
  // cannot make it again, drops it and still draws the model
  {
    const p = await freshPage();
    await open(p, { entryUrl: "/__harness/profiles/classic-blind/index.js", clock: 0 });
    await p.evaluate(async () => {
      const picture = await createImageBitmap(new ImageData(new Uint8ClampedArray(2 * 4 * 4).fill(255), 2, 4));
      await window.harness.panels.a.setConcept({ image: picture, box: [0, 0, 2, 4], side: "front", bounds: { min: [-0.5, 0, -0.5], max: [0.5, 1.7, 0.5] }, opacity: 1 });
      picture.close();
    });
    const set = await refusal(setModels(p, "a", [{ id: "box", url: urls.box }]));
    const d = await panelCall(p, "a", "diagnostics");
    if (set !== "done" || d.drawsIn !== "three") throw new Error(`the fall-back with a closed concept bitmap: ${JSON.stringify({ set, drawsIn: d.drawsIn })}`);
    await notBlank((await capture(p, "a", size)).png, "the fall-back with a closed concept bitmap");
    ok("a look that draws nothing falls back to Three.js though the concept picture's bitmap was closed: the picture is dropped, the model drawn");
    clean(p, "the fall-back with a closed concept bitmap");
    await p.close();
  }

  // frame cost on Spiffa's defaults under SwiftShader: WebGL2, its GPU waited for by a pixel read
  {
    const p = await freshPage();
    await open(p, { clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const cost = await panelCall(p, "a", "measure", { frames: 10 });
    if (!(cost.msPerFrame > 0) || cost.frames !== 10 || cost.gpuWait !== "read" || cost.backend !== "WebGL2") throw new Error(`measure({frames: 10}): ${JSON.stringify(cost)}`);
    ok(`measure({frames: 10}) on Spiffa's defaults: ${cost.msPerFrame.toFixed(2)} ms a frame on ${cost.backend}, the GPU waited for by a pixel read`);
    // no stage: no sun
    const { sun } = await panelCall(p, "a", "diagnostics");
    if (sun !== null) throw new Error(`Spiffa's defaults found a sun: ${JSON.stringify(sun)}`);
    ok("Spiffa's defaults have no sun");
    clean(p, "measure");
    await p.close();
  }

  // a stand: refused on Spiffa's Three.js and on a build without createStand, each with its words; on the fake, a
  // settings change disposes the stand and makes a new one from its levels prepared again
  {
    const spec = { levels: [{ role: "model", url: urls.box }], from: [], count: 6, seed: 7, sway: true, height: [6.2, 9.2], shadowReach: 50 };
    const refused = [];
    for (const [entryUrl, want] of [
      [undefined, THREE_NO_STAND],
      [fakeOlder, "This build of Fake look draws no stand: build a newer one"],
    ]) {
      const p = await freshPage();
      await open(p, { entryUrl, clock: 0 });
      await setModels(p, "a", [{ id: "box", url: urls.box }]);
      const said = await refusal(panelCall(p, "a", "setStand", spec));
      if (said !== want) throw new Error(`a stand on ${entryUrl ?? "Spiffa's defaults"}: "${said}", not "${want}"`);
      refused.push(said);
      clean(p, `a stand refused on ${entryUrl ?? "Spiffa's defaults"}`);
      await p.close();
    }
    const p = await freshPage();
    await open(p, { entryUrl: FAKE, clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const info = await panelCall(p, "a", "setStand", spec);
    await panelCall(p, "a", "setSettings", { tint: "red" });
    const stands = await p.evaluate(() => globalThis.__fakeStands);
    await panelCall(p, "a", "setStand", null);
    const gone = await p.evaluate(() => globalThis.__fakeStands.map((made) => made.disposed));
    if (info?.trees !== 6 || stands.length !== 2 || !stands[0].disposed || stands[1].disposed || stands[0].tint !== "none" || stands[1].tint !== "red" || gone.join() !== "true,true") {
      throw new Error(`a stand on the fake: ${JSON.stringify({ info, stands, gone })}`);
    }
    ok(`a stand is refused on Spiffa's Three.js ("${refused[0]}") and on a build without createStand ("${refused[1]}"); on the fake a settings change disposes the stand and makes a new one from levels prepared again, and null disposes it`);
    clean(p, "stands");
    await p.close();
  }
}

// ---- Sections (render-profiles.md, *Sections*): a ClippingGroup in the look's own frame (material planes on a
// classic WebGLRenderer), back-face caps, and clay on Spiffa's own renderer where the clipping probe failed

// box.glb's halves either side of the plane x = 0: their corners
const halfCorners = (x0, x1) => [x0, x1].flatMap((x) => [-0.5, 0.5].flatMap((y) => [-0.5, 0.5].map((z) => [x, y, z])));

// What CUT does to box.glb's picture, in the first view: left of the kept half's corners only the cut-away half drew,
// and there the cut shows the background (the first picture's corner pixel); right of the cut-away half's corners the
// pixels the box covers whole (they and their four neighbours show the box) are as they were. An antialiased edge pixel
// may change: the cut drops a fragment whose pixel centre lies past it, and a cap's back face can take a sample on a
// silhouette. Answers {before (box pixels left of the kept half before the cut), left (of them, still drawn after it),
// changed (pixels the box covered whole that changed right of the cut-away half)}
async function halves(p, first, cut, width, height) {
  const kept = await panelCall(p, "a", "project", halfCorners(0, 0.5));
  const gone = await panelCall(p, "a", "project", halfCorners(-0.5, 0));
  const leftOf = Math.min(...kept.map((c) => c.x)) - 2;
  const rightOf = Math.max(...gone.map((c) => c.x)) + 2;
  const background = first.data.subarray(0, 4);
  const box = (picture, x, y) => [0, 1, 2, 3].some((c) => picture.data[(y * width + x) * 4 + c] !== background[c]);
  const counts = { before: 0, left: 0, changed: 0 };
  for (let y = 1; y < height - 1; y++) {
    for (let x = 1; x < width - 1; x++) {
      const i = (y * width + x) * 4;
      if (x < leftOf && box(first, x, y)) counts.before++;
      if (x < leftOf && box(cut, x, y)) counts.left++;
      const whole = [box(first, x, y), box(first, x - 1, y), box(first, x + 1, y), box(first, x, y - 1), box(first, x, y + 1)].every(Boolean);
      if (x > rightOf && whole && [0, 1, 2, 3].some((c) => cut.data[i + c] !== first.data[i + c])) counts.changed++;
    }
  }
  return counts;
}

// what Spiffa's own light and readback make of a picture on a transparent background: the opaque pixels, those of them
// with a channel at 255 (the neutral light clipping a light material), and the antialiased edge pixels' colour against
// an opaque neighbour's, on average (straight alpha keeps a surface's colour at its edge, about 1; colours left
// multiplied by alpha come out as dark as the edge is thin, about its alpha)
function lightAndEdges({ data, width, height }) {
  const at = (x, y) => (y * width + x) * 4;
  const brightest = (i) => Math.max(data[i], data[i + 1], data[i + 2]);
  const counts = { opaque: 0, clipped: 0, edges: 0, edgeColour: 0, edgeAlpha: 0 };
  for (let y = 1; y < height - 1; y++) {
    for (let x = 1; x < width - 1; x++) {
      const i = at(x, y);
      const alpha = data[i + 3];
      if (alpha === 255) {
        counts.opaque++;
        if (brightest(i) === 255) counts.clipped++;
        continue;
      }
      if (alpha <= 20 || alpha >= 235) continue;
      const inner = [at(x + 1, y), at(x - 1, y), at(x, y + 1), at(x, y - 1)].find((j) => data[j + 3] === 255);
      if (inner === undefined || brightest(inner) <= 40) continue;
      counts.edges++;
      counts.edgeColour += brightest(i) / brightest(inner);
      counts.edgeAlpha += alpha / 255;
    }
  }
  return { ...counts, edgeColour: counts.edgeColour / (counts.edges || 1), edgeAlpha: counts.edgeAlpha / (counts.edges || 1) };
}

const centreOf = ({ data, width, height }) => [...data.subarray(((height / 2) * width + width / 2) * 4, ((height / 2) * width + width / 2) * 4 + 4)];

async function sections(urls) {
  const size = { width: 640, height: 480 };
  const picture = async (p) => {
    const shot = await capture(p, "a", size);
    return { ...shot, ...(await rgba(shot.png)) };
  };
  // from the model's right (-X) the cut faces the camera: the ray through the middle enters the cut-away half, crosses
  // the plane and meets the kept half's inside, its back faces
  const facingTheCut = { position: [-3, 0.4, 0.6], target: [0, 0, 0] };

  // in the look: Spiffa's defaults and the fake profile, its ground off, so the background shows where the cut opens
  for (const [entryUrl, what] of [
    [undefined, "Spiffa's defaults"],
    [FAKE, "the fake profile"],
  ]) {
    const p = await freshPage();
    const opened = await open(p, { entryUrl, settings: entryUrl && { ground: false }, clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    if (entryUrl && (await panelCall(p, "a", "diagnostics")).probes?.clipping.ok !== true) throw new Error(`${what}: the clipping probe: ${JSON.stringify(opened)}`);
    const camera = await panelCall(p, "a", "getCamera");
    const first = await picture(p);
    await panelCall(p, "a", "setClipping", CUT, { caps: true });
    const cut = await picture(p);
    await notBlank(cut.png, `section, ${what}`);
    const counts = await halves(p, first, cut, size.width, size.height);
    if (!counts.before || counts.left || counts.changed) throw new Error(`${what}, setClipping([[1,0,0,0]]): ${JSON.stringify(counts)}`);
    // a hit where the box was cut away meets nothing; one on the kept half meets the box
    const [goneAt, keptAt] = await panelCall(p, "a", "project", [
      [-0.3, 0, 0.5],
      [0.3, 0, 0.5],
    ]);
    const missed = await panelCall(p, "a", "hit", goneAt.x, goneAt.y);
    const met = await panelCall(p, "a", "hit", keptAt.x, keptAt.y);
    if (missed !== null || met?.node !== "box") throw new Error(`${what}, hits with a section: ${JSON.stringify({ missed, met })}`);
    // caps: the cap colour at the middle of the cut, and background there without caps
    await panelCall(p, "a", "setCamera", facingTheCut);
    const capped = centreOf(await picture(p));
    await panelCall(p, "a", "setClipping", CUT, { caps: false });
    const opening = centreOf(await picture(p));
    // the fake grades the cap with its look (ACES, a vignette): there it is a pink-magenta, red and blue well over green
    const capColour = entryUrl ? Math.min(capped[0], capped[2]) - capped[1] > 60 : near(capped.slice(0, 3), CAP, 2);
    if (capped[3] !== 255 || !capColour || opening[3] !== 0) throw new Error(`${what}, caps: the middle of the cut is ${capped} with caps, ${opening} without`);
    const d = await panelCall(p, "a", "diagnostics");
    if (d.section?.shows !== "look") throw new Error(`${what}: the section shows in ${JSON.stringify(d.section)}`);
    // none: the first picture back
    await panelCall(p, "a", "setClipping", []);
    await panelCall(p, "a", "setCamera", camera);
    const back = await picture(p);
    if (!back.png.equals(first.png)) throw new Error(`${what}: setClipping([]) did not give the first capture back`);
    ok(
      `${what}: setClipping([[1,0,0,0]], {caps: true}) shows background left of the cut (${counts.before} box pixels there before) and the kept half as it was, hits only the kept half, and the cap colour at the cut (${capped.slice(0, 3)}); setClipping([]) gives the first capture back byte for byte`,
    );
    clean(p, `section, ${what}`);
    await p.close();
  }

  // the fake profile with ignoreClipping fails the clipping probe: its section draws on clay, in Spiffa's override view
  // in the panel's place, with its words
  {
    const p = await freshPage();
    await open(p, { entryUrl: FAKE, settings: { ignoreClipping: true }, clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const first = await picture(p);
    await panelCall(p, "a", "setClipping", CUT, { caps: true });
    const cut = await picture(p);
    const d = await panelCall(p, "a", "diagnostics");
    const rows = await panelCall(p, "a", "features");
    const row = rows.find((r) => r.key === "section")?.words;
    const shown = await p.evaluate(() => ({ hidden: document.getElementById("a").hidden, over: document.querySelector("#a + canvas")?.hidden === false }));
    const counts = await halves(p, first, cut, size.width, size.height);
    await panelCall(p, "a", "setOverride", "clay");
    const clay = await picture(p);
    const said = d.probes?.clipping.ok === false && d.probes.clipping.words === ON_CLAY && cut.words.includes(ON_CLAY) && row === SECTIONS_ON_CLAY;
    // WebGL2 lets Spiffa read the look's canvas: no line says otherwise
    const unread = rows.some((r) => r.key === "canvas");
    if (!said || unread || d.section?.shows !== "clay" || !shown.hidden || !shown.over || !counts.before || counts.left) {
      throw new Error(`the fake with ignoreClipping: ${JSON.stringify({ probes: d.probes, section: d.section, words: cut.words, rows, shown, counts })}`);
    }
    if (!clay.png.equals(cut.png) || clay.words.includes(ON_CLAY)) throw new Error(`the fake with ignoreClipping: the section is not the clay override view's (${JSON.stringify(clay.words)})`);
    ok(`the fake profile with ignoreClipping fails the clipping probe, and its section draws on clay in the panel's place, as the clay override view with the section draws it: "${ON_CLAY}", and the popover's row "${SECTIONS_ON_CLAY}"`);
    clean(p, "section on clay");
    await p.close();
  }

  // a classic WebGLRenderer clips through its materials' planes, which withState puts back after each frame
  {
    const p = await freshPage();
    await open(p, { entryUrl: "/__harness/profiles/factory-classic/index.js", clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const first = await picture(p);
    await panelCall(p, "a", "setClipping", CUT, { caps: true });
    const cut = await picture(p);
    const counts = await halves(p, first, cut, size.width, size.height);
    const d = await panelCall(p, "a", "diagnostics");
    const planes = d.state?.materialPlanes ?? [];
    if (!d.renderer.classic || d.probes?.clipping.ok !== true || d.section?.shows !== "look" || !counts.before || counts.left || counts.changed) {
      throw new Error(`factory-classic, a section: ${JSON.stringify({ renderer: d.renderer, probes: d.probes, section: d.section, counts })}`);
    }
    if (!planes.length || planes.some(([, set]) => set !== null) || d.state.localClippingEnabled !== false) throw new Error(`factory-classic: the materials' planes after a frame: ${JSON.stringify(d.state)}`);
    ok("factory-classic passes the clipping probe and clips through its materials' planes, which are back as they were after each frame");
    clean(p, "section, factory-classic");
    await p.close();
  }
}

// ---- The probes as a panel runs them: with the perspective camera whatever the panel shows, once the canvas has a
// size, graded where they say so, and again where the clipping probe could not tell

async function probeCases(urls) {
  const size = { width: 64, height: 64 };
  const calls = (p) => p.evaluate(() => [...new Set(window.__calls.splice(0))]);

  // a look whose post pass and capture take perspective cameras only, placed while the panel is orthographic (a view
  // restored before the first model): the probes run with the perspective camera and pass; in orthographic the capture
  // is the plain render, and back in perspective the look's own capture
  {
    const p = await freshPage();
    await open(p, { entryUrl: "/__harness/profiles/persp-only/index.js", clock: 0 });
    await panelCall(p, "a", "setCamera", { position: [2, 1.2, 3], target: [0, 0, 0], projection: "orthographic" });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const d = await panelCall(p, "a", "diagnostics");
    const atProbes = await calls(p);
    const failed = Object.entries(d.probes ?? {}).filter(([, probe]) => probe.ok !== true);
    if (d.drawsIn !== "profile" || failed.length || atProbes.some((c) => c.endsWith("ortho"))) throw new Error(`persp-only, orthographic first: ${JSON.stringify({ probes: d.probes, atProbes })}`);
    const ortho = await capture(p, "a", size);
    const notes = (await panelCall(p, "a", "features")).filter((row) => row.key === "note").map((row) => row.words);
    const orthoCalls = await calls(p);
    await panelCall(p, "a", "setCamera", { projection: "perspective" });
    // the panel's own frame after the move calls renderFrame; the capture after it calls only the capture hook
    await calls(p);
    const persp = await capture(p, "a", size);
    const perspCalls = await calls(p);
    const want = ["Orthographic: the look's post pass is off"];
    if (JSON.stringify(ortho.words) !== JSON.stringify(want) || JSON.stringify(notes) !== JSON.stringify(want) || orthoCalls.length || persp.words.length || JSON.stringify(perspCalls) !== '["capture:persp"]') {
      throw new Error(`persp-only, orthographic first: ${JSON.stringify({ ortho: ortho.words, notes, orthoCalls, persp: persp.words, perspCalls })}`);
    }
    ok(`a look whose post pass and capture take perspective cameras only, placed while the panel is orthographic: every probe passes, called with the perspective camera (${atProbes.join(", ")}); in orthographic the capture says "${want[0]}", and in perspective it is the look's own capture`);
    clean(p, "persp-only, orthographic first");
    await p.close();
  }

  // a renderFrame that ignores the output target fails the frame probe, but a capture through the profile's own hook is
  // graded: it says nothing of the plain render
  {
    const p = await freshPage();
    await open(p, { entryUrl: "/__harness/profiles/canvas-frame-capture/index.js", clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const d = await panelCall(p, "a", "diagnostics");
    await calls(p);
    const shot = await capture(p, "a", size);
    const used = await calls(p);
    const row = (await panelCall(p, "a", "features")).find((r) => r.key === "capture").words;
    if (d.probes?.frame.ok !== false || d.probes.capture.ok !== true || JSON.stringify(used) !== '["capture:persp"]' || shot.words.length || row !== "Capture: from the profile") {
      throw new Error(`canvas-frame-capture: ${JSON.stringify({ probes: d.probes, used, words: shot.words, row })}`);
    }
    ok(`a renderFrame that fails the frame probe beside a capture hook that passes its probe: captures come from the hook and say nothing ("${row}")`);
    clean(p, "canvas-frame-capture");
    await p.close();
  }

  // a model placed while the panel's canvas has no size (a hidden container): setModels resolves, the probes wait, and
  // run once the canvas shows; for a borrowed renderer (the fake) and for the pixels-only form
  for (const [entryUrl, what] of [
    [FAKE, "the fake profile"],
    [PIXELS, "the pixels-only form"],
  ]) {
    const p = await freshPage();
    await p.evaluate(() => (document.getElementById("a").style.display = "none"));
    await open(p, { entryUrl, clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box }]);
    const hidden = await panelCall(p, "a", "diagnostics");
    if (hidden.drawsIn !== "profile" || hidden.probes !== null || hidden.words.length) throw new Error(`${what}, hidden: ${JSON.stringify(hidden)}`);
    const unsized = await p.evaluate(() => window.harness.panels.a.capture({ width: 64, height: 64 }).then(() => "captured", (e) => e.message));
    if (!/no size/.test(unsized)) throw new Error(`${what}, a capture while the canvas has no size: ${unsized}`);
    await p.evaluate(() => (document.getElementById("a").style.display = ""));
    await p.waitForFunction(() => window.harness.panels.a.diagnostics().probes !== null);
    await panelCall(p, "a", "settle");
    const shown = await panelCall(p, "a", "diagnostics");
    const clipping = entryUrl === FAKE ? true : null;
    if (shown.drawsIn !== "profile" || shown.probes.draw.ok !== true || shown.probes.clipping.ok !== clipping) throw new Error(`${what}, shown: ${JSON.stringify(shown)}`);
    await notBlank((await capture(p, "a", { width: 640, height: 480 })).png, `${what}, hidden then shown`);
    ok(`${what}: setModels while the canvas has no size resolves with the probes waiting, and a capture says the panel has no size; once the canvas shows they run and pass, and the look draws`);
    clean(p, `${what}, hidden`);
    await p.close();
  }

  // a clipping probe that cannot measure cannot tell: box.glb flattened to a plank seen edge-on shows only within the
  // line's band at the probe's size. The section stays in the look, and the panel probes again on its next model (the
  // box, seen from the same side) or its first section (the plank, seen face-on)
  const edgeOn = { position: [3.4, 0, 0], target: [0, 0, 0] };
  for (const [what, next] of [
    ["the next model", (p) => setModels(p, "a", [{ id: "box", url: urls.box }])],
    [
      "the first section",
      async (p) => {
        await panelCall(p, "a", "setCamera", { position: [0, 0, 3.4], target: [0, 0, 0] });
        if ((await panelCall(p, "a", "diagnostics")).probes.clipping.ok !== null) throw new Error("a camera move probed again");
        await panelCall(p, "a", "setClipping", CUT, { caps: true });
      },
    ],
  ]) {
    const p = await freshPage();
    await open(p, { entryUrl: FAKE, clock: 0 });
    await panelCall(p, "a", "setCamera", edgeOn);
    await setModels(p, "a", [{ id: "plank", url: urls.plank }]);
    const untold = (await panelCall(p, "a", "diagnostics")).probes;
    if (untold?.draw.ok !== true || JSON.stringify(untold.clipping) !== JSON.stringify({ ok: null, words: null })) throw new Error(`the plank edge-on: ${JSON.stringify(untold)}`);
    await next(p);
    const d = await panelCall(p, "a", "diagnostics");
    if (JSON.stringify(d.probes.clipping) !== JSON.stringify({ ok: true, words: null }) || (d.section && d.section.shows !== "look")) throw new Error(`the plank, then ${what}: ${JSON.stringify(d)}`);
    ok(`a clipping probe that cannot measure (box.glb flattened to a plank, edge-on) cannot tell (ok null), and the panel probes again on ${what}: it passes`);
    clean(p, `clipping untold, ${what}`);
    await p.close();
  }
}

// ---- Spiffa's own checks

async function selfTest() {
  const dir = fixtures();
  for (const name of ["factory-min", "factory-classic", "instance", "pixels", "default-export", "no-three", "other-revision", "grain", "gpu-error"]) {
    served.set(`profiles/${name}/index.js`, () => bundle(join(TESTS, "profiles", name, "index.js")));
  }
  // the fake profile as its build leaves it, in tests/out/profiles/fake/
  const fake = buildProfile("fake");
  served.set("profiles/fake/index.js", () => fake.then((file) => readFileSync(file)));
  // modules made for one check, each bundled with its own three
  const inline = (contents) => () =>
    build({ stdin: { contents, resolveDir: TESTS }, bundle: true, format: "esm", write: false, logLevel: "warning" }).then((out) =>
      Buffer.from(out.outputFiles[0].contents),
    );
  // a renderer factory that does one thing to its renderer: blind makes it draw nothing; init-throws makes the panel's
  // init() throw and notes its disposal; the frame modules add a renderFrame
  const tweaked = (tweak, exports = "") =>
    inline(`import * as THREE from "three/webgpu";
export { THREE };
export async function createRenderer(canvas) {
  const renderer = new THREE.WebGPURenderer({ canvas });
  await renderer.init();
  ${tweak}
  return renderer;
}
${exports}`);
  served.set("profiles/blind/index.js", tweaked("renderer.render = () => {};"));
  // renderFrame that draws the canvas whatever target it is given
  served.set("profiles/canvas-frame/index.js", tweaked("", "export function renderFrame({ renderer, scene, camera }) { renderer.render(scene, camera); }"));
  // an async renderFrame that draws in the task Spiffa called it in, and one that waits for a later task after drawing
  served.set(
    "profiles/async-frame/index.js",
    tweaked("", "export async function renderFrame({ renderer, scene, camera }, target) { await null; renderer.setOutputRenderTarget(target ?? null); renderer.render(scene, camera); }"),
  );
  served.set(
    "profiles/late-frame/index.js",
    tweaked(
      "",
      "export async function renderFrame({ renderer, scene, camera }, target) { renderer.setOutputRenderTarget(target ?? null); renderer.render(scene, camera); await new Promise((r) => setTimeout(r, 0)); }",
    ),
  );
  // a pickLod that takes the far file where the model's projected height is under a hundredth of the picture's, by the
  // size Spiffa measures (as a game's look may)
  served.set(
    "profiles/lod-size/index.js",
    tweaked("", "export const pickLod = ({ roles, pixelHeight, viewportHeight }) => (roles.includes('lod:far') && pixelHeight < 0.01 * viewportHeight ? 'lod:far' : 'model');"),
  );
  // three's stock film() over its pass(), as a look takes them: grain from three's time, new on every pixel in each
  // frame of the renderer's own loop
  served.set(
    "profiles/film-frame/index.js",
    tweaked(
      "",
      `import { pass } from "three/tsl";
import { film } from "three/addons/tsl/display/FilmNode.js";
let made;
export function renderFrame({ renderer, scene, camera }, target) {
  if (made?.scene !== scene || made?.camera !== camera) made = { scene, camera, pipeline: new THREE.RenderPipeline(renderer, film(pass(scene, camera).getTextureNode())) };
  renderer.setOutputRenderTarget(target ?? null);
  made.pipeline.render();
}`,
    ),
  );
  // a look whose post pass and capture take perspective cameras only (as a game's look may), noting the cameras they are given
  const noted = `window.__calls ??= [];
const kind = (camera) => (camera.isOrthographicCamera ? "ortho" : "persp");`;
  served.set(
    "profiles/persp-only/index.js",
    tweaked(
      "",
      `${noted}
export function renderFrame({ renderer, scene, camera }, target) {
  window.__calls.push("frame:" + kind(camera));
  if (camera.isOrthographicCamera) throw new Error("this post pass takes a PerspectiveCamera");
  renderer.setOutputRenderTarget(target ?? null);
  renderer.render(scene, camera);
  renderer.setOutputRenderTarget(null);
}
export function capture(ctx, { width, height }) {
  window.__calls.push("capture:" + kind(ctx.camera));
  if (ctx.camera.isOrthographicCamera) throw new Error("perspective only");
  return new ImageData(new Uint8ClampedArray(width * height * 4).fill(200), width, height);
}`,
    ),
  );
  // a renderFrame that draws the canvas whatever target it is given, beside a capture hook
  served.set(
    "profiles/canvas-frame-capture/index.js",
    tweaked(
      "",
      `${noted}
export function renderFrame({ renderer, scene, camera }) { renderer.render(scene, camera); }
export function capture(ctx, { width, height }) {
  window.__calls.push("capture:" + kind(ctx.camera));
  return new ImageData(new Uint8ClampedArray(width * height * 4).fill(200), width, height);
}`,
    ),
  );
  // a renderFrame that draws nothing, and one that throws (a post pass that does not compile on this device)
  served.set("profiles/frame-empty/index.js", tweaked("", "export function renderFrame() {}"));
  served.set("profiles/frame-throws/index.js", tweaked("", 'export function renderFrame() { throw new Error("the post pass did not compile"); }'));
  served.set(
    "profiles/init-throws/index.js",
    tweaked(`const dispose = renderer.dispose.bind(renderer);
  renderer.dispose = () => { (window.freed ??= []).push("renderer"); return dispose(); };
  renderer.init = async () => { throw new Error("no device here"); };`),
  );
  // a factory whose result is no renderer, but something it made that has a dispose()
  served.set(
    "profiles/no-renderer/index.js",
    inline(`import * as THREE from "three/webgpu";
export { THREE };
export function createRenderer() { return { dispose() { (window.freed ??= []).push("made"); } }; }`),
  );
  // pictures that are always blank, drawn on the panel's canvas through a 2D context
  served.set(
    "profiles/pixels-blank/index.js",
    inline(`import * as THREE from "three/webgpu";
export { THREE };
export function render(scene, camera, size) { const canvas = new OffscreenCanvas(size.width, size.height); canvas.getContext("2d"); return canvas; }`),
  );
  // a renderer handed over whose init() fails
  served.set(
    "profiles/instance-init-throws/index.js",
    inline(`import * as THREE from "three/webgpu";
export { THREE };
export const renderer = new THREE.WebGPURenderer();
renderer.init = async () => { throw new Error("no device here"); };`),
  );
  // classic three's WebGLRenderer, which takes a webgl2 context on the panel's canvas, drawing nothing
  served.set(
    "profiles/classic-blind/index.js",
    inline(`import * as THREE from "three";
export { THREE };
export function createRenderer(canvas) { const renderer = new THREE.WebGLRenderer({ canvas }); renderer.render = () => {}; return renderer; }`),
  );

  const urls = {};
  for (const name of ["box", "parts-v1", "parts-v2", "names", "skinned", "rig", "rig-noclip", "textured"]) urls[name] = await upload(join(dir, `${name}.glb`));
  urls.ktx2 = await upload(KTX2_GLB);
  urls.posed = await upload(SKINNED_GLB ?? join(dir, "rig.glb"));
  // a model with nothing to draw (one empty node), and a file with no scene at all
  for (const [name, json] of [
    ["empty", { asset: { version: "2.0" }, scene: 0, scenes: [{ nodes: [0] }], nodes: [{ name: "empty" }] }],
    ["sceneless", { asset: { version: "2.0" } }],
  ]) {
    writeFileSync(join(dir, `${name}.glb`), glb(json));
    urls[name] = await upload(join(dir, `${name}.glb`));
  }
  // box.glb flattened along z by its node's scale: seen edge-on from +X it is a line about a pixel wide at 64 x 64
  {
    const bytes = readFileSync(join(dir, "box.glb"));
    const jsonLength = bytes.readUInt32LE(12);
    const json = JSON.parse(bytes.subarray(20, 20 + jsonLength).toString());
    const bin = bytes.subarray(28 + jsonLength, 28 + jsonLength + bytes.readUInt32LE(20 + jsonLength));
    json.nodes[0].scale = [1, 1, 0.025];
    writeFileSync(join(dir, "plank.glb"), glb(json, bin));
    urls.plank = await upload(join(dir, "plank.glb"));
  }
  const size = { width: 640, height: 480 };

  // Spiffa's defaults on box.glb, parts-v1.glb and names.glb
  const page = await freshPage();
  await open(page, { clock: 0 });
  for (const name of ["box", "parts-v1", "names"]) {
    const [info] = await setModels(page, "a", [{ id: name, url: urls[name] }]);
    const one = await capture(page, "a", size);
    const two = await capture(page, "a", size);
    const png = await notBlank(one.png, name);
    if (png.width !== 640 || png.height !== 480) throw new Error(`${name}: the capture is ${png.width}x${png.height}`);
    if (!one.png.equals(two.png)) throw new Error(`${name}: two captures with the clock held differ`);
    const center = info.bounds.min.map((v, i) => (v + info.bounds.max[i]) / 2);
    const [at] = await panelCall(page, "a", "project", [center]);
    if (Math.abs(at.x - 320) > 1 || Math.abs(at.y - 240) > 1 || !at.visible) throw new Error(`${name}: the centre projects to ${JSON.stringify(at)}`);
    ok(`Spiffa's defaults, ${name}.glb: a 640x480 PNG, not blank (spread ${png.spread.toFixed(1)}), byte-identical twice; its centre at (${at.x.toFixed(1)}, ${at.y.toFixed(1)}), visible`);
    if (name === "box") {
      // box.glb's base colour is 0.8: the neutral light (defaults.js NEUTRAL_INTENSITY) leaves under 1 % of its opaque
      // pixels clipped at 255, and the capture keeps its edges' colour (readback.js readTarget, straight alpha)
      const seen = lightAndEdges(await rgba(one.png));
      if (!(seen.clipped < seen.opaque / 100) || !(seen.edges > 100) || !(seen.edgeColour >= 0.9)) throw new Error(`box.glb under the neutral light: ${JSON.stringify(seen)}`);
      ok(
        `box.glb under the neutral light: ${seen.clipped} of ${seen.opaque} opaque pixels at 255; its ${seen.edges} edge pixels keep ${seen.edgeColour.toFixed(3)} of their opaque neighbour's colour at a mean alpha of ${seen.edgeAlpha.toFixed(3)}`,
      );
    }
    if (name === "names") {
      const nodes = info.meshes.map((m) => m.node);
      const want = statsNodes(join(dir, "names.glb"));
      if (JSON.stringify(nodes) !== JSON.stringify(want)) throw new Error(`names.glb: ModelInfo's nodes ${JSON.stringify(nodes)}, the stats' ${JSON.stringify(want)}`);
      const unstamped = await page.evaluate(() => {
        const missing = [];
        for (const root of window.harness.panels.a.objects().roots) root.traverse((o) => o.isMesh && o.userData.spiffaNode === undefined && missing.push(o.name));
        return missing;
      });
      if (unstamped.length) throw new Error(`names.glb: meshes without userData.spiffaNode: ${unstamped.join(", ")}`);
      ok(`names.glb: ModelInfo's nodes are the stats' (${nodes.join(", ")}), and every mesh carries its node path`);
    }
  }
  await setModels(page, "a", [{ id: "skinned", url: urls.skinned }]);
  const rest = await capture(page, "a", size);
  await panelCall(page, "a", "setPose", { morphs: { flare: 1 } });
  const flared = await capture(page, "a", size);
  await panelCall(page, "a", "setPose", {});
  const back = await capture(page, "a", size);
  if (rest.png.equals(flared.png) || !rest.png.equals(back.png)) throw new Error("skinned.glb: the morph pose did not show, or the rest pose did not come back");
  ok("skinned.glb: setPose with the morph flare at 1 changes the picture, and the rest pose gives the first picture back");
  await setModels(page, "a", [{ id: "ktx2", url: urls.ktx2 }]);
  const ktx2 = await notBlank((await capture(page, "a", size)).png, basename(KTX2_GLB));
  ok(`${basename(KTX2_GLB)} (meshopt and KTX2) loads and draws (spread ${ktx2.spread.toFixed(1)})`);
  // a loaded file stays while a placed model uses it, and is freed once none does (the viewer switches versions so)
  await setModels(page, "a", [{ id: "box", url: urls.box }]);
  await page.evaluate(() => {
    window.freedGeometry = 0;
    for (const root of window.harness.panels.a.objects().roots) root.traverse((o) => o.geometry?.addEventListener("dispose", () => window.freedGeometry++));
  });
  await setModels(page, "a", [{ id: "box", url: urls.box }]);
  const kept = await page.evaluate(() => window.freedGeometry);
  await setModels(page, "a", [{ id: "parts", url: urls["parts-v1"] }]);
  const freed = await page.evaluate(() => window.freedGeometry);
  if (kept !== 0 || freed === 0) throw new Error(`box.glb's geometry was freed ${kept} times while placed and ${freed} times once parts-v1 replaced it`);
  ok("box.glb placed again keeps its loaded file; once parts-v1 replaces it, box.glb's geometry is freed");
  clean(page, "Spiffa's defaults");
  await page.close();

  // a fixture's panel on parts-v1, settled with the clock held
  const fixturePanel = async (name, options = {}) => {
    const p = await freshPage();
    const opened = await open(p, { entryUrl: `/__harness/profiles/${name}/index.js`, clock: 0, ...options });
    await setModels(p, options.on ?? "a", [{ id: "parts", url: urls["parts-v1"] }]);
    await panelCall(p, options.on ?? "a", "settle");
    return { page: p, opened, diagnostics: await panelCall(p, options.on ?? "a", "diagnostics"), features: await panelCall(p, options.on ?? "a", "features") };
  };
  const drawn = async (p, what, on = "a") => notBlank((await capture(p, on, size)).png, what);

  {
    const { page: p, diagnostics: d, features } = await fixturePanel("factory-min");
    if (d.drawsIn !== "profile" || d.renderer.kind !== "factory" || !d.rehomed || d.probes?.draw.ok !== true) throw new Error(`factory-min: ${JSON.stringify(d)}`);
    if (!features.some((r) => r.words === "Stage: Spiffa's neutral light")) throw new Error(`factory-min: ${JSON.stringify(features)}`);
    const png = await drawn(p, "factory-min");
    ok(`factory-min draws parts-v1 through its own renderer, rehomed into its THREE, with Spiffa's neutral light; the draw probe passes (spread ${png.spread.toFixed(1)})`);
    clean(p, "factory-min");
    await p.close();
  }
  {
    const { page: p, diagnostics: d } = await fixturePanel("factory-classic");
    if (d.drawsIn !== "profile" || !d.renderer.classic || d.probes?.draw.ok !== true) throw new Error(`factory-classic: ${JSON.stringify(d)}`);
    const png = await drawn(p, "factory-classic");
    ok(`factory-classic draws through a classic WebGLRenderer, rehomed into its three (spread ${png.spread.toFixed(1)})`);
    clean(p, "factory-classic");
    await p.close();
  }
  {
    const { page: p, diagnostics: d } = await fixturePanel("pixels");
    if (d.drawsIn !== "profile" || d.renderer.kind !== "pixels" || d.probes?.draw.ok !== true) throw new Error(`pixels: ${JSON.stringify(d)}`);
    const shot = await capture(p, "a", size);
    const png = await notBlank(shot.png, "pixels");
    if (png.width !== 640 || shot.got.width !== 320 || shot.got.height !== 240) throw new Error(`pixels: asked 640x480, got ${JSON.stringify(shot.got)} in a ${png.width}x${png.height} PNG`);
    const panel = await pngInfo(await p.locator("#a").screenshot());
    if (!(panel.spread > BLANK)) throw new Error("pixels: the panel is blank");
    // its picture is the look itself: no post pass is missing from it, its frame and its captures are its pictures
    const rows = Object.fromEntries((await panelCall(p, "a", "features")).map((row) => [row.key, row.words]));
    if (shot.words.length || rows.capture !== "Capture: the profile's pictures (render)" || rows.frame !== "Frame: the profile's pictures (render)") {
      throw new Error(`pixels: the capture says ${JSON.stringify(shot.words)}, the popover ${JSON.stringify(rows)}`);
    }
    // each frame's ImageBitmap is closed once it is drawn
    const closed = await p.evaluate(async () => {
      const close = ImageBitmap.prototype.close;
      let count = 0;
      ImageBitmap.prototype.close = function () {
        count++;
        return close.call(this);
      };
      try {
        for (let i = 0; i < 3; i++) await window.harness.panels.a.render();
      } finally {
        ImageBitmap.prototype.close = close;
      }
      return count;
    });
    if (closed !== 3) throw new Error(`pixels: ${closed} of 3 frames' bitmaps were closed`);
    ok(`pixels draws through render(scene, camera, size): its 320x240 picture is scaled into the panel and into a 640x480 capture, which says nothing of a post pass; each frame's bitmap is closed once drawn`);
    // in orthographic it gets the orthographic camera itself: nothing of its look is off, and nothing says so
    const persp = await panelCall(p, "a", "getCamera");
    await panelCall(p, "a", "setCamera", { ...persp, projection: "orthographic" });
    const orthoShot = await capture(p, "a", size);
    const orthoNotes = (await panelCall(p, "a", "features")).filter((row) => row.key === "note").map((row) => row.words);
    await notBlank(orthoShot.png, "pixels, orthographic");
    if (orthoShot.words.length || orthoNotes.length || orthoShot.png.equals(shot.png)) throw new Error(`pixels, orthographic: the capture says ${JSON.stringify(orthoShot.words)}, the notes ${JSON.stringify(orthoNotes)}`);
    await panelCall(p, "a", "setCamera", persp);
    ok(`pixels: its popover says "${rows.frame}" and "${rows.capture}"; in orthographic it draws with the orthographic camera, and neither its capture nor its notes say the look's post pass is off`);
    // it keeps its render call to itself: the kit's layers are off, with words
    await panelCall(p, "a", "setGhost", { id: "ghost", url: urls["parts-v2"] });
    await panelCall(p, "a", "setWireOver", true);
    const layered = await capture(p, "a", size);
    const layersRow = (await panelCall(p, "a", "features")).find((row) => row.key === "layers").words;
    if (!layered.png.equals(shot.png) || layersRow !== `Ghost and wireframe over the look: off (${PICTURES})`) {
      throw new Error(`pixels with layers asked for: the capture ${layered.png.equals(shot.png) ? "is" : "is not"} the same; the popover "${layersRow}"`);
    }
    ok(`pixels: a ghost and the wireframe over the look stay off ("This look hands back finished pictures: switch to Three.js")`);
    // an override view draws on Spiffa's own renderer, on its canvas in the panel's place
    await panelCall(p, "a", "setOverride", "normals");
    const normals = await capture(p, "a", size);
    await notBlank(normals.png, "pixels, normals");
    const placed = await p.evaluate(() => ({ hidden: document.getElementById("a").hidden, over: document.querySelector("#a + canvas")?.hidden === false }));
    if (normals.png.equals(shot.png) || !placed.hidden || !placed.over) throw new Error(`pixels, normals: ${JSON.stringify(placed)}`);
    ok("pixels: an override view draws on Spiffa's own renderer, on its canvas in the panel's place");
    // its section draws on clay, with its words
    await panelCall(p, "a", "setOverride", "none");
    await panelCall(p, "a", "setClipping", CUT, { caps: true });
    const sectioned = await capture(p, "a", size);
    const sectionRow = (await panelCall(p, "a", "features")).find((row) => row.key === "section").words;
    const pd = await panelCall(p, "a", "diagnostics");
    if (pd.section?.shows !== "clay" || !sectioned.words.includes(PICTURES) || sectionRow !== SECTIONS_ON_CLAY) {
      throw new Error(`pixels, a section: ${JSON.stringify({ section: pd.section, words: sectioned.words, sectionRow })}`);
    }
    ok(`pixels: a section draws on clay ("${PICTURES}"; the popover's row "${SECTIONS_ON_CLAY}")`);
    clean(p, "pixels");
    await p.close();
  }
  {
    const { page: p, diagnostics: d } = await fixturePanel("instance");
    if (d.drawsIn !== "profile" || d.renderer.kind !== "instance") throw new Error(`instance: ${JSON.stringify(d)}`);
    await drawn(p, "instance");
    const second = await open(p, { on: "b", entryUrl: "/__harness/profiles/instance/index.js" });
    if (second.diagnostics.drawsIn !== "three" || !second.diagnostics.words.includes("This profile hands over one renderer: one panel")) {
      throw new Error(`instance, a second panel: ${JSON.stringify(second.diagnostics)}`);
    }
    await setModels(p, "b", [{ id: "parts", url: urls["parts-v1"] }]);
    await drawn(p, "instance, the second panel", "b");
    ok(`instance draws one panel; a second panel draws in Three.js: "This profile hands over one renderer: one panel"`);
    clean(p, "instance");
    await p.close();
  }
  {
    const p = await freshPage();
    const words = "This profile failed to start: Spiffa draws in Three.js: no device here";
    const panels = [];
    for (const on of ["a", "b"]) panels.push((await open(p, { on, entryUrl: "/__harness/profiles/instance-init-throws/index.js" })).diagnostics);
    for (const d of panels) if (d.drawsIn !== "three" || !d.words.includes(words)) throw new Error(`instance-init-throws: ${JSON.stringify(panels)}`);
    ok(`a renderer handed over whose init() fails gives its claim back: a second panel tries it again ("${words}")`);
    clean(p, "instance-init-throws");
    await p.close();
  }
  {
    const { page: p, diagnostics: d } = await fixturePanel("other-revision");
    if (d.drawsIn !== "profile" || !d.rehomed || d.revision !== "186" || d.probes?.draw.ok !== true) throw new Error(`other-revision: ${JSON.stringify(d)}`);
    await drawn(p, "other-revision");
    ok("other-revision (three 0.186.1) draws in its own look, rehomed into its r186 THREE");
    clean(p, "other-revision");
    await p.close();
  }
  {
    const { page: p, diagnostics: d } = await fixturePanel("no-three");
    if (d.drawsIn !== "profile" || d.rehomed || d.probes?.draw.ok !== true) throw new Error(`no-three: ${JSON.stringify(d)}`);
    await drawn(p, "no-three");
    ok("no-three (r187, no THREE export) draws Spiffa's objects as they are");
    clean(p, "no-three");
    await p.close();
  }
  {
    const p = await freshPage();
    const alone = await open(p, { entryUrl: "/__harness/profiles/default-export/index.js" });
    if (alone.diagnostics.drawsIn !== "three" || alone.why !== "No createRenderer, renderer or render export in this module") throw new Error(`default-export alone: ${JSON.stringify(alone)}`);
    const mapped = await open(p, { on: "b", entryUrl: "/__harness/profiles/default-export/index.js", names: { createRenderer: "default" } });
    if (mapped.diagnostics.drawsIn !== "profile") throw new Error(`default-export mapped: ${JSON.stringify(mapped.diagnostics)}`);
    ok("default-export draws only with --export createRenderer=default; alone it draws in Three.js with its words");
    clean(p, "default-export");
    await p.close();
  }
  {
    // the fake's own handler and the panel's note the loss in one list
    const { page: p } = await fixturePanel("fake");
    const heard = await p.evaluate(() => {
      window.harness.lost.length = 0;
      window.__fakeLost = window.harness.lost;
      window.__fakeLoseDevice();
      return window.harness.lost.map((x) => x.who ?? `panel ${x.on}: ${x.info.message}`);
    });
    if (JSON.stringify(heard) !== JSON.stringify(["fake", "panel a: The fake profile's device was lost"])) throw new Error(`a lost device was heard by ${JSON.stringify(heard)}`);
    ok("a lost device (window.__fakeLoseDevice()): the profile's own onDeviceLost handler runs first, then the panel's onLost");
    clean(p, "loss");
    await p.close();
  }

  await kit(urls, fixturePanel);
  await hits(urls);
  // the fake look with a poseModel that notes each call in window.__poseCalls and sets HatOff to 1
  served.set(
    "profiles/fake-rules/index.js",
    inline(`export * from "./profiles/fake/index.js";
export function poseModel(root, options) {
  (window.__poseCalls ??= []).push(options);
  root.traverse((o) => {
    const i = o.morphTargetDictionary?.HatOff;
    if (i !== undefined) o.morphTargetInfluences[i] = 1;
  });
}`),
  );
  await rig(urls, "/__harness/profiles/fake-rules/index.js");
  // the fake profile without createStand and ruledMorphs (an older build's stand-in)
  served.set("profiles/fake-profile-older/index.js", () => bundle(join(TESTS, "fixtures", "fake-profile-older", "index.js")));
  await kitAdditions(urls, "/__harness/profiles/fake-profile-older/index.js");
  await sections(urls);
  await probeCases(urls);

  {
    // nothing to draw: pickLod is asked with the model's size unknown, and the probes wait for a model with something
    // to draw, so the look stays
    const p = await freshPage();
    await open(p, { entryUrl: "/__harness/profiles/fake/index.js", clock: 0 });
    const [empty] = await setModels(p, "a", [{ id: "empty", url: urls.empty, lod: "game" }]);
    const d = await panelCall(p, "a", "diagnostics");
    if (empty.meshes.length || empty.bounds !== null || d.drawsIn !== "profile" || d.probes !== null || d.lod?.role !== "model") throw new Error(`empty.glb: ${JSON.stringify({ empty, d })}`);
    const [sceneless] = await setModels(p, "a", [{ id: "sceneless", url: urls.sceneless, lod: "game" }]);
    if (sceneless.meshes.length || sceneless.bounds !== null) throw new Error(`sceneless.glb: ${JSON.stringify(sceneless)}`);
    ok("a model with nothing to draw and a file with no scene, placed with lod 'game': no bounds, pickLod chooses, and the look stays until a model can be probed");
    clean(p, "empty models");
    await p.close();
  }

  {
    // pickLod is asked about one measure, the bounding sphere of the version's model file (box.glb, a 1 m cube: radius
    // √3 / 2 about its middle), whichever file is drawn: here the far file is the 1.7 m figure, bigger than the model,
    // so a measure of the file drawn chose the far file and then the model again, frame after frame. The choice changes
    // at about 347 m, which the search for it reaches (it searched to 100 m)
    const p = await freshPage();
    await open(p, { entryUrl: "/__harness/profiles/lod-size/index.js", clock: 0 });
    await setModels(p, "a", [{ id: "box", url: urls.box, files: { model: urls.box, "lod:far": urls["parts-v1"] }, lod: "game" }]);
    const farAt = Math.sqrt(3) / 2 / (0.01 * Math.tan((28 * Math.PI) / 360));
    const seen = [];
    for (const [distance, role] of [
      [250, "model"],
      [farAt - 1, "model"],
      [farAt + 1, "lod:far"],
      [600, "lod:far"],
    ]) {
      await panelCall(p, "a", "setCamera", { position: [0, 0, distance], target: [0, 0, 0] });
      // three frames: a choice measured on the file drawn would change between them
      const lods = [];
      for (let frame = 0; frame < 3; frame++) {
        await panelCall(p, "a", "settle");
        lods.push((await panelCall(p, "a", "diagnostics")).lod);
      }
      seen.push({ distance, lods });
      if (lods.some((lod) => lod?.role !== role || !(Math.abs(lod.farAt - farAt) < 0.01) || lod.next !== "lod:far")) throw new Error(`pickLod by size: ${JSON.stringify(seen)}`);
    }
    ok(`pickLod by the model's size is asked about the bounding sphere of the version's model file, whichever file is drawn: the choice holds frame after frame, and leaves the model for the far file (next) at ${farAt.toFixed(1)} m`);
    clean(p, "pickLod by size");
    await p.close();
  }
  {
    const { page: p, diagnostics: d } = await fixturePanel("blind");
    if (d.drawsIn !== "three" || d.probes !== null || !d.words.includes(CANNOT_DRAW)) throw new Error(`blind: ${JSON.stringify(d)}`);
    await drawn(p, "blind, in Three.js");
    ok(`a look that draws nothing fails the draw probe and the panel draws in Three.js: "${CANNOT_DRAW}"`);
    clean(p, "blind");
    await p.close();
  }
  // a renderFrame that fails the frame probe by drawing nothing or by throwing fails the draw probe too, which then
  // draws the look on its canvas as the panel would: the panel draws in Three.js, never a blank canvas
  for (const [name, what] of [
    ["frame-empty", "a renderFrame that draws nothing"],
    ["frame-throws", "a renderFrame that throws"],
  ]) {
    const { page: p, diagnostics: d } = await fixturePanel(name);
    if (d.drawsIn !== "three" || !d.words.includes(CANNOT_DRAW)) throw new Error(`${name}: ${JSON.stringify(d)}`);
    await drawn(p, `${name}, in Three.js`);
    const shown = await pngInfo(await p.locator("#a + canvas").screenshot());
    if (!(shown.spread > BLANK) || !(await p.locator("#a").evaluate((c) => c.hidden))) throw new Error(`${name}: the fresh canvas does not show the model in place of the panel's`);
    ok(`${what} fails the frame probe and the draw probe, and the panel draws in Three.js on a fresh canvas: "${CANNOT_DRAW}"`);
    clean(p, name);
    await p.close();
  }

  // looks whose frame cannot be graded still draw: only their captures fall back to the plain render
  for (const [name, what, path] of [
    ["canvas-frame", "a renderFrame that ignores the output target", "reads it on the canvas"],
    ["late-frame", "an async renderFrame that waits for a later task after its last draw", "reads the plain render in its place"],
  ]) {
    const { page: p, diagnostics: d } = await fixturePanel(name);
    if (d.drawsIn !== "profile" || d.probes?.draw.ok !== true || d.probes?.frame.ok !== false) throw new Error(`${name}: ${JSON.stringify(d)}`);
    const shot = await capture(p, "a", size);
    await notBlank(shot.png, name);
    if (!shot.words.includes(NOT_GRADED)) throw new Error(`${name}: the capture says ${JSON.stringify(shot.words)}`);
    ok(`${what} still draws the look (the draw probe ${path}); its captures say "${NOT_GRADED}"`);
    clean(p, name);
    await p.close();
  }
  {
    const { page: p, diagnostics: d } = await fixturePanel("async-frame");
    if (d.drawsIn !== "profile" || d.probes?.frame.ok !== true) throw new Error(`async-frame: ${JSON.stringify(d)}`);
    const shot = await capture(p, "a", size);
    await notBlank(shot.png, "async-frame");
    if (shot.words.length) throw new Error(`async-frame: the capture says ${JSON.stringify(shot.words)}`);
    ok("an async renderFrame that draws in the task Spiffa called it in passes the frame probe, and its captures are graded");
    clean(p, "async-frame");
    await p.close();
  }
  // a look that changes with three's time passes the frame probe as it comes: its frame on the canvas and its frame into
  // the output target come in one frame of its renderer's loop, so they show one moment of its grain
  {
    const { page: p, diagnostics: d } = await fixturePanel("film-frame");
    if (d.drawsIn !== "profile" || d.probes?.draw.ok !== true || d.probes?.frame.ok !== true) throw new Error(`film-frame: ${JSON.stringify(d)}`);
    const shot = await capture(p, "a", size);
    await notBlank(shot.png, "film-frame");
    if (shot.words.length) throw new Error(`film-frame: the capture says ${JSON.stringify(shot.words)}`);
    ok("three's film() over its pass(), grain new on every pixel each frame of three's time, passes the frame probe as it comes, and its captures are graded");
    clean(p, "film-frame");
    await p.close();
  }
  // a look with fresh grain on every picture, backdrop and all (as a film-look pass seeds its grain per picture):
  // the probes judge above its noise floor. Its model passes the draw probe, its grain is not counted as the model (the
  // clipping probe passes and a section draws in the look), and its canvas and output target, which differ by their
  // grain alone, pass the frame probe
  {
    const { page: p, diagnostics: d } = await fixturePanel("grain");
    // every probe reads the look at its size, the frame probe's two output targets too
    const targets = await p.evaluate(() => [...new Set(window.__grainTargets)]);
    await panelCall(p, "a", "setClipping", CUT, { caps: true });
    const cut = await panelCall(p, "a", "diagnostics");
    const passed = ["draw", "clipping", "frame"].every((name) => d.probes?.[name].ok === true);
    if (d.drawsIn !== "profile" || !passed || cut.section?.shows !== "look" || targets.join() !== "64x64") {
      throw new Error(`grain: ${JSON.stringify({ probes: d.probes, section: cut.section, targets })}`);
    }
    const shot = await capture(p, "a", size);
    await notBlank(shot.png, "grain");
    if (shot.words.length) throw new Error(`grain: the capture says ${JSON.stringify(shot.words)}`);
    ok(
      "a look with fresh grain on every picture, backdrop and all, passes the draw, clipping and frame probes above its noise floor, each reading it at 64 x 64; a section draws in the look, and its captures are graded",
    );
    clean(p, "grain");
    await p.close();
  }
  // a panel made at a close-up camera (a hand or neck close-up, a shot after one, a named body view): the probes judge
  // the look at a framing of their own, the whole model in the picture from outside its bounds, so a model filling
  // the picture is not taken for a change of the whole picture under grain; the panel keeps the close-up camera it
  // was given, and draws in the look
  {
    const p = await freshPage();
    await open(p, { entryUrl: "/__harness/profiles/grain/index.js", clock: 0 });
    const [{ bounds }] = await setModels(p, "a", [{ id: "parts", url: urls["parts-v1"] }]);
    const center = bounds.min.map((v, i) => (v + bounds.max[i]) / 2);
    const radius = Math.hypot(...bounds.max.map((v, i) => v - bounds.min[i])) / 2;
    const face = [center[0], center[1], bounds.max[2]];
    const closeUp = { position: [face[0], face[1], face[2] + 0.05], target: face, fov: 28 };
    await open(p, { on: "b", entryUrl: "/__harness/profiles/grain/index.js", clock: 0 });
    await p.evaluate(() => (window.__grainCameras = []));
    await panelCall(p, "b", "setCamera", closeUp);
    await setModels(p, "b", [{ id: "parts", url: urls["parts-v1"] }]);
    await panelCall(p, "b", "settle");
    const d = await panelCall(p, "b", "diagnostics");
    const camera = await panelCall(p, "b", "getCamera");
    const probed = await p.evaluate(() => window.__grainCameras);
    const outside = probed.length > 0 && probed.every((at) => Math.hypot(...at.map((v, i) => v - center[i])) > radius * 1.5);
    const kept = camera.position.every((v, i) => Math.abs(v - closeUp.position[i]) < 1e-6) && camera.fov === closeUp.fov;
    if (d.drawsIn !== "profile" || d.probes?.draw.ok !== true || !outside || !kept) {
      throw new Error(`grain, close-up: ${JSON.stringify({ drawsIn: d.drawsIn, words: d.words, probes: d.probes, probed, radius, camera, closeUp })}`);
    }
    await drawn(p, "grain, close-up", "b");
    ok(`a panel made at a close-up camera 5 cm from parts-v1: the probes draw the look from outside the model's bounds (${probed.length} draws), the draw probe passes, and the panel keeps the close-up camera`);
    clean(p, "grain, close-up");
    await p.close();
  }
  // its grain alone, without the scene, is not a model: it fails the draw probe, and the panel draws in Three.js
  {
    const { page: p, diagnostics: d } = await fixturePanel("grain", { settings: { blind: true } });
    if (d.drawsIn !== "three" || !d.words.includes(CANNOT_DRAW)) throw new Error(`grain, blind: ${JSON.stringify(d)}`);
    await drawn(p, "grain, blind, in Three.js");
    ok(`a grain look that draws no models fails the draw probe on its grain alone, and the panel draws in Three.js: "${CANNOT_DRAW}"`);
    clean(p, "grain, blind");
    await p.close();
  }
  // grain too loud to see through: the draw, clipping and frame probes cannot tell, with their words, and the panel
  // keeps the look; a section draws in it
  {
    const { page: p, diagnostics: d } = await fixturePanel("grain", { settings: { grain: 0.3 } });
    await panelCall(p, "a", "setClipping", CUT, { caps: true });
    const cut = await panelCall(p, "a", "diagnostics");
    const untold = ["draw", "clipping", "frame"].every((name) => d.probes?.[name].ok === null && d.probes[name].words === NOISY);
    const row = (await panelCall(p, "a", "features")).find((r) => r.key === "section")?.words;
    if (d.drawsIn !== "profile" || !untold || cut.section?.shows !== "look" || row !== SECTIONS_UNCHECKED) {
      throw new Error(`grain, loud: ${JSON.stringify({ probes: d.probes, section: cut.section, row })}`);
    }
    await drawn(p, "grain, loud");
    ok(`a look whose grain is too loud to see through: the draw, clipping and frame probes cannot tell ("${NOISY}"), and the panel keeps the look, a section in it ("${SECTIONS_UNCHECKED}")`);
    clean(p, "grain, loud");
    await p.close();
  }

  // a profile that cannot start, or whose look cannot draw, gives way to Spiffa's own renderer on a fresh canvas after the
  // panel's (whose context the profile may hold), and Spiffa frees what the factory made
  {
    const { page: p, diagnostics: d } = await fixturePanel("pixels-blank");
    if (d.drawsIn !== "three" || !d.words.includes(CANNOT_DRAW)) throw new Error(`pixels-blank: ${JSON.stringify(d)}`);
    await drawn(p, "pixels-blank, in Three.js");
    const shown = await pngInfo(await p.locator("#a + canvas").screenshot());
    if (!(shown.spread > BLANK) || !(await p.locator("#a").evaluate((c) => c.hidden))) throw new Error("pixels-blank: the fresh canvas does not show the model in place of the panel's");
    ok("pictures that stay blank give way to Spiffa's renderer on a fresh canvas in place of the panel's, whose 2D context it cannot draw on");
    clean(p, "pixels-blank");
    await p.close();
  }
  for (const [name, words, made] of [
    ["init-throws", "This profile failed to start: Spiffa draws in Three.js: no device here", "renderer"],
    ["no-renderer", "This profile's createRenderer gave no renderer: Spiffa draws in Three.js", "made"],
  ]) {
    const { page: p, diagnostics: d } = await fixturePanel(name);
    if (d.drawsIn !== "three" || !d.words.includes(words)) throw new Error(`${name}: ${JSON.stringify(d)}`);
    const freedNow = await p.evaluate(() => window.freed ?? []);
    if (JSON.stringify(freedNow) !== JSON.stringify([made])) throw new Error(`${name}: what the factory made was freed as ${JSON.stringify(freedNow)}`);
    await drawn(p, `${name}, in Three.js`);
    ok(`${name}: the panel draws in Three.js ("${words}") and Spiffa disposed ${made === "renderer" ? "the renderer the factory made" : "what the factory made"}`);
    clean(p, name);
    await p.close();
  }

  // On WebGPU, Spiffa's one renderer draws all its canvases through a CanvasTarget each
  const gpu = await launchWebGPU();
  try {
    {
      const p = await freshPage(gpu);
      await p.evaluate(() => Object.assign(document.getElementById("b").style, { width: "320px", height: "240px" }));
      await open(p, { on: "a", clock: 0 });
      await open(p, { on: "b", clock: 0 });
      await setModels(p, "a", [{ id: "box", url: urls.box }]);
      // b draws last, so the shared renderer's canvas target is b's when a takes its capture
      await setModels(p, "b", [{ id: "parts", url: urls["parts-v1"] }]);
      const d = await panelCall(p, "a", "diagnostics");
      if (d.renderer.backend !== "WebGPU") throw new Error(`WebGPU: Spiffa's renderer runs on ${d.renderer.backend}`);
      await notBlank((await capture(p, "a", size)).png, "WebGPU, panel a");
      await panelCall(p, "b", "render");
      const sizes = await p.evaluate(() => ["a", "b"].map((id) => `${document.getElementById(id).width}x${document.getElementById(id).height}`));
      if (sizes.join(" ") !== "640x480 320x240") throw new Error(`WebGPU: after a capture of a the canvases are ${sizes.join(" and ")}`);
      ok("WebGPU: Spiffa's one renderer draws two canvases; a capture of one after the other drew leaves each at its own size");
      // b draws while a's capture waits for its pixels: the capture keeps Spiffa's renderer until it has put its state
      // back, so b's frame waits and neither canvas takes the other's size
      const during = await p.evaluate(async () => {
        const { harness } = window;
        const prototype = harness.three.WebGPURenderer.prototype;
        const read = prototype.readRenderTargetPixelsAsync;
        let other;
        prototype.readRenderTargetPixelsAsync = function (...args) {
          prototype.readRenderTargetPixelsAsync = read;
          other = harness.panels.b.render();
          return read.apply(this, args);
        };
        await harness.panels.a.capture({ width: 640, height: 480 });
        await other;
        return ["a", "b"].map((id) => `${document.getElementById(id).width}x${document.getElementById(id).height}`);
      });
      if (during.join(" ") !== "640x480 320x240") throw new Error(`WebGPU: after b drew during a's capture the canvases are ${during.join(" and ")}`);
      ok("WebGPU: a frame of one canvas during a capture of the other waits for the capture to put the renderer back; each canvas keeps its size");
      clean(p, "WebGPU, two canvases");
      await p.close();
    }
    {
      const p = await freshPage(gpu);
      await open(p, { entryUrl: "/__harness/profiles/classic-blind/index.js", clock: 0 });
      await setModels(p, "a", [{ id: "parts", url: urls["parts-v1"] }]);
      const d = await panelCall(p, "a", "diagnostics");
      if (d.drawsIn !== "three" || d.renderer.backend !== "WebGPU" || !d.words.includes(CANNOT_DRAW)) throw new Error(`WebGPU, classic-blind: ${JSON.stringify(d)}`);
      await notBlank((await capture(p, "a", size)).png, "WebGPU, classic-blind, in Three.js");
      await panelCall(p, "a", "render");
      // the headless shell's screenshots leave WebGPU canvases out, so the canvases' contexts say where Spiffa draws
      const held = await p.evaluate(() => {
        const panels = document.getElementById("a");
        const fresh = panels.nextElementSibling;
        return { hidden: panels.hidden, panels: !!panels.getContext("webgpu"), fresh: fresh?.id === "" && !!fresh.getContext("webgpu") };
      });
      if (JSON.stringify(held) !== JSON.stringify({ hidden: true, panels: false, fresh: true })) throw new Error(`WebGPU, classic-blind: ${JSON.stringify(held)}`);
      ok("WebGPU: a classic WebGLRenderer whose look draws nothing gives way to Spiffa's WebGPU renderer on a fresh canvas in place of the panel's");
      clean(p, "WebGPU, classic-blind");
      await p.close();
    }
    // the headless shell reads a WebGPU canvas as transparent black: the draw probe of a renderFrame that cannot fill an
    // output target then reads the plain render, so canvas-frame still draws its look (a renderFrame that draws nothing
    // cannot be told here), and a renderFrame that throws still fails it
    for (const [name, drawsIn] of [
      ["canvas-frame", "profile"],
      ["frame-throws", "three"],
    ]) {
      const p = await freshPage(gpu);
      await open(p, { entryUrl: `/__harness/profiles/${name}/index.js`, clock: 0 });
      await setModels(p, "a", [{ id: "parts", url: urls["parts-v1"] }]);
      const d = await panelCall(p, "a", "diagnostics");
      const unread = (await panelCall(p, "a", "features")).find((r) => r.key === "canvas")?.words;
      const said =
        drawsIn === "profile" ? d.probes?.draw.ok === true && d.probes?.frame.ok === false && unread === CANVAS_UNREAD : d.words.includes(CANNOT_DRAW);
      if (d.drawsIn !== drawsIn || d.renderer.backend !== "WebGPU" || !said) throw new Error(`WebGPU, ${name}: ${JSON.stringify({ ...d, unread })}`);
      await notBlank((await capture(p, "a", size)).png, `WebGPU, ${name}`);
      clean(p, `WebGPU, ${name}`);
      await p.close();
    }
    ok(`WebGPU, a canvas Spiffa cannot read: a renderFrame that ignores the output target still draws its look, with the popover's line "${CANVAS_UNREAD}", and one that throws fails the draw probe: Spiffa draws in Three.js`);
    {
      // the fake profile's override view draws on Spiffa's shared renderer through a CanvasTarget of its own canvas
      const p = await freshPage(gpu);
      await open(p, { entryUrl: "/__harness/profiles/fake/index.js", clock: 0 });
      await setModels(p, "a", [{ id: "parts", url: urls["parts-v1"] }]);
      const look = await capture(p, "a", size);
      await panelCall(p, "a", "setOverride", "normals");
      const normals = await capture(p, "a", size);
      await notBlank(normals.png, "WebGPU, the fake profile, normals");
      await panelCall(p, "a", "setOverride", "none");
      const back = await capture(p, "a", size);
      const d = await panelCall(p, "a", "diagnostics");
      if (d.drawsIn !== "profile" || d.renderer.backend !== "WebGPU" || normals.png.equals(look.png) || !back.png.equals(look.png)) throw new Error(`WebGPU, the fake profile's override view: ${JSON.stringify(d)}`);
      ok("WebGPU: the fake profile's override view draws on Spiffa's shared renderer, and none gives the look's capture back byte for byte");
      clean(p, "WebGPU, override view");
      await p.close();
    }
    {
      // a look whose stage holds a mesh the GPU refuses (tests/profiles/gpu-error: ten vertex buffers): three logs the
      // pipeline's validation error and skips the mesh, nothing throws; the panel hears it from the device, and settle(),
      // measure() and capture() fail with it
      const p = await freshPage(gpu);
      await open(p, { entryUrl: "/__harness/profiles/gpu-error/index.js", clock: 0 });
      await setModels(p, "a", [{ id: "box", url: urls.box }]);
      const fails = (method, ...params) => panelCall(p, "a", method, ...params).then(() => null, (e) => e.message);
      const settled = await fails("settle");
      const measured = await fails("measure", { frames: 4 });
      const captured = await p.evaluate((s) => window.harness.capture("a", s).then(() => null, (e) => e.message), size);
      const heard = await p.evaluate(() => window.harness.gpuErrors);
      const d = await panelCall(p, "a", "diagnostics");
      // (a call through page.evaluate says "page.evaluate: Error: " first)
      const refused = /(^|Error: )The GPU refused a draw \(validation error\): .*[Vv]ertex buffer/;
      const problems = [];
      if (d.drawsIn !== "profile" || d.renderer.backend !== "WebGPU") problems.push(`draws in ${d.drawsIn} on ${d.renderer.backend}`);
      for (const [what, said] of [
        ["settle()", settled],
        ["measure()", measured],
        ["capture()", captured],
        ["diagnostics().gpuError", d.gpuError],
        ["onGpuError", heard.length === 1 && heard[0].on === "a" ? heard[0].message : JSON.stringify(heard)],
      ])
        if (!refused.test(said ?? "")) problems.push(`${what}: ${said}`);
      if (problems.length) throw new Error(`WebGPU, a mesh the GPU refuses: ${problems.join(" | ")}`);
      // three's own logs of the pipeline it could not make, and of the uncaptured errors of drawing with it, are the
      // console errors expected
      p.problems.splice(0, p.problems.length, ...p.problems.filter((m) => !/Render pipeline creation failed|Uncaptured WebGPU GPUValidationError/.test(m)));
      clean(p, "WebGPU, a mesh the GPU refuses");
      await p.close();
      ok(`WebGPU: a look whose mesh the GPU refuses (a pipeline past maxVertexBuffers, caught in three's own error scope) is a frame that failed: onGpuError hears it once, and settle(), measure() and capture() fail with "${d.gpuError.slice(0, 60)}…"`);
    }
    {
      // the same look on Spiffa's own WebGPU device after it: a panel of another device hears nothing
      const p = await freshPage(gpu);
      await open(p, { entryUrl: "/__harness/profiles/factory-min/index.js", clock: 0 });
      await setModels(p, "a", [{ id: "box", url: urls.box }]);
      await panelCall(p, "a", "settle");
      const d = await panelCall(p, "a", "diagnostics");
      const heard = await p.evaluate(() => window.harness.gpuErrors);
      if (d.gpuError !== null || heard.length) throw new Error(`WebGPU, factory-min: ${d.gpuError} ${JSON.stringify(heard)}`);
      clean(p, "WebGPU, factory-min with no GPU error");
      await p.close();
      ok("WebGPU: a look the GPU draws without an error settles, with diagnostics().gpuError null");
    }
  } finally {
    await gpu.close();
  }

  await workerFromBuild();
  await lookFiles();

  // conformance runs: a module with pickLod, then Spiffa's defaults
  await conformance("/__harness/profiles/fake/index.js", { files: { "lod:far": join(dir, "parts-v2.glb") }, lodAt: "3=model,30=lod:far" });
  await conformance(null, { differ: [[{ exposure: 0.5 }, { exposure: 2 }]] });
  // the fake profile and Spiffa's defaults on rig.glb: a stand, the sun, models side by side, hits under two settings,
  // the look's rules reaching one pose by two paths, and the rest pose
  const rules = (...poses) => poses.map(([clip, time, dt]) => ({ clip, time, shapes: "rules", ...(dt ? { dt } : {}) }));
  await conformance("/__harness/profiles/fake/index.js", {
    model: join(dir, "rig.glb"),
    stand: { count: 12 },
    sun: true,
    models: 4,
    hitSame: [[{ ps: { ground: true } }, { ps: { ground: false } }]],
    same: [[rules(["wave", 1]), rules(["idle", 0.3], ["wave", 0.4, 0.1], ["wave", 1])]],
  });
  await conformance(null, { model: join(dir, "rig.glb"), models: 8, restPose: true });
  await profileCheckCommand();
}

// ---- Run

let failed = false;
try {
  server = await startServer("profile-smoke", PORTS);
  base = server.base;
  browser = await launch();
  await selfTest();
} catch (e) {
  failed = true;
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(failed);
}
