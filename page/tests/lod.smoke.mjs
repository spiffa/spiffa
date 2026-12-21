// LOD levels in the 3D viewer (ui-spec.md section 18, LOD levels, Panels, Pins and Stats), in headless Chromium drawing
// WebGL2 on SwiftShader, against a seeded server of its own: bodies v1 (bodies.glb: `body`, `body_far` and four wheels
// in one file, nothing registered, so Spiffa detects Model and Far) and v2 (bodies-v2.glb, Model and Far registered by
// its author, Far from 14 m), both published by an agent, and the fake profile recorded by the owner.
//   flock ~/.cache/spiffa-test/locks/lod.smoke.lock node page/tests/lod.smoke.mjs      (in the checkout)
// It checks, each with a screenshot into page/tests/out/lod-*.png:
//   1. v1 opens at Model (info().level model), and the LOD select reads "Detected in Model: body / body_far";
//   2. Far chosen writes role=lod:far and draws body_far and the wheels: the far body's colour, none of the near body's,
//      and every other pixel (the wheels both levels show) as at Model;
//   3. the owner's Keep these levels registers them (the detected line goes), and another agent's change of v1's levels
//      is refused with the exact words;
//   4. on v2 Auto draws Model at 10 m and Far at 20 m, with "Auto draws Model at this distance (Far from 14.0 m)", and
//      the owner's Start Far here at 20 m starts Far there;
//   5. 2 panels, A v2 Far and B v1 Far (p2=bodies~1~lod:far~three), and Stats "Stats · Far" with "(+2 since v1 Far)";
//   6. a pin on v2 Far keeps view.level and shows at Far only: not at Model, and on panel B only while B shows Far of v2;
//   7. the fake profile with flipNodes, Far chosen: the capture has none of the near body's colour.
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { addProfile, buildProfile, camOf, fixtures, launch, notOk, ok, project, run, sharp, shot, sleep, startServer } from "./harness.mjs";

// this test's ports (8140–8142); no test reads a live tunnel's metrics (port 1)
const PORT = 8140;
const TUNNEL_PORT = 8141;
const BASE = `http://127.0.0.1:${PORT}`;
const REFUSED = "only the owner or the version's author can change its levels";
// a camera in front of the bodies, at the middle of their front face
const FRONT = "0.000,1.000,8.000,0.000,1.000,0.000,28.000";
// v2's levels, as its author registers them
const V2_LEVELS = [
  { key: "model", file: "model", nodes: ["body", "wheel_*"] },
  { key: "lod:far", file: "model", nodes: ["body_far", "wheel_*"], from: 14 },
];

let server;
let browser;
let page;
let cache;
const problems = [];
let fake;
// the token of the agent that published bodies
let author;
const owner = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });

const viewerBox = (p) => p.getByRole("application", { name: /^3D view/ });
const panelBox = (p, label) => viewerBox(p).locator(`[data-panel="${label}"]`);
const toolbar = (p) => p.getByRole("toolbar", { name: "3D viewer" });
const lodSelect = (p) => toolbar(p).getByRole("button", { name: /LOD$/ });
const lodDialog = (p) => p.getByRole("dialog", { name: "LOD" });
const details = (p) => p.getByRole("complementary", { name: "Details" });
const query = (p) => Object.fromEntries(new URL(p.url()).searchParams);
const info = (p) => p.evaluate(() => window.spiffaViewer.info());

async function review(p, path) {
  await p.goto(BASE + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
  await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await p.evaluate(() => window.spiffaViewer.ready());
}

async function until(what, check, timeout = 15_000) {
  for (const end = Date.now() + timeout; !(await check()); await sleep(100)) {
    if (Date.now() > end) throw new Error(`waited ${timeout / 1000} s for ${what}: ${page.url()}`);
  }
}

// a request to the server as an agent, by its token: {status, body}
async function asAgent(token, method, path, body) {
  const res = await fetch(BASE + path, {
    method,
    headers: { "Content-Type": "application/json", "X-Spiffa": "1", Authorization: `Bearer ${token}` },
    body: body && JSON.stringify(body),
  });
  return { status: res.status, body: await res.json() };
}

// the colours of the bodies' materials as the pictures show them: the near body's orange-red, the far body's blue-grey
const NEAR = ([r, g, b]) => r > 120 && r - g > 40 && r - b > 50;
const FAR = ([r, g, b]) => b > 70 && b - r > 15;
// v1 at Model, which Far is compared with
let atModel;
// a PNG's pixels, [r, g, b] each
async function pixels(png) {
  const { data } = await sharp(png).removeAlpha().raw().toBuffer({ resolveWithObject: true });
  return Array.from({ length: data.length / 3 }, (_, i) => [data[3 * i], data[3 * i + 1], data[3 * i + 2]]);
}

// how many pixels of a PNG each test of `tests` ({name: test}) finds
async function colours(png, tests) {
  const { data, info: size } = await sharp(png).removeAlpha().raw().toBuffer({ resolveWithObject: true });
  const counts = Object.fromEntries(Object.keys(tests).map((name) => [name, 0]));
  for (let i = 0; i < size.width * size.height * 3; i += 3) {
    const px = [data[i], data[i + 1], data[i + 2]];
    for (const [name, test] of Object.entries(tests)) if (test(px)) counts[name]++;
  }
  return counts;
}
async function capture(p) {
  const url = await p.evaluate(() => window.spiffaViewer.capture({ width: 480, height: 360 }));
  return Buffer.from(url.slice(url.indexOf(",") + 1), "base64");
}

// ---- 1. v1 opens at Model, with its detected levels

async function detected() {
  await review(page, `/a/bodies/v/1?cam=${FRONT}`);
  const [a] = (await info(page)).panels;
  if (a.level !== "model") throw new Error(`v1 opens at ${a.level}`);
  const levels = a.levels.map((l) => `${l.key}:${l.label}:${l.file}:${l.source}`).join(" ");
  if (levels !== "model:Model:model:detected lod:far:Far:model:detected") throw new Error(`info().levels: ${levels}`);
  atModel = await capture(page);
  const shown = await colours(atModel, { near: NEAR, far: FAR });
  if (!(shown.near > 500) || shown.far > 50) throw new Error(`v1 at Model draws ${JSON.stringify(shown)}`);
  await lodSelect(page).click();
  await lodDialog(page).getByText("Detected in Model: body / body_far", { exact: true }).waitFor({ timeout: 5000 });
  const options = (await page.getByRole("listbox", { name: "LOD files" }).getByRole("option").allInnerTexts()).map((t) => t.trim().replace(/\s+/g, " "));
  if (options.join(" | ") !== "Model nodes in Model | Far nodes in Model") throw new Error(`the LOD select lists ${JSON.stringify(options)}`);
  await lodDialog(page).getByText("These levels have no switch distances").waitFor({ timeout: 5000 });
  await shot(page, "lod-detected");
  ok('v1 opens at Model (info().level model, levels detected), draws the near body, and the LOD select lists Model and Far "nodes in Model" with "Detected in Model: body / body_far" and Auto greyed');
}

// ---- 2. Far chosen

async function far() {
  await page.getByRole("option", { name: "Far" }).click();
  await until("role=lod:far", async () => query(page).role === "lod:far");
  await page.evaluate(() => window.spiffaViewer.ready());
  const [a] = (await info(page)).panels;
  if (a.level !== "lod:far") throw new Error(`Far draws ${a.level}`);
  const atFar = await capture(page);
  const shown = await colours(atFar, { near: NEAR, far: FAR });
  if (shown.near > 0 || !(shown.far > 500)) throw new Error(`v1 at Far draws ${JSON.stringify(shown)}`);
  // the wheels, which both levels show, stay as they were: every pixel that is neither body's at Model is the same at Far
  const [before, after] = [await pixels(atModel), await pixels(atFar)];
  const kept = before.filter((px) => !NEAR(px) && !FAR(px)).length;
  const moved = before.filter((px, i) => !NEAR(px) && !FAR(px) && px.some((v, c) => Math.abs(v - after[i][c]) > 8)).length;
  if (moved > kept * 0.002) throw new Error(`Far changed ${moved} of the ${kept} pixels the bodies do not cover at Model`);
  await shot(page, "lod-far");
  ok(`Far writes role=lod:far and draws body_far and the four wheels: ${shown.far} far-body pixels, no near-body pixel, and the wheels and the rest as at Model (${moved} of ${kept} pixels changed)`);
}

// ---- 3. The owner keeps the detected levels; another agent may not change them

async function keep(other) {
  await lodSelect(page).click();
  await lodDialog(page).getByRole("button", { name: "Keep these levels" }).click();
  await until("v1's levels registered", async () => (await server.owner("GET", "/api/assets/bodies/-/versions/1")).lod.source === "registered");
  await until("the detected line gone", async () => (await page.getByText(/^Detected in /).count()) === 0);
  await page.keyboard.press("Escape");
  const refused = await asAgent(other, "PUT", "/api/assets/bodies/-/versions/1/lod", { clear: true });
  if (refused.status !== 403 || refused.body.error !== REFUSED) throw new Error(`another agent's change: ${refused.status} ${JSON.stringify(refused.body)}`);
  await shot(page, "lod-kept");
  ok(`the owner's Keep these levels registers v1's levels and the detected line goes; another agent's change is refused (403 "${REFUSED}")`);
}

// ---- 4. Auto on v2

async function auto() {
  await review(page, `/a/bodies/v/2?cam=${FRONT}`);
  await lodSelect(page).click();
  await lodDialog(page).getByText("Auto (by distance)", { exact: true }).click();
  await until("lod=auto", async () => query(page).lod === "auto");
  await page.keyboard.press("Escape");
  for (const [d, level] of [
    [10, "model"],
    [20, "lod:far"],
  ]) {
    await page.evaluate((distance) => window.spiffaViewer.setView({ d: distance }), String(d));
    await page.evaluate(() => window.spiffaViewer.ready());
    await until(`Auto at ${d} m`, async () => (await info(page)).panels[0].level === level);
  }
  await page.evaluate(() => window.spiffaViewer.setView({ d: "10" }));
  await page.getByText("Auto draws Model at this distance (Far from 14.0 m)", { exact: true }).waitFor({ timeout: 10_000 });
  await shot(page, "lod-auto");
  // the owner's Start Far here, while Auto draws Far at 20 m, starts Far there; its author sets it back
  await page.evaluate(() => window.spiffaViewer.setView({ d: "20" }));
  await toolbar(page).getByRole("button", { name: "Start Far here" }).click();
  const farFrom = async () => (await server.owner("GET", "/api/assets/bodies/-/versions/2")).lod.levels.find((l) => l.key === "lod:far").from;
  await until("Far from 20 m", async () => (await farFrom()) === 20);
  const back = await asAgent(author, "PUT", "/api/assets/bodies/-/versions/2/lod", { from: { "lod:far": 14 } });
  if (back.status !== 200) throw new Error(`Far set back: ${back.status} ${JSON.stringify(back.body)}`);
  ok('on v2 Auto draws Model at 10 m and Far at 20 m, with "Auto draws Model at this distance (Far from 14.0 m)"; the owner\'s Start Far here at 20 m starts Far at 20 m');
}

// ---- 5. Two panels at Far, and Stats at Far

async function panels() {
  await review(page, `/a/bodies/v/2?panels=2&role=lod:far&p2=bodies~1~lod:far~three&cam=${FRONT}`);
  const head = async (label) => {
    const source = await panelBox(page, label).getByRole("button", { name: new RegExp(`Panel ${label} source`) }).innerText();
    const look = await panelBox(page, label).getByRole("button", { name: new RegExp(`^Panel ${label} LOD and look`) }).innerText();
    return `${source.trim()} · ${look.trim()}`;
  };
  await until("the headers", async () => (await head("A")) === "v2 · Far · Three.js" && (await head("B")) === "v1 · Far · Three.js");
  const levels = (await info(page)).panels.map((p) => `${p.version}:${p.level}`).join(" ");
  if (levels !== "2:lod:far 1:lod:far") throw new Error(`the panels draw ${levels}`);
  await details(page).getByRole("button", { name: "Stats · Far" }).waitFor({ timeout: 10_000 });
  await details(page).getByText("62 (+2 since v1 Far)", { exact: true }).waitFor({ timeout: 60_000 });
  await shot(page, "lod-panels");
  ok('2 panels: A "v2 · Far", B "v1 · Far" (p2=bodies~1~lod:far~three), and Stats "Stats · Far" with Triangles "62 (+2 since v1 Far)"');
}

// ---- 6. A pin on Far shows at Far only

async function pins() {
  await review(page, `/a/bodies/v/2?role=lod:far&cam=${FRONT}`);
  const box = await panelBox(page, "A").boundingBox();
  const at = project(camOf(FRONT), [0, 1, 0.8], box);
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  await page.mouse.click(box.x + at.x, box.y + at.y);
  const composer = page.getByRole("region", { name: /^New note on / });
  await composer.waitFor({ timeout: 5000 });
  await composer.getByRole("textbox", { name: "Note" }).fill("The far body");
  await composer.getByRole("button", { name: "Send" }).click();
  await composer.waitFor({ state: "detached", timeout: 10_000 });
  const [t] = await server.owner("GET", "/api/assets/bodies/-/threads");
  if (t?.anchor.view?.level !== "lod:far" || t.anchor.view.role !== "model" || t.anchor.pin?.node !== "body_far") {
    throw new Error(`the pin sent: ${JSON.stringify(t?.anchor)}`);
  }
  const pinsOn = (label) => panelBox(page, label).locator('[data-pin="1"]').count();
  const shows = async (path, wanted) => {
    await review(page, path);
    await sleep(500);
    const got = { A: await pinsOn("A"), B: await pinsOn("B") };
    if (got.A !== wanted.A || got.B !== wanted.B) throw new Error(`${path}: pins ${JSON.stringify(got)}, want ${JSON.stringify(wanted)}`);
  };
  await panelBox(page, "A").locator('[data-pin="1"]').waitFor({ timeout: 10_000 });
  await shows(`/a/bodies/v/2?role=lod:far&cam=${FRONT}`, { A: 1, B: 0 });
  await shot(page, "lod-pin-far");
  await shows(`/a/bodies/v/2?cam=${FRONT}`, { A: 0, B: 0 });
  await shows(`/a/bodies/v/2?panels=2&p2=bodies~2~lod:far~three&cam=${FRONT}`, { A: 0, B: 1 });
  await shot(page, "lod-pin-panels");
  await shows(`/a/bodies/v/2?panels=2&p2=bodies~2~model~three&cam=${FRONT}`, { A: 0, B: 0 });
  await shows(`/a/bodies/v/2?panels=2&role=lod:far&p2=bodies~1~lod:far~three&cam=${FRONT}`, { A: 1, B: 0 });
  ok("a pin on v2 Far keeps view.level lod:far (role model, node body_far) and shows at Far only: not at Model, on panel B only while B shows Far of v2, never on v1 Far");
}

// ---- 7. A look that flips its nodes: Spiffa's level stands

async function flipped() {
  const ps = Buffer.from(JSON.stringify({ flipNodes: true })).toString("base64url");
  await review(page, `/a/bodies/v/2?profile=${fake}&ps=${ps}&cam=${FRONT}`);
  const model = await colours(await capture(page), { near: NEAR });
  await review(page, `/a/bodies/v/2?profile=${fake}&ps=${ps}&role=lod:far&cam=${FRONT}`);
  const lod = await page.evaluate(() => globalThis.__fakeLod);
  if (lod?.mode !== "level" || lod.shown?.model !== "lod:far") throw new Error(`the look's ctx.lod: ${JSON.stringify(lod)}`);
  // a second capture: the first frame's flip would show in the next one
  await capture(page);
  const farShown = await colours(await capture(page), { near: NEAR, far: FAR });
  if (!(model.near > 500) || farShown.near > 0) throw new Error(`the fake look with flipNodes: Model ${JSON.stringify(model)}, Far ${JSON.stringify(farShown)}`);
  await shot(page, "lod-flipped");
  ok(`the fake profile with flipNodes, Far chosen: ctx.lod {mode level, shown lod:far}, and its captures have no near-body pixel (${model.near} at Model)`);
}

try {
  cache = mkdtempSync(join(tmpdir(), "spiffa-lod-cache-"));
  server = await startServer("lod-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1, env: { SPIFFA_CACHE: cache } });
  const dir = fixtures();
  const bodies = join(server.files, "bodies");
  mkdirSync(bodies);
  for (const name of ["bodies.glb", "bodies-v2.glb"]) copyFileSync(join(dir, name), join(bodies, name));
  const publish = (file) => owner("publish", "bodies", "--kind", "model", "--name", "Bodies", "--file", `model=${join(bodies, file)}`, "--as", "claude-code");
  publish("bodies.glb");
  publish("bodies-v2.glb");
  author = readFileSync(join(server.env.SPIFFA_HOME, "agents", "claude-code.token"), "utf8").trim();
  const registered = await asAgent(author, "PUT", "/api/assets/bodies/-/versions/2/lod", { levels: V2_LEVELS });
  if (registered.status !== 200) throw new Error(`v2's levels: ${registered.status} ${JSON.stringify(registered.body)}`);
  const { token: other } = await server.owner("POST", "/api/tokens", { agent: "codex" });
  // the fake profile, recorded by the owner
  const look = join(server.files, "fake-profile");
  mkdirSync(look);
  copyFileSync(await buildProfile("fake"), join(look, "index.js"));
  addProfile(server, "fake", { form: "file", path: join(look, "index.js"), entry: "index.js", title: "Fake look" });
  owner("profile", "record", "fake", "--dir", look, "--entry", "index.js", "--source", JSON.stringify({ note: "fake" }), "--owner");
  const [recorded] = await server.owner("GET", "/api/profiles/fake/builds?limit=1");
  fake = `fake:${recorded.build}`;

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: "dark" });
  page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));

  await detected();
  await far();
  await keep(other);
  await auto();
  await panels();
  await pins();
  await flipped();

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
  if (cache) rmSync(cache, { recursive: true, force: true });
}
