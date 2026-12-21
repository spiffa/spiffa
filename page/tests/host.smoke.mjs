// The viewer host (src/viewer/Viewer.jsx) drawing a content that is not a model, in headless
// Chromium drawing WebGL2 on SwiftShader: harness-pages/host.html mounts the Viewer alone with the plane content
// (fixtures/plane-content.js: a 100 m plane under a map's camera, an overlay of one polyline) and two notes, one of
// them moved, on its test Spiffa's own origin. It checks the load's progress, the map's controls, the pins where the
// panel projects their points, the moved marker at its new place, the overlay in the pin layer and the camera's
// 8 fields in the address.
//   node page/tests/host.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/host.smoke.lock node page/tests/host.smoke.mjs
// Screenshots go to page/tests/out/.
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";
import { HANG, launch, notOk, ok, shot, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, cloudflared's metrics
const PORT = 7812;
const TUNNEL_PORT = 7813;
const METRICS = 7814;
const BASE = `http://127.0.0.1:${PORT}`;
const TESTS = dirname(fileURLToPath(import.meta.url));
// the notes' points (harness-pages/host-harness.jsx): note 1's, and note 2's first place and the one it moved to
const NOTE_1 = [10, 0, 20];
const MOVED_FROM = [30, 0, 30];
const MOVED_TO = [-20, 0, -10];
// how far from where the panel projects a point a pin's centre may be, in CSS pixels
const NEAR = 2;
// a camera in the address: 7 fields and the orthographic height, each to 3 decimals
const EIGHT_FIELDS = /^(-?\d+\.\d{3},){7}-?\d+\.\d{3}$/;

// the harness page and its script, bundled as the page's own build is (production React, JSX)
async function bundle() {
  const out = await build({
    entryPoints: [join(TESTS, "harness-pages", "host-harness.jsx")],
    bundle: true,
    format: "esm",
    jsx: "automatic",
    write: false,
    logLevel: "warning",
    outdir: "/",
    define: { "process.env.NODE_ENV": '"production"' },
  });
  return Buffer.from(out.outputFiles[0].contents);
}
const served = new Map([
  ["host.html", { type: "text/html", body: () => readFileSync(join(TESTS, "harness-pages", "host.html")) }],
  ["host-harness.js", { type: "text/javascript", body: bundle }],
]);

const centreOf = (box) => ({ x: box.x + box.width / 2, y: box.y + box.height / 2 });
const apart = (a, b) => Math.hypot(a.x - b.x, a.y - b.y);
const unit = (v) => v.map((x) => x / Math.hypot(...v));
const minus = (a, b) => a.map((v, i) => v - b[i]);
// the way the camera looks, from its place to its target
const lookOf = ({ position, target }) => unit(minus(target, position));
// two ways the same but for float rounding (1e-4 is 0.006°; a drag that turned the view would turn it by degrees)
const sameWay = (a, b) => a.every((v, i) => Math.abs(v - b[i]) < 1e-4);

let server;
let browser;
try {
  server = await startServer("host-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  browser = await launch();
  const page = await browser.newPage({ viewport: { width: 1300, height: 900 } });
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  await page.route(`${BASE}/__harness/**`, async (route) => {
    const file = served.get(new URL(route.request().url()).pathname.slice("/__harness/".length));
    if (!file) return route.fulfill({ status: 404, body: "" });
    return route.fulfill({ status: 200, contentType: file.type, body: await file.body() });
  });
  const query = () => page.evaluate(() => Object.fromEntries(new URLSearchParams(location.search)));
  const project = (points) => page.evaluate((p) => window.harness.project(p), points);
  const camera = () => page.evaluate(() => window.harness.camera());
  // waits until the camera rests: it is where it was for ten frames
  const rest = () =>
    page.evaluate(async (limit) => {
      const at = () => JSON.stringify(window.harness.camera());
      const end = performance.now() + limit;
      for (let [was, still] = [at(), 0]; still < 10; ) {
        if (performance.now() > end) throw new Error("the camera does not come to rest");
        await new Promise(requestAnimationFrame);
        const now = at();
        [was, still] = [now, now === was ? still + 1 : 0];
      }
    }, HANG);
  // the camera the address takes once it rests after a move, other than `before`
  const restedCam = async (before) => {
    await page.waitForFunction((was) => (new URLSearchParams(location.search).get("cam") ?? was) !== was, before ?? "");
    return (await query()).cam;
  };

  await page.goto(`${BASE}/__harness/host.html`);
  await page.waitForFunction(() => window.harness);
  // the content's bytes, as its load says them, on the panel's ProgressBar until it draws
  const bar = page.getByRole("group", { name: "Panel A" }).getByRole("progressbar");
  await bar.waitFor();
  const [now, most] = await Promise.all([bar.getAttribute("aria-valuenow"), bar.getAttribute("aria-valuemax")]);
  if (now !== "512000" || most !== "2048000") throw new Error(`the ProgressBar is at ${now} of ${most}`);
  await page.getByText("0.5 of 2.0 MB").waitFor();
  await page.evaluate(() => window.harness.release());
  await page.evaluate(() => window.spiffaViewer.ready());
  if (await bar.count()) throw new Error("the ProgressBar stays once the plane is drawn");
  ok("the panel shows the content's load's progress, 0.5 of 2.0 MB, until it is drawn, and spiffaViewer.ready() resolves");

  // the pins where the panel projects their points
  const [one, moveTo, moveFrom] = await project([NOTE_1, MOVED_TO, MOVED_FROM]);
  const pin1 = page.locator('[data-pin="1"]');
  const pin2 = page.locator('[data-pin="2"]');
  await pin1.waitFor();
  const at1 = centreOf(await pin1.boundingBox());
  if (apart(at1, one) > NEAR) throw new Error(`pin 1 is at ${JSON.stringify(at1)}, its point at ${JSON.stringify(one)}`);
  if ((await pin1.getAttribute("data-moved")) !== null || (await pin1.locator("[data-moved-ring]").count())) throw new Error("pin 1 shows as moved");
  const ring = pin2.locator("[data-moved-ring]");
  const [box2, ringBox] = [await pin2.boundingBox(), await ring.boundingBox()];
  if (apart(centreOf(ringBox), moveTo) > NEAR || apart(centreOf(box2), moveTo) > NEAR || apart(centreOf(box2), moveFrom) < 20) {
    throw new Error(`the moved pin is at ${JSON.stringify(centreOf(box2))}, its ring at ${JSON.stringify(centreOf(ringBox))}, its new place at ${JSON.stringify(moveTo)}`);
  }
  const style = await ring.evaluate((e) => ({ style: getComputedStyle(e).borderTopStyle, width: getComputedStyle(e).borderTopWidth }));
  if (style.style !== "dashed" || style.width !== "2px" || Math.abs(ringBox.width - box2.width - 10) > 0.5) {
    throw new Error(`the moved ring is ${JSON.stringify(style)}, ${ringBox.width} px across a ${box2.width} px pin`);
  }
  if ((await pin2.getAttribute("aria-label")) !== "Note 2, moved since v1") throw new Error(`the moved pin reads ${await pin2.getAttribute("aria-label")}`);
  // a tooltip opens on hover once the page has seen a pointer press
  await page.mouse.click(4, 4);
  await pin2.hover();
  await page.getByRole("tooltip").getByText("Moved with the scene since v1").waitFor();
  await page.mouse.move(0, 0);
  ok(`pin 1 sits within ${NEAR} px of project() of its point; the moved pin 2 has its 2 px dashed ring at placedAnchor's point and says since v1`);

  // the overlay in the pin layer's SVG, through the panel's camera
  const line = page.locator("[data-pin-layer] polyline[data-plane-line]");
  if ((await line.count()) !== 1) throw new Error(`the pin layer holds ${await line.count()} overlay lines`);
  const [firstPoint] = await project([[-40, 0, -40]]);
  const drawn = await line.evaluate((e) => {
    const [x, y] = e.getAttribute("points").split(" ")[0].split(",").map(Number);
    const box = e.ownerSVGElement.getBoundingClientRect();
    return { x: box.left + x, y: box.top + y };
  });
  if (apart(drawn, firstPoint) > NEAR) throw new Error(`the overlay's line starts at ${JSON.stringify(drawn)}, its point at ${JSON.stringify(firstPoint)}`);
  ok("the content's overlay draws its polyline in the pin layer's SVG, where the panel projects its points");
  await shot(page, "host-first-1300-dark");

  // the gizmo of an object of the content (adjust/gizmo.js createGizmo): Move on the ground, x and z; a drag along x's
  // arrow moves it along x alone
  const handles = page.locator('[data-panel="A"] [data-handle]');
  const handleNames = () => handles.evaluateAll((all) => all.map((g) => g.getAttribute("data-handle")).join(" "));
  await page.evaluate(() => window.harness.gizmo("move"));
  if ((await handleNames()) !== "x z") throw new Error(`Move shows the handles ${await handleNames()}`);
  const [pivot] = await project([[0, 0, 0]]);
  const arrow = centreOf(await page.locator('[data-handle="x"]').boundingBox());
  const along = unit([arrow.x - pivot.x, arrow.y - pivot.y]);
  await page.mouse.move(arrow.x, arrow.y);
  await page.mouse.down();
  await page.mouse.move(arrow.x + along[0] * 40, arrow.y + along[1] * 40, { steps: 6 });
  await page.mouse.up();
  const shifted = await page.evaluate(() => window.harness.prop());
  if (!(shifted.position[0] > 1) || shifted.position[1] !== 0 || Math.abs(shifted.position[2]) > 1e-9) throw new Error(`a drag along x moved the prop to ${shifted.position}`);
  // Turn about up: one ring, y; a drag round it turns the prop about y alone
  await page.evaluate(() => window.harness.gizmo("turn"));
  if ((await handleNames()) !== "y") throw new Error(`Turn shows the handles ${await handleNames()}`);
  const [placed] = await project([shifted.position]);
  const turnRing = await page.locator('[data-handle="y"]').boundingBox();
  const radius = turnRing.width / 2;
  await page.mouse.move(placed.x + radius, placed.y);
  await page.mouse.down();
  for (let step = 1; step <= 8; step++) {
    const angle = (step / 8) * (Math.PI / 2);
    await page.mouse.move(placed.x + radius * Math.cos(angle), placed.y - radius * Math.sin(angle));
  }
  await page.mouse.up();
  const turned = await page.evaluate(() => window.harness.gizmo(null));
  const [qx, qy, qz] = turned.quaternion;
  if (Math.abs(qx) > 1e-9 || Math.abs(qz) > 1e-9 || !(Math.abs(qy) > 0.3) || turned.position.join() !== shifted.position.join()) {
    throw new Error(`a drag round the ring left the prop at ${turned.position}, turned ${turned.quaternion}`);
  }
  if (await handles.count()) throw new Error("the gizmo stays after it is put away");
  ok(`a gizmo on an object of the content moves it along x alone (to ${shifted.position[0].toFixed(2)} m) and turns it about up alone, its handles drawn from the panel's camera`);

  const viewer = page.getByRole("application", { name: /^3D view/ });
  const centre = centreOf(await viewer.boundingBox());
  const [origin, ahead, left] = await project([
    [0, 0, 0],
    [0, 0, 10],
    [10, 0, 0],
  ]);
  if (!(ahead.y < origin.y - 10 && Math.abs(ahead.x - origin.x) < 1 && left.x < origin.x - 10)) {
    throw new Error(`+z is not up the screen: origin ${JSON.stringify(origin)}, +z ${JSON.stringify(ahead)}, +x ${JSON.stringify(left)}`);
  }
  const first = await camera();
  if (first.projection !== "orthographic" || !sameWay(lookOf(first), [0, -1, 0])) throw new Error(`the first camera is ${JSON.stringify(first)}`);
  ok("the map looks straight down, orthographic, with +z up the screen");

  // a left drag pans: the point under the press stays under the pointer, the camera keeps its way
  const from = { x: centre.x - 60, y: centre.y + 40 };
  const to = { x: centre.x + 90, y: centre.y - 30 };
  const grabbed = await page.evaluate(({ x, y }) => window.harness.under(x, y), from);
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(to.x, to.y, { steps: 12 });
  await page.mouse.up();
  const panned = await restedCam(null);
  const after = await camera();
  const moved = minus(after.target, first.target);
  if (!(Math.hypot(...moved) > 5) || Math.abs(moved[1]) > 1e-4 || !sameWay(lookOf(after), lookOf(first))) {
    throw new Error(`a left drag took the target by ${moved.map((v) => v.toFixed(3))} and the camera from ${lookOf(first)} to ${lookOf(after)}`);
  }
  const [held] = await project([grabbed]);
  if (apart(held, to) > 6) throw new Error(`the point under the press is at ${JSON.stringify(held)} after a drag to ${JSON.stringify(to)}`);
  if (!EIGHT_FIELDS.test(panned)) throw new Error(`the address's cam is ${panned}`);
  ok(`a left drag pans the target ${Math.hypot(...moved).toFixed(1)} m across XZ, the point under the press staying under the pointer, and keeps the view's way; the address keeps cam=${panned}, with its height`);

  // the wheel lowers the height the map shows
  const height = (cam) => Number(cam.split(",")[7]);
  await page.mouse.move(centre.x, centre.y);
  await page.mouse.wheel(0, -400);
  const zoomed = await restedCam(panned);
  if (!(height(zoomed) < height(panned)) || !sameWay(lookOf(await camera()), lookOf(first))) throw new Error(`the wheel took cam from ${panned} to ${zoomed}`);
  ok(`the wheel lowers the map's height from ${height(panned)} m to ${height(zoomed)} m`);

  // no input turns the view: a right drag, a middle drag, a left drag with each modifier and the arrow keys
  const drags = [
    { button: "right" },
    { button: "middle" },
    { button: "left", modifier: "Shift" },
    { button: "left", modifier: "Control" },
    { button: "left", modifier: "Alt" },
  ];
  for (const { button, modifier } of drags) {
    if (modifier) await page.keyboard.down(modifier);
    await page.mouse.move(centre.x, centre.y);
    await page.mouse.down({ button });
    await page.mouse.move(centre.x + 80, centre.y + 50, { steps: 8 });
    await page.mouse.up({ button });
    if (modifier) await page.keyboard.up(modifier);
    await rest();
    const way = lookOf(await camera());
    if (!sameWay(way, lookOf(first))) throw new Error(`a ${modifier ? `${modifier}+` : ""}${button} drag turned the view to ${way}`);
  }
  await viewer.focus();
  for (const key of ["ArrowLeft", "ArrowUp", "ArrowRight", "ArrowDown"]) await page.keyboard.press(key);
  await rest();
  if (!sameWay(lookOf(await camera()), lookOf(first))) throw new Error("an arrow key turned the view");
  ok("no input turns the view: right, middle and modified left drags and the arrow keys keep it looking straight down");

  // the overlay follows the camera
  const [movedPoint] = await project([[-40, 0, -40]]);
  const redrawn = await line.evaluate((e) => {
    const [x, y] = e.getAttribute("points").split(" ")[0].split(",").map(Number);
    const box = e.ownerSVGElement.getBoundingClientRect();
    return { x: box.left + x, y: box.top + y };
  });
  if (apart(redrawn, movedPoint) > NEAR || apart(redrawn, drawn) < 20) throw new Error(`after the moves the overlay's line starts at ${JSON.stringify(redrawn)}, its point at ${JSON.stringify(movedPoint)}`);
  ok("after the moves the overlay's line is drawn again where the panel projects its points");

  await shot(page, "host-1300-dark");
  const { cam } = await query();
  if (!EIGHT_FIELDS.test(cam ?? "")) throw new Error(`the address's cam is ${cam}`);
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok(`the address keeps an 8-field cam (${cam}) and the console stayed clean`);

  // an orbit over a floor keeps the camera and its target 0.5 m above the ground, never more than 88° from straight
  // above, whatever drags take them
  await page.goto(`${BASE}/__harness/host.html?rig=floor`);
  await page.waitForFunction(() => window.harness);
  await page.evaluate(() => window.harness.release());
  await page.evaluate(() => window.spiffaViewer.ready());
  const orbit = centreOf(await viewer.boundingBox());
  const drags3d = [
    ["left", 0, 300],
    ["left", 0, -300],
    ["right", 0, -250],
    ["right", 0, 250],
    ["left", 200, 400],
  ];
  const lowest = { camera: Infinity, target: Infinity, polar: 0 };
  for (const [button, dx, dy] of drags3d) {
    await page.mouse.move(orbit.x, orbit.y);
    await page.mouse.down({ button });
    await page.mouse.move(orbit.x + dx, orbit.y + dy, { steps: 10 });
    await page.mouse.up({ button });
    await rest();
    const c = await camera();
    const polar = (Math.acos(unit(minus(c.position, c.target))[1]) * 180) / Math.PI;
    Object.assign(lowest, { camera: Math.min(lowest.camera, c.position[1]), target: Math.min(lowest.target, c.target[1]), polar: Math.max(lowest.polar, polar) });
  }
  if (lowest.camera < 0.5 - 1e-6 || lowest.target < 0.5 - 1e-6 || lowest.polar > 88 + 1e-2) throw new Error(`over the floor the camera came to ${JSON.stringify(lowest)}`);
  ok(`an orbit over a floor keeps the camera (lowest ${lowest.camera.toFixed(2)} m) and its target (${lowest.target.toFixed(2)} m) at least 0.5 m above the ground, at most ${lowest.polar.toFixed(1)}° from straight above`);
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
