// The scene viewer (ui-spec.md section 19) in headless Chromium, drawing WebGL2 on SwiftShader,
// against a server whose home the seeder wrote (harness.mjs startServer's seed, fixtures/scene.mjs): scene-test-straight,
// whose v1 holds the draw lists scene:7 and scene:7-rev and the kit, and whose v2 was imported without its
// scene:7, with the note imported with it, in the project scene-test, whose allowed spiffa.json gives its one scene
// style and the fake profile, the default look of every scene-*, which a scene never draws in. It checks that the
// Review tab opens in Map, the unmapped prop's line, a kit that does not load named in a line of its own, the
// readout under the pointer (its place along the path), the cameras and layers the data defines (the project's style and the draw list's own, the
// own winning per id) and a pan that leaves the camera chosen, a camera and
// a layer the data does not define, bookmarks recalled at their own camera and mode (Digit3, ?preset=3, one saved in
// Map), the lookout's ring among the layers, the seed strip, the draw list's gzip twin, the missing file's card and the imported note in words,
// a comparison's two canvases, the phone's full-width map and the asset list that loads no 3D chunk. Besides, the
// viewer host's fixes made with it: a model's box names its keys in the viewer's order, and a linked image's missing
// picture in a model's panel B shows the missing file's card.
//   node page/tests/scene.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/scene.smoke.lock node page/tests/scene.smoke.mjs
// Screenshots go to page/tests/out/scene-*.png.
import { copyFileSync, mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { BLANK, buildProfile, camOf, launch, notOk, ok, pngInfo, sharp, shot, sleep, startServer } from "./harness.mjs";
import { IMAGE, KIT, MODEL, NOT_FOUND, NOTE, NAME, PROJECT, SLUG, writeSceneSpec } from "./fixtures/scene.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, cloudflared's metrics
const PORT = 7803;
const TUNNEL_PORT = 7804;
const METRICS = 7805;
const BASE = `http://127.0.0.1:${PORT}`;
// the scene's background (three-scene.js BACKGROUND, #cdd8d2) as the canvas shows it, and how far a pixel may be from it
const BACKGROUND = [0xcd, 0xd8, 0xd2];
const CLOSE = 6;
// the gate camera of scene:7 (fixtures/scene.mjs STYLE_OWN): 8 m behind the path's start (0, 0, -50), 1.6 m over the
// ground, looking 20 m along the path at 1.2 m
const GATE = { position: [0, 1.6, -58], target: [0, 1.2, -30] };
const READOUT = /^\d+(\.\d)? m along the path · (left|right) · /;
// the project's one scene style (its spiffa.json's sceneStyles), which the viewer reads with each scene: a shape; the
// overview of the bench, the lookout standing at marks.lookout, a tower at marks.towers' first (which the draw list
// lacks), the top, an orthographic camera over p1, and the far end, which the draw list's own style names otherwise;
// a ring round each bench, and the depot's layer, which the draw list's own style names otherwise
const STYLE = JSON.stringify({
  shapes: { crate: { box: [1, 1, 1], colour: "#806040" } },
  cameras: [
    { id: "overview", label: "Overview", look: { kinds: ["bench"] }, from: { look: true, offset: [60, 45, -60] } },
    { id: "lookout", label: "Lookout", look: { path: "marks.poi" }, from: { field: "marks.lookout", up: 1.7 } },
    { id: "tower", label: "Tower", look: { path: "marks.poi" }, from: { field: "marks.towers.0.position", up: 1.7 } },
    { id: "top", label: "Top", projection: "orthographic", shows: 30, look: { items: ["p1"] }, from: { look: true, up: 100 } },
    { id: "far", label: "Exit (machine)", frame: "all" },
  ],
  layers: [
    { id: "depot", label: "Depot (machine)", overlays: "depot" },
    { id: "benches", label: "Benches", kinds: ["bench"], radius: 2 },
  ],
});
// the cameras of the Cameras menu and the layers of the Layers menu, in their order: Spiffa's map and overview, then the
// machine's, each the draw list's own where it names it, then the draw list's own others
const CAMERAS = ["Map", "Overview", "Lookout", "Tower", "Top", "Far end", "Gate"];
const LAYERS = ["Depot", "Benches", "Lookout", "Spots", "Starts", "Paths", "Plots", "Stretches"];

let server;
let browser;

// the asset page's tab named `name`, chosen
async function openTab(page, name) {
  const tab = page.getByRole("tab", { name: new RegExp(`^${name}`) });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
}

// version n's Review tab at `query`, once spiffaViewer.ready() has resolved
async function review(page, n, query = "") {
  await page.goto(`${BASE}/a/${SLUG}/v/${n}${query}`);
  await openTab(page, "Review");
  await page.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await page.evaluate(() => window.spiffaViewer.ready());
}

const query = (page) => Object.fromEntries(new URL(page.url()).searchParams);
const toolbar = (page) => page.getByRole("toolbar", { name: "Scene viewer" });
const canvasOf = (page, label = "A") => page.getByRole("group", { name: `Panel ${label}` }).locator("canvas").first();

// the colour of the canvas's pixel at (x, y) of its own CSS pixels, as the page shows it
async function pixelAt(page, x, y) {
  const png = await canvasOf(page).screenshot();
  const { data, info } = await sharp(png).raw().toBuffer({ resolveWithObject: true });
  const at = (Math.round(y) * info.width + Math.round(x)) * info.channels;
  return [data[at], data[at + 1], data[at + 2]];
}

// Screenshots of the page at 1440 px in dark and light, then at 390 px in dark: scene-<name>-1440-dark and the rest
async function screenshots(page, name) {
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, `scene-${name}-1440-dark`);
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, `scene-${name}-1440-light`);
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => window.spiffaViewer.ready());
  await sleep(600);
  await shot(page, `scene-${name}-390-dark`);
  const sideways = await page.evaluate(() => document.documentElement.scrollWidth > innerWidth);
  if (sideways) throw new Error(`${name} scrolls sideways at 390 px`);
}

try {
  // the fake profile, the project's, the default look of every scene-* and drawn for models and scenes
  const built = await buildProfile("fake");
  const profiles = { fake: { title: "Fake look", form: "folder", path: dirname(built), entry: "index.js", kinds: ["model", "scene"], defaultFor: ["scene-*"] } };
  server = await startServer("scene-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS, seed: await writeSceneSpec({ style: STYLE, profiles }) });

  // the fake's build recorded, from a copy in the folders the server reads
  const fake = join(server.files, "fake-profile");
  mkdirSync(fake);
  copyFileSync(built, join(fake, "index.js"));
  await server.owner("POST", `/api/profiles/fake/builds/record?project=${PROJECT}`, { dir: fake, entry: "index.js" });

  // v1's draw list scene:7 has its gzip twin once the server has made it (the seeder queued it, as a publish does)
  const v1 = await server.owner("GET", `/api/assets/${SLUG}/-/versions/1`);
  const seven = v1.files.find((f) => f.role === "scene:7");
  const blob = `/api/blobs/${seven.hash}?name=${encodeURIComponent(seven.name)}`;
  for (let i = 0; ; i++) {
    const res = await fetch(BASE + blob, { headers: { "Accept-Encoding": "gzip" } });
    await res.arrayBuffer();
    if (res.headers.get("content-encoding") === "gzip") break;
    if (i > 100) throw new Error(`the draw list's gzip twin was not made: ${blob}`);
    await sleep(100);
  }

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  const asked = [];
  page.on("request", (r) => asked.push(r.url()));
  const encodings = new Map();
  page.on("response", (r) => encodings.set(new URL(r.url()).pathname, r.headers()["content-encoding"] ?? null));

  // the project's asset list loads no chunk with three in it
  await page.goto(`${BASE}/p/${PROJECT}/`);
  await page.getByRole("heading", { level: 1 }).first().waitFor();
  await sleep(500);
  const scripts = [...new Set(asked.filter((u) => /\/dist\/.*\.js$/.test(new URL(u).pathname)))];
  for (const url of scripts) {
    if ((await (await fetch(url)).text()).includes("WebGPURenderer")) throw new Error(`the asset list loaded the 3D chunk ${url}`);
  }
  ok(`loading the asset list fetches no 3D chunk (${scripts.length} scripts: ${scripts.map((u) => new URL(u).pathname).join(", ")})`);

  // v1's Review tab opens in Map, in Spiffa's own Three.js whatever the fake's default_for says
  asked.length = 0;
  await review(page, 1);
  const map = toolbar(page).getByRole("radio", { name: "Map" });
  if ((await map.getAttribute("aria-checked")) !== "true") throw new Error("the Map button is not selected");
  if (![undefined, "map"].includes(query(page).mode)) throw new Error(`the address opens in mode ${query(page).mode}`);
  if (await toolbar(page).getByRole("button", { name: /Profile$/ }).count()) throw new Error("the scene's toolbar has a Profile select");
  if (asked.some((u) => u.includes("/api/profiles/fake/builds/") && u.includes("/files/"))) throw new Error("the scene loaded the fake's build");
  // the map shows the terrain's side from the canvas's top to its bottom, across its middle; beside it, at the canvas's
  // left edge, the scene's background: halfway to the terrain's edge (the right column of the notes narrows the canvas)
  const { width: canvasWidth, height: canvasHeight } = await canvasOf(page).boundingBox();
  const beside = (canvasWidth - canvasHeight) / 4;
  if (beside < 2) throw new Error(`the map leaves no background beside the terrain: the canvas is ${canvasWidth} × ${canvasHeight}`);
  const edge = await pixelAt(page, beside, canvasHeight / 2);
  if (edge.some((v, i) => Math.abs(v - BACKGROUND[i]) > CLOSE)) throw new Error(`the canvas's left edge is ${edge}, not the scene's background ${BACKGROUND}`);
  if (encodings.get(new URL(BASE + blob).pathname) !== "gzip") throw new Error(`the draw list came as ${encodings.get(new URL(BASE + blob).pathname)}`);
  ok("v1's Review tab opens in Map with spiffaViewer.ready(), on Spiffa's own renderer with no Profile select though the fake is every scene's default, and the draw list comes as its gzip twin");
  const styleAsked = asked.find((u) => new URL(u).pathname === "/api/scene-style");
  if (!styleAsked) throw new Error("the scene did not read its project's scene style");
  if (new URL(styleAsked).search !== `?project=${PROJECT}&name=`) throw new Error(`the scene asked for its style at ${styleAsked}`);
  const style = await page.evaluate((url) => fetch(url, { headers: { "X-Spiffa": "1" } }).then((r) => r.text()), styleAsked);
  if (style !== STYLE) throw new Error(`${styleAsked} answered ${style}, not the style the project's spiffa.json allows`);
  ok(`the scene reads its project's one scene style, GET /api/scene-style?project=${PROJECT}&name=, the file the project's spiffa.json allows`);

  await page.getByText("1 prop has no model in the kit: bucket. It shows as a magenta box.", { exact: true }).waitFor();
  ok("the unmapped prop's line names bucket");

  // a kit that does not load (its blob answers 500): its props are magenta boxes, its own line says why, the console
  // warns of it, and the unmapped line still names only the prop no kit has a model of
  const kitPath = `/api/blobs/${v1.files.find((f) => f.role === "kit").hash}`;
  const kitDown = (url) => url.pathname === kitPath;
  const warned = [];
  const onWarning = (m) => m.type() === "warning" && warned.push(m.text());
  page.on("console", onWarning);
  await page.route(kitDown, (route) => route.fulfill({ status: 500, contentType: "application/json", body: '{"error":"the kit store is down"}' }));
  await review(page, 1);
  const kitLine = `Couldn't load the kit ${KIT}: 500 Internal Server Error. 2 of its props show as magenta boxes: barn, bench.`;
  await page.getByText(kitLine, { exact: true }).waitFor();
  await page.getByText("1 prop has no model in the kit: bucket. It shows as a magenta box.", { exact: true }).waitFor();
  if (!warned.some((text) => text.includes(KIT))) throw new Error(`no console warning names the kit: ${warned.join(" | ") || "none"}`);
  await page.getByText(kitLine, { exact: true }).scrollIntoViewIfNeeded();
  await shot(page, "scene-kit-failed-1440-dark");
  await page.unroute(kitDown);
  page.off("console", onWarning);
  ok(`a kit that does not load: "${kitLine}", a console warning, and the unmapped line still names bucket alone`);

  // the address naming the fake changes nothing: still Spiffa's own renderer, and no Profile select
  asked.length = 0;
  await review(page, 1, "?profile=fake");
  if (await toolbar(page).getByRole("button", { name: /Profile$/ }).count()) throw new Error("?profile=fake: the toolbar has a Profile select");
  if (asked.some((u) => u.includes("/api/profiles/fake/builds/") && u.includes("/files/"))) throw new Error("?profile=fake: the scene loaded the fake's build");
  const named = await pixelAt(page, beside, canvasHeight / 2);
  if (named.some((v, i) => Math.abs(v - BACKGROUND[i]) > CLOSE)) throw new Error(`?profile=fake: the canvas's left edge is ${named}, not the scene's background`);
  ok("?profile=fake is ignored: spiffaViewer.ready() resolves on Spiffa's own renderer, with no Profile select");

  // the readout under the pointer at the canvas's centre: the path under the map's centre
  const box = await canvasOf(page).boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  const readout = page.locator("[data-readout]");
  await page.waitForFunction((re) => new RegExp(re).test(document.querySelector("[data-readout]")?.textContent ?? ""), READOUT.source, { timeout: 5000 });
  ok(`the readout at the canvas's centre: ${(await readout.innerText()).trim()}`);

  // the Layers menu: the data's layers that have anything here, in their order (the streams have none), Plots on as it
  // says while the address names no layers, its rectangle drawn
  const menuItems = async (button, role) => {
    await toolbar(page).getByRole("button", { name: button }).click();
    await page.getByRole("menu").first().waitFor();
    // the menu reads its cameras as it opens
    await sleep(300);
    const items = await page.getByRole("menu").first().evaluate((m, r) => [...m.querySelectorAll(`[role="${r}"]`)].map((i) => ({ text: i.textContent, disabled: i.getAttribute("aria-disabled") === "true", checked: i.getAttribute("aria-checked") === "true" })), role);
    await page.keyboard.press("Escape");
    await page.getByRole("menu").waitFor({ state: "detached", timeout: 5000 });
    return items;
  };
  const layerItems = await menuItems("Layers", "menuitemcheckbox");
  if (layerItems.map((i) => i.text).join("|") !== LAYERS.join("|")) throw new Error(`the Layers menu lists ${layerItems.map((i) => i.text).join(", ")}`);
  if (layerItems.filter((i) => i.checked).map((i) => i.text).join() !== "Plots") throw new Error(`the layers on at first: ${JSON.stringify(layerItems)}`);
  await page.locator('[data-pin-layer] path[data-role="plots"]').first().waitFor({ state: "attached" });
  ok(`the Layers menu lists the data's layers, the draw list's own winning per id: ${LAYERS.join(", ")}; Plots, on by default, draws its rectangle`);

  // Layers → Lookout: the lookout's one ring in the pin layer, and the address's layers; both off is layers=-
  await toolbar(page).getByRole("button", { name: "Layers" }).click();
  await page.getByRole("menuitemcheckbox", { name: "Lookout" }).click();
  await page.keyboard.press("Escape");
  await page.waitForFunction(() => new URLSearchParams(location.search).get("layers") === "lookout,plots", null, { timeout: 5000 });
  const rings = page.locator('[data-pin-layer] path[data-role="lookout"][data-kind="ring"]');
  await rings.first().waitFor({ state: "attached" });
  if ((await rings.count()) !== 1) throw new Error(`the lookout layer draws ${await rings.count()} rings`);
  await toolbar(page).getByRole("button", { name: "Layers" }).click();
  await page.getByRole("menuitemcheckbox", { name: "Lookout" }).click();
  await page.getByRole("menuitemcheckbox", { name: "Plots" }).click();
  await page.keyboard.press("Escape");
  await page.waitForFunction(() => new URLSearchParams(location.search).get("layers") === "-", null, { timeout: 5000 });
  await page.locator('[data-pin-layer] path[data-role="plots"]').first().waitFor({ state: "detached", timeout: 5000 });
  ok("Layers → Lookout draws one ring in the pin layer and sets layers=lookout,plots; both off is layers=-, and the rectangle goes");

  // the Cameras menu: the data's cameras in their order, Tower disabled (the draw list has no marks.towers)
  const cameraItems = await menuItems("Cameras", "menuitem");
  const listed = cameraItems.slice(0, CAMERAS.length);
  if (listed.map((i) => i.text.split("Not in")[0]).join("|") !== CAMERAS.join("|")) throw new Error(`the Cameras menu lists ${cameraItems.map((i) => i.text).join(", ")}`);
  const tower = listed.find((i) => i.text.startsWith("Tower"));
  if (!tower.disabled || !tower.text.includes("Not in this scene file") || listed.some((i) => i !== tower && i.disabled)) throw new Error(`the cameras: ${JSON.stringify(listed)}`);
  ok(`the Cameras menu lists the data's cameras: ${CAMERAS.join(", ")}; Tower, which the draw list has nothing for, is disabled "Not in this scene file"`);

  // Cameras → Gate: preset=gate and the gate camera; a pan leaves the preset
  await toolbar(page).getByRole("button", { name: "Cameras" }).click();
  await page.getByRole("menuitem", { name: /^Gate/ }).click();
  await page
    .waitForFunction(() => new URLSearchParams(location.search).get("preset") === "gate" && new URLSearchParams(location.search).get("cam"), null, { timeout: 10_000 })
    .catch(() => {
      throw new Error(`Cameras → Gate left ${page.url()}`);
    });
  await shot(page, "scene-gate-1440-dark");
  const gate = camOf(query(page).cam);
  const apart = (a, b) => Math.hypot(...a.map((v, i) => v - b[i]));
  if (apart(gate.position, GATE.position) > 0.01 || apart(gate.target, GATE.target) > 0.01) throw new Error(`the gate camera is ${query(page).cam}`);
  if (query(page).mode !== "3d" || (await toolbar(page).getByRole("radio", { name: "3D" }).getAttribute("aria-checked")) !== "true") {
    throw new Error(`Gate left the view in ${query(page).mode}`);
  }
  const before = query(page).cam;
  // the canvas where it is now: the menus may have scrolled the page
  await canvasOf(page).scrollIntoViewIfNeeded();
  const here = await canvasOf(page).boundingBox();
  const middle = { x: here.x + here.width / 2, y: here.y + here.height / 2 };
  await page.mouse.move(middle.x, middle.y);
  await page.mouse.down({ button: "right" });
  await page.mouse.move(middle.x + 120, middle.y + 40, { steps: 10 });
  await page.mouse.up({ button: "right" });
  await page
    .waitForFunction((was) => !new URLSearchParams(location.search).has("preset") && new URLSearchParams(location.search).get("cam") !== was, before, { timeout: 10_000 })
    .catch(async () => {
      await shot(page, "scene-gate-pan-failed");
      throw new Error(`a pan from the gate left ${page.url()}, from cam ${before}`);
    });
  ok(`Cameras → Gate sets preset=gate and the gate camera (${gate.position.join(",")} → ${gate.target.join(",")}) in 3D; a pan drops preset`);

  // bookmarks on a scene: recalling one, or opening the address's preset=3, keeps its own camera and mode, never the
  // named camera a digit is not (the overview) nor 3D for a bookmark saved in Map
  const waitFor = async (what, check) => {
    for (const end = Date.now() + 10_000; !(await check()); await sleep(100)) if (Date.now() > end) throw new Error(`waited 10 s for ${what}: ${page.url()}`);
  };
  const near = (cam, saved) => apart(cam.position, saved.position) <= 0.001 && apart(cam.target, saved.target) <= 0.001;
  const slotOf = async (key) => (await server.owner("GET", `/api/assets/${SLUG}`)).meta?.views?.[key];
  await page.keyboard.press("Shift+Digit3");
  await page.getByText("Saved as bookmark 3", { exact: true }).waitFor({ timeout: 10_000 });
  const third = await slotOf("3");
  if (!third?.camera) throw new Error(`meta.views["3"]: ${JSON.stringify(third)}`);
  await toolbar(page).getByRole("button", { name: "Cameras" }).click();
  await page.getByRole("menuitem", { name: /^Gate/ }).click();
  // the menu gone, and the focus with it: keys pressed in a menu are its own
  await page.getByRole("menu").waitFor({ state: "detached", timeout: 5000 });
  await waitFor("preset=gate", async () => query(page).preset === "gate");
  await page.keyboard.press("Digit3");
  await waitFor("bookmark 3", async () => query(page).preset === "3" && near(camOf(query(page).cam), third.camera));
  await sleep(500);
  if (query(page).preset !== "3" || query(page).mode !== "3d" || !near(camOf(query(page).cam), third.camera)) throw new Error(`Digit3 left ${page.url()}, saved ${JSON.stringify(third.camera)}`);
  await review(page, 1, "?preset=3");
  await waitFor("bookmark 3 from the address", async () => query(page).mode === "3d" && Boolean(query(page).cam) && near(camOf(query(page).cam), third.camera));
  await sleep(500);
  if (query(page).preset !== "3" || !near(camOf(query(page).cam), third.camera)) throw new Error(`?preset=3 left ${page.url()}, saved ${JSON.stringify(third.camera)}`);
  // one saved in Map: recalled from 3D, it is the map again at its camera
  await toolbar(page).getByRole("radio", { name: "Map" }).click();
  await waitFor("Map", async () => query(page).mode !== "3d" && Boolean(query(page).cam));
  await page.keyboard.press("Shift+Digit4");
  await page.getByText("Saved as bookmark 4", { exact: true }).waitFor({ timeout: 10_000 });
  const fourth = await slotOf("4");
  if (!fourth?.camera) throw new Error(`meta.views["4"]: ${JSON.stringify(fourth)}`);
  await toolbar(page).getByRole("radio", { name: "3D" }).click();
  await waitFor("3D", async () => query(page).mode === "3d");
  await page.keyboard.press("Digit4");
  await waitFor("bookmark 4", async () => query(page).preset === "4" && query(page).mode !== "3d" && near(camOf(query(page).cam), fourth.camera));
  await sleep(500);
  if (query(page).preset !== "4" || query(page).mode === "3d" || !near(camOf(query(page).cam), fourth.camera)) throw new Error(`Digit4 left ${page.url()}, saved ${JSON.stringify(fourth.camera)}`);
  ok("a scene's bookmarks: Digit3 and ?preset=3 restore a 3D bookmark's camera (not the overview) and keep preset=3; Digit4 from 3D restores one saved in Map, in Map");

  // the address's cameras: the overview, the draw list's own, of the barn (p2 at x -18, z -10); the top, the data's
  // orthographic camera, in Map though Spiffa guessed 3D before the data was in; and gone, which the data does not
  // define: dropped, with why
  const cameraNow = () => page.evaluate(() => window.spiffaViewer.getView().camera);
  await review(page, 1, "?preset=overview");
  await waitFor("the overview", async () => query(page).preset === "overview" && query(page).mode === "3d");
  const overview = await cameraNow();
  if (Math.abs(overview.target[0] + 18) > 0.01 || Math.abs(overview.target[2] + 10) > 0.01) throw new Error(`the overview looks at ${overview.target}, not the barn`);
  await review(page, 1, "?preset=top");
  await waitFor("the top in Map", async () => query(page).preset === "top" && query(page).mode !== "3d");
  if ((await toolbar(page).getByRole("radio", { name: "Map" }).getAttribute("aria-checked")) !== "true") throw new Error("?preset=top: the toolbar does not say Map");
  const top = await cameraNow();
  if (top.projection !== "orthographic" || Math.abs(top.target[0] - 10) > 0.01 || Math.abs(top.height - 30) > 0.01) throw new Error(`?preset=top: ${JSON.stringify(top)}, not p1 from above`);
  await review(page, 1, "?preset=gone&layers=gone,lookout");
  await page.getByText("gone: this camera is not in this scene's data", { exact: true }).waitFor({ timeout: 10_000 });
  await waitFor("the preset dropped", async () => !query(page).preset);
  const missing = await menuItems("Layers", "menuitemcheckbox");
  const gone = missing.find((i) => i.text.startsWith("gone"));
  if (!gone?.checked || gone.text !== "goneThis layer is not in this scene's data" || missing.filter((i) => i.checked).length !== 2) throw new Error(`?layers=gone,lookout: ${JSON.stringify(missing)}`);
  await rings.first().waitFor({ state: "attached" });
  ok("?preset=overview looks at the barn, the draw list's own overview; ?preset=top opens the data's orthographic camera in Map; ?preset=gone is dropped with \"gone: this camera is not in this scene's data\", and ?layers=gone lists gone as not in this scene's data, the lookout still drawn");

  // the seed strip: one button per draw list; the second sets role=scene:7-rev
  const strip = page.getByRole("group", { name: "Draw lists" });
  await strip.getByRole("button", { name: "Seed 7", exact: true }).waitFor();
  await strip.getByRole("button", { name: "Seed 7 · reversed", exact: true }).click();
  await page.waitForFunction(() => new URLSearchParams(location.search).get("role") === "scene:7-rev", null, { timeout: 5000 });
  await page.evaluate(() => window.spiffaViewer.ready());
  ok("the seed strip shows Seed 7 and Seed 7 · reversed, and the second sets role=scene:7-rev");

  // the map with the lookout's ring, at 1440 px in dark and light and at 390 px, where the canvas is the column's width
  await review(page, 1, "?layers=lookout");
  await rings.first().waitFor({ state: "attached" });
  await screenshots(page, "map");
  // the content column: main's width inside its padding
  const phone = await page.evaluate(() => {
    const main = document.querySelector("main");
    const { paddingLeft, paddingRight } = getComputedStyle(main);
    const canvas = document.querySelector('[data-panel="A"] canvas').getBoundingClientRect().width;
    return { canvas, column: main.clientWidth - parseFloat(paddingLeft) - parseFloat(paddingRight) };
  });
  if (Math.abs(phone.canvas - phone.column) > 2) throw new Error(`at 390 px the canvas is ${phone.canvas} px of the column's ${phone.column}`);
  const drawn = await pngInfo(await canvasOf(page).screenshot());
  if (drawn.spread < BLANK) throw new Error(`at 390 px the map is blank (spread ${drawn.spread.toFixed(2)})`);
  await page.setViewportSize({ width: 1440, height: 900 });
  ok(`at 390 px the canvas is the column's width (${phone.canvas} of ${phone.column} px) and the map is drawn (spread ${drawn.spread.toFixed(1)})`);

  // v1 compared with itself: two panels, each with its canvas, and the old vs written as panel B's source
  await review(page, 1, "?vs=1");
  const canvases = await page.locator("[data-panel] canvas").count();
  if (canvases !== 2) throw new Error(`?vs=1 shows ${canvases} canvases`);
  await page.waitForFunction(() => !new URLSearchParams(location.search).has("vs") && new URLSearchParams(location.search).get("p2"), null, { timeout: 5000 });
  ok(`?vs=1 on v1 shows two canvases, and the address names panel B as p2=${query(page).p2}`);

  // capture mode: the map alone at its size, with no toolbar, seed strip, readout or layers menu, and its picture
  await page.goto(`${BASE}/a/${SLUG}/v/1?capture=1&size=512x512&mode=map&preset=map`);
  await page.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  const captured = await page.evaluate(async () => {
    await window.spiffaViewer.ready();
    return window.spiffaViewer.capture({ width: 512, height: 512 });
  });
  const chrome = await page.locator('[role="toolbar"], [aria-label="Draw lists"], [data-readout]').count();
  if (chrome) throw new Error(`capture mode shows ${chrome} of the toolbar, the seed strip and the readout`);
  const picture = await pngInfo(Buffer.from(captured.split(",")[1], "base64"));
  if (picture.width !== 512 || picture.height !== 512 || picture.spread < BLANK) throw new Error(`the capture: ${JSON.stringify(picture)}`);
  ok(`capture mode draws the map alone, no toolbar, seed strip or readout, and captures it (512 × 512, spread ${picture.spread.toFixed(1)})`);

  // v2, imported without its scene:7: the missing file's card, its imported note in words in Conversation
  problems.length = 0;
  await page.goto(`${BASE}/a/${SLUG}/v/2`);
  await page.getByRole("heading", { level: 1, name: NAME }).waitFor();
  await openTab(page, "Review");
  const panelA = page.getByRole("group", { name: "Panel A" });
  await panelA.getByRole("heading", { name: `This scene file was ${NOT_FOUND}` }).waitFor();
  await panelA.getByText("Its notes are kept: see Conversation.").waitFor();
  await shot(page, "scene-missing-1440-dark");
  await openTab(page, "Conversation");
  const thread = page.locator("article", { hasText: NOTE });
  await thread.waitFor();
  const words = await thread.getByText(/^scene:7 at \(/).innerText();
  if (!/^scene:7 at \(-15\.9, -0\.2, 13\.5\), 63\.5 m along the path, 4\.9 m off its right edge/.test(words)) throw new Error(`the note's words: ${words}`);
  await shot(page, "scene-imported-note-1440-dark");
  if (problems.length) throw new Error(`v2's console: ${problems.join(" | ")}`);
  ok(`v2 shows "This scene file was ${NOT_FOUND}", Conversation lists its imported note as "${words}", and the console stays clean`);

  // a model's box names its keys in the viewer's order, A/B flip's Space after the model's O and T
  await page.goto(`${BASE}/a/${MODEL}?panels=2&cmp=flip`);
  await openTab(page, "Review");
  const modelBox = page.getByRole("application", { name: /^3D view: / });
  await modelBox.waitFor();
  if ((await modelBox.getAttribute("aria-keyshortcuts")) !== "N O T Space") throw new Error(`the model's box's keys: ${await modelBox.getAttribute("aria-keyshortcuts")}`);
  ok('a model\'s box names its keys in order: "N O T Space"');

  // the image's missing picture as the model's panel B is the missing file's card, and nothing is asked
  // of a blob with no hash
  asked.length = 0;
  await page.goto(`${BASE}/a/${MODEL}?panels=2&p2=${IMAGE}~1~image~three`);
  await openTab(page, "Review");
  await page.getByRole("group", { name: "Panel B" }).getByRole("heading", { name: `This picture was ${NOT_FOUND}` }).waitFor();
  if (asked.some((u) => new URL(u).pathname === "/api/blobs/")) throw new Error("panel B asked for a blob with no hash");
  ok(`a linked image's missing picture in a model's panel B shows "This picture was ${NOT_FOUND}" and loads nothing`);
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
