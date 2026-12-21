// The 2D viewer's panels and compare modes (ui-spec.md section 29, Compare) in headless Chromium against a server of
// its own:
//   - the spike page (harness-pages/osd-compare.html): two OpenSeadragon viewers of a 4096² picture's zoom tiles, synced
//     (image/sync.js) and stacked (image/stack.js): the frames per second while the wipe is dragged and while each mode
//     pans, and the two canvases' offset after a pinch (at most 1 px);
//   - v1 and v2 side by side: zooming A zooms B to the same view, and B leads as A does;
//   - Wipe at 25 % shows B's red box only right of the divider; A/B flip by Space; Onion skin at 50 % blends; Difference
//     is black outside the box and colour inside;
//   - a linked concept (made_from) chosen in B's source Select, 683 × 1024 against 1024 × 1024: drawn at A's width with
//     the muted line, and Difference disabled with its reason;
//   - B's source Select on another reference picture of the version writes p2 with its name, and a reload shows it;
//   - a reload keeps panels, cmp, wipe and p2; an old ?vs=1 is rewritten to p2; Linked's Compare opens two panels;
//   - a version with variant:a…variant:d opens A–D, and Pick on B records a pick and shows "Picked", which the side
//     panel's Pick shows chosen; each panel's Pick sits beside its source Select, with 4 panels and with 2;
//   - at 390 px at most 2 panels, every toolbar control in view, Compare a Select; the console stays clean.
//   node page/tests/image-compare.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/image-compare.smoke.lock node page/tests/image-compare.smoke.mjs
// Screenshots go to page/tests/out/ (image-compare-*.png).
import { copyFileSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";
import { fixtures, launch, notOk, ok, run, sharp, shot, sleep, startServer } from "./harness.mjs";

const SERVER = { port: 7903, tunnelPort: 7904, metrics: 7905 };
const TESTS = dirname(fileURLToPath(import.meta.url));
// the fixtures' colours: v1.png's ground, v2.png's box (100 × 100 at 700, 700 of 1024 × 1024), tall.png's ground
const GROUND = [140, 160, 180];
const RED = [255, 0, 0];
const TALL = [90, 120, 80];
// the box's middle and a point of the ground, in picture units of v1.png and v2.png
const BOX = [750 / 1024, 750 / 1024];
const OFF_BOX = [300 / 1024, 750 / 1024];

let server;
let browser;
const problems = [];

async function newPage(context) {
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  return page;
}

// publishes version 1 of an image asset (or its next) as Claude Code: `files` is [[role, fixture, name?]]
function publish(slug, files) {
  const args = ["publish", slug, "--kind", "image", "--name", slug, "--as", "claude-code"];
  for (const [role, fixture, name = fixture] of files) {
    copyFileSync(join(fixtures(), fixture), join(server.files, name));
    args.push("--file", `${role}=${join(server.files, name)}`);
  }
  run(server.bin, args, { cwd: server.home, env: server.env });
}

// ---- the page

const viewerBox = (page) => page.locator('[role="application"][aria-label^="2D view"]');
const panelBox = (page, label) => viewerBox(page).locator(`[data-panel="${label}"]`);
const toolbar = (page) => page.getByRole("toolbar", { name: "2D viewer" });
const panelsGroup = (page) => toolbar(page).getByRole("radiogroup", { name: "Panels" }).or(toolbar(page).getByRole("group", { name: "Panels" }));
const compareGroup = (page) => toolbar(page).getByRole("radiogroup", { name: "Compare" }).or(toolbar(page).getByRole("group", { name: "Compare" }));
// a mode's button in Compare, a radio or a pressed button
const modeButton = (page, name) => compareGroup(page).getByRole("radio", { name }).or(compareGroup(page).getByRole("button", { name }));
const sourceTrigger = (page, label) => panelBox(page, label).locator('[data-slot="select-trigger"]');
const sourceList = (page, label) => page.getByRole("listbox", { name: `Panel ${label} sources` });
const query = (page) => Object.fromEntries(new URL(page.url()).searchParams);

// every panel of the viewer drawn
async function drawn(page, labels) {
  for (const label of labels) await panelBox(page, label).and(page.locator('[data-phase="ready"]')).waitFor({ timeout: 60_000 });
  await page.locator('[role="application"][aria-label^="2D view"][aria-busy="false"]').waitFor({ timeout: 60_000 });
  await sleep(500);
}

// the colours of `box` (a locator) at points of its picture, [x, y] in picture units of a square picture fitted in it,
// [[r, g, b], …]
async function colours(box, points) {
  const { data, info } = await sharp(await box.screenshot()).raw().toBuffer({ resolveWithObject: true });
  const { width, height } = await box.boundingBox();
  const scale = info.width / width;
  const side = Math.min(width, height);
  const [left, top] = [(width - side) / 2, (height - side) / 2];
  return points.map(([x, y]) => {
    const at = (Math.floor((top + y * side) * scale) * info.width + Math.floor((left + x * side) * scale)) * info.channels;
    return [data[at], data[at + 1], data[at + 2]];
  });
}
const near = (a, b, by = 8) => a.every((v, i) => Math.abs(v - b[i]) <= by);

// the view a panel shows (its data-view: x, y and w in picture units)
const viewOf = (page, label) => panelBox(page, label).getAttribute("data-view");

// what hides or garbles panel `label`'s header: a clip, an opacity, a blend or a hidden visibility on it or on an element
// round it inside the viewer's box (a compare mode's style belongs on the picture, never on the source Select); [] for
// none
const headerHidden = (page, label) =>
  sourceTrigger(page, label).evaluate((el) => {
    const found = [];
    for (let at = el; at && at.getAttribute("role") !== "application"; at = at.parentElement) {
      const style = getComputedStyle(at);
      if (style.clipPath !== "none") found.push(`clip-path ${style.clipPath}`);
      if (Number(style.opacity) < 1) found.push(`opacity ${style.opacity}`);
      if (style.mixBlendMode !== "normal") found.push(`mix-blend-mode ${style.mixBlendMode}`);
      if (style.visibility !== "visible") found.push(`visibility ${style.visibility}`);
    }
    return found;
  });
async function headersShown(page, mode) {
  for (const label of ["A", "B"]) {
    const hidden = await headerHidden(page, label);
    if (hidden.length) throw new Error(`${mode}: panel ${label}'s header is styled by the mode: ${hidden.join(", ")}`);
  }
}

// In Difference, a row of the viewer's box across the pictures, at `y` of the picture (where both are the same ground):
// every pixel is black (the pictures over each other) or the box's own ground round them (sampled at its left edge),
// bar a pixel or two of edge at each side; a band of anything else is the panels' pictures out of line. The count of
// other pixels, and the row's x range of black
async function edgeRow(box, y) {
  const { data, info } = await sharp(await box.screenshot()).raw().toBuffer({ resolveWithObject: true });
  const { width, height } = await box.boundingBox();
  const scale = info.width / width;
  const side = Math.min(width, height);
  const row = Math.floor(((height - side) / 2 + y * side) * scale);
  const px = (x) => {
    const at = (row * info.width + x) * info.channels;
    return [data[at], data[at + 1], data[at + 2]];
  };
  const ground = px(Math.round(12 * scale));
  let other = 0;
  let [from, to] = [null, null];
  for (let x = Math.round(12 * scale); x < info.width - Math.round(12 * scale); x++) {
    const c = px(x);
    if (near(c, [0, 0, 0], 6)) {
      from ??= x;
      to = x;
    } else if (!near(c, ground, 6)) other++;
  }
  return { other, from, to };
}

async function chooseSource(page, label, name) {
  await sourceTrigger(page, label).click();
  await sourceList(page, label).getByRole("option", { name }).click();
  await sourceList(page, label).waitFor({ state: "detached" });
}

// ---- the spike page: two synced, stacked viewers of a 4096² picture's zoom tiles

async function spikePage() {
  const out = await build({
    entryPoints: [join(TESTS, "harness-pages", "osd-compare.jsx")],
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

async function spike(context, dzi) {
  const page = await newPage(context);
  const script = await spikePage();
  await page.route(`${server.base}/__harness/**`, (route) => {
    const name = new URL(route.request().url()).pathname.slice("/__harness/".length);
    if (name === "osd-compare.html") return route.fulfill({ contentType: "text/html", body: readFileSync(join(TESTS, "harness-pages", "osd-compare.html")) });
    if (name === "osd-compare.js") return route.fulfill({ contentType: "text/javascript", body: script });
    return route.fulfill({ status: 404, body: "" });
  });
  await page.goto(`${server.base}/__harness/osd-compare.html?dzi=${encodeURIComponent(dzi)}`);
  await page.waitForFunction(() => window.spike?.ready, null, { timeout: 60_000 });
  const rows = [];
  for (const mode of ["wipe", "onion", "diff", "alpha"]) {
    const fps = await page.evaluate((m) => window.spike.measure(m, "pan"), mode);
    rows.push(`${mode} pan ${fps.toFixed(0)} fps`);
  }
  rows.push(`wipe drag ${(await page.evaluate(() => window.spike.measure("wipe", "drag"))).toFixed(0)} fps`);
  const offset = await page.evaluate(() => window.spike.pinch());
  if (!(offset <= 1)) throw new Error(`the spike: the canvases are ${offset} px apart after a pinch`);
  await page.close();
  ok(`the spike page in headless Chromium (software GL; the phones are recorded in the report): ${rows.join(", ")}; ${offset.toFixed(2)} px apart after a pinch`);
}

// ---- the compare modes on v1 and v2 of `pair`

async function sideBySide(page) {
  await page.goto(`${server.base}/a/pair/v/2?panels=2&p2=pair~1~image~~v1.png`);
  await drawn(page, ["A", "B"]);
  const [a, b] = [await viewOf(page, "A"), await viewOf(page, "B")];
  if (!a || a !== b) throw new Error(`side by side, fitted: A shows ${a}, B ${b}`);
  const box = await panelBox(page, "A").boundingBox();
  await page.mouse.move(box.x + box.width * 0.7, box.y + box.height * 0.5);
  await page.mouse.wheel(0, -600);
  await page.waitForFunction((was) => document.querySelector('[data-panel="A"]').dataset.view !== was, a);
  await sleep(1200);
  const zoomedA = await viewOf(page, "A");
  if ((await viewOf(page, "B")) !== zoomedA) throw new Error(`zooming A: A shows ${zoomedA}, B ${await viewOf(page, "B")}`);
  // B leads as A does
  const boxB = await panelBox(page, "B").boundingBox();
  await page.mouse.move(boxB.x + boxB.width / 2, boxB.y + boxB.height / 2);
  await page.mouse.down();
  await page.mouse.move(boxB.x + boxB.width / 2 - 80, boxB.y + boxB.height / 2 - 40, { steps: 6 });
  await page.mouse.up();
  await sleep(1200);
  const pannedB = await viewOf(page, "B");
  if (pannedB === zoomedA || (await viewOf(page, "A")) !== pannedB) throw new Error(`panning B: B shows ${pannedB}, A ${await viewOf(page, "A")}`);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "image-compare-side-1440-dark");
  ok(`v2 and v1 side by side: zooming A shows B the same view (${zoomedA}), and panning B moves A with it (${pannedB})`);
}

async function modes(page) {
  // B is v2, with its red box; A is v1's ground
  await page.goto(`${server.base}/a/pair/v/1?panels=2&p2=pair~2~image~~v2.png&cmp=wipe&wipe=0.25`);
  await drawn(page, ["A", "B"]);
  const box = viewerBox(page);
  let [inBox, left] = await colours(box, [BOX, [0.15, 0.5]]);
  if (!near(inBox, RED) || !near(left, GROUND)) throw new Error(`wipe at 25 %: the box's middle ${inBox}, left of the divider ${left}`);
  // the divider moved right of the box with → hides it
  const slider = box.getByRole("slider", { name: "Wipe" });
  await slider.focus();
  for (let i = 0; i < 12; i++) await page.keyboard.press("ArrowRight");
  await page.waitForURL((u) => u.searchParams.get("wipe") === "0.85");
  await sleep(300);
  [inBox] = await colours(box, [BOX]);
  if (!near(inBox, GROUND)) throw new Error(`wipe at 85 %: the box's middle ${inBox}`);
  await page.reload();
  await drawn(page, ["A", "B"]);
  const kept = query(page);
  if (kept.panels !== "2" || kept.cmp !== "wipe" || kept.wipe !== "0.85" || kept.p2 !== "pair~2~image~~v2.png") throw new Error(`a reload: ${page.url()}`);
  await page.evaluate(() => scrollTo(0, 0));
  await headersShown(page, "wipe at 85 %");
  await shot(page, "image-compare-wipe-1440-dark");
  ok("Wipe at 25 % shows B's red box right of the divider and A's ground left of it; → moves the divider to 85 %, over the box, and leaves both headers whole; a reload keeps panels, cmp, wipe and p2");

  await modeButton(page, "A/B flip").click();
  await page.waitForURL((u) => u.searchParams.get("cmp") === "flip");
  await sleep(300);
  [inBox] = await colours(box, [BOX]);
  if (!near(inBox, GROUND)) throw new Error(`A/B flip on A: the box's middle ${inBox}`);
  await box.focus();
  await page.keyboard.press("Space");
  await box.locator("[data-flip]").getByText("B", { exact: true }).waitFor();
  await sleep(300);
  [inBox] = await colours(box, [BOX]);
  if (!near(inBox, RED)) throw new Error(`A/B flip on B: the box's middle ${inBox}`);
  await shot(page, "image-compare-flip-1440-dark");
  ok("A/B flip shows A's ground, and Space shows B's red box with the Chip B");

  await modeButton(page, "Onion skin").click();
  await page.waitForURL((u) => u.searchParams.get("cmp") === "onion");
  await page.getByRole("slider", { name: "B" }).waitFor();
  await sleep(300);
  [inBox, left] = await colours(box, [BOX, OFF_BOX]);
  const half = RED.map((v, i) => (v + GROUND[i]) / 2);
  if (!near(inBox, half, 10) || !near(left, GROUND)) throw new Error(`Onion skin at 50 %: the box's middle ${inBox} (want ${half}), the ground ${left}`);
  await headersShown(page, "Onion skin");
  await shot(page, "image-compare-onion-1440-dark");
  ok(`Onion skin at 50 % blends B's box over A's ground: ${inBox}, and leaves both headers whole`);

  await modeButton(page, "Difference").click();
  await page.waitForURL((u) => u.searchParams.get("cmp") === "diff");
  await sleep(300);
  [inBox, left] = await colours(box, [BOX, OFF_BOX]);
  const apart = RED.map((v, i) => Math.abs(v - GROUND[i]));
  if (!near(inBox, apart) || !near(left, [0, 0, 0])) throw new Error(`Difference: the box's middle ${inBox} (want ${apart}), the ground ${left}`);
  await headersShown(page, "Difference");
  // the toolbar lost Onion skin's Slider, and the box its height: the panels still line up to the picture's edges
  const edges = await edgeRow(box, 0.3);
  if (edges.other > 4 || edges.from === null) throw new Error(`Difference after Onion skin: ${edges.other} pixels at the pictures' edges are neither black nor the box's ground (black from x=${edges.from} to ${edges.to})`);
  const [viewA, viewB] = [await viewOf(page, "A"), await viewOf(page, "B")];
  if (viewA !== viewB) throw new Error(`Difference after Onion skin: A shows ${viewA}, B ${viewB}`);
  // and after the window's width changes
  await page.setViewportSize({ width: 1240, height: 900 });
  await sleep(800);
  const narrow = await edgeRow(box, 0.3);
  await page.setViewportSize({ width: 1440, height: 900 });
  await sleep(800);
  if (narrow.other > 4 || narrow.from === null) throw new Error(`Difference at 1240 px: ${narrow.other} pixels at the pictures' edges are neither black nor the box's ground`);
  await shot(page, "image-compare-diff-1440-dark");
  ok(`Difference is black outside the box (${left}) and the colours' difference inside (${inBox}), black to the pictures' edges after the toolbar's height and the window's width change (${edges.other} and ${narrow.other} edge pixels), and leaves both headers whole`);
}

// a linked concept of another shape chosen as panel B
async function concept(page) {
  await page.goto(`${server.base}/a/pair/v/2?panels=2&p2=pair~1~image~~v1.png&cmp=diff`);
  await drawn(page, ["A", "B"]);
  await sourceTrigger(page, "B").click();
  const options = (await sourceList(page, "B").getByRole("option").allInnerTexts()).map((t) => t.trim().split("\n")[0]);
  if (!options.includes("Concept · concept-char-06 v1")) throw new Error(`B's sources: ${JSON.stringify(options)}`);
  await page.keyboard.press("Escape");
  await chooseSource(page, "B", /^Concept · concept-char-06 v1/);
  await page.waitForURL((u) => u.searchParams.get("p2") === "concept-char-06~1~image~~tall.png");
  await drawn(page, ["A", "B"]);
  await page.getByText("B is 683 × 1024, shown at A's width (1024 px)", { exact: true }).waitFor();
  const diff = modeButton(page, "Difference");
  if (!(await diff.isDisabled())) throw new Error("Difference is not disabled for a 683 × 1024 B against a 1024 × 1024 A");
  await diff.locator("xpath=..").hover();
  await page.getByRole("tooltip").getByText("Difference needs two pictures of the same shape").waitFor();
  // side by side while Difference cannot serve: B's tall ground at A's width, from the top left
  const [b] = await colours(panelBox(page, "B"), [[0.3, 0.3]]);
  if (!near(b, TALL)) throw new Error(`B, tall.png at A's width: ${b}`);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "image-compare-concept-1440-dark");
  ok("B's source Select lists Concept · concept-char-06 v1 (made_from); chosen, tall.png shows at A's width with the muted line, and Difference is disabled with its reason");
}

// another reference picture of the version on screen as panel B
async function pictureSource(page) {
  await page.goto(`${server.base}/a/pair/v/2?panels=2&p2=pair~1~image~~v1.png`);
  await drawn(page, ["A", "B"]);
  await chooseSource(page, "B", /^back view\.png/);
  await page.waitForURL((u) => u.searchParams.get("p2") === "pair~2~reference~~back view.png");
  await drawn(page, ["A", "B"]);
  await page.reload();
  await drawn(page, ["A", "B"]);
  const [b] = await colours(panelBox(page, "B"), [[0.5, 0.5]]);
  if (query(page).p2 !== "pair~2~reference~~back view.png" || !near(b, TALL)) throw new Error(`a reload of ${page.url()}: B's middle ${b}`);
  ok("B's source Select on the version's other reference picture writes p2=pair~2~reference~~back view.png, and a reload shows it");
}

// the older `vs` key, and Linked's Compare
async function addresses(page) {
  await page.goto(`${server.base}/a/pair/v/2?vs=1`);
  await page.waitForURL((u) => u.searchParams.get("p2") === "pair~1~image~~v1.png" && !u.searchParams.has("vs"));
  await drawn(page, ["A", "B"]);
  ok(`an old ?vs=1 is rewritten to ${new URL(page.url()).search}`);

  await page.goto(`${server.base}/a/pair/v/2`);
  await drawn(page, ["A"]);
  await page.getByRole("button", { name: "Compare with concept-char-06" }).click();
  await page.waitForURL((u) => u.searchParams.get("panels") === "2" && u.searchParams.get("p2") === "concept-char-06~1~image~~tall.png");
  await drawn(page, ["A", "B"]);
  ok(`Linked's Compare on an image asset opens two panels: ${new URL(page.url()).search}`);
}

// candidates A–D, and Pick on B
async function candidates(page) {
  await page.goto(`${server.base}/a/round/v/1`);
  await drawn(page, ["A", "B", "C", "D"]);
  const q = query(page);
  const roles = [1, 2, 3, 4].map((i) => q[`p${i}`]?.split("~")[2]);
  if (q.panels !== "4" || roles.join() !== "variant:a,variant:b,variant:c,variant:d") throw new Error(`the round: ${page.url()}`);
  await panelBox(page, "B").getByRole("button", { name: "Pick", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Pick B" });
  await dialog.getByRole("textbox", { name: "Comment (optional)" }).fill("B reads best.");
  await dialog.getByRole("button", { name: "Pick", exact: true }).click();
  await panelBox(page, "B").getByText("Picked", { exact: true }).waitFor({ timeout: 10_000 });
  const v1 = await server.owner("GET", "/api/assets/round/-/versions/1");
  const last = v1.picks.at(-1);
  if (last?.file !== v1.files.find((f) => f.role === "variant:b").id || last.body !== "B reads best.") throw new Error(`Pick on B: ${JSON.stringify(v1.picks)}`);
  // the side panel's Pick shows the version's pick chosen
  const sideB = page.getByRole("radiogroup", { name: "Pick" }).getByRole("radio", { name: /^B/ });
  for (const end = Date.now() + 10_000; !(await sideB.isChecked()); await sleep(250)) {
    if (Date.now() > end) throw new Error("the side panel's Pick does not show B chosen after the pick");
  }
  await pickBesideSource(page, ["A", "B", "C", "D"]);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "image-compare-candidates-1440-dark");
  await page.goto(`${server.base}/a/round/v/1?panels=2`);
  await drawn(page, ["A", "B"]);
  await pickBesideSource(page, ["A", "B"]);
  if (!(await sideB.isChecked())) throw new Error("the side panel's Pick does not show B chosen once the page is loaded again");
  ok("a version with variant:a…variant:d opens A–D, and Pick on B records the pick and shows Picked; the side panel's Pick shows B chosen; each panel's Pick sits beside its source Select, with 4 panels and with 2");
}

// each of the panels' Pick on the row of its source Select (their middles within 4 px)
async function pickBesideSource(page, labels) {
  for (const label of labels) {
    const box = panelBox(page, label);
    const pick = await box.getByRole("button", { name: "Pick", exact: true }).boundingBox();
    const source = await box.getByRole("button", { name: new RegExp(`Panel ${label} source`) }).boundingBox();
    const middle = (b) => b.y + b.height / 2;
    if (Math.abs(middle(pick) - middle(source)) > 4) throw new Error(`panel ${label}'s Pick at ${JSON.stringify(pick)} is not beside its source Select at ${JSON.stringify(source)}`);
  }
}

async function phone(context) {
  const page = await newPage(context);
  await page.goto(`${server.base}/a/round/v/1`);
  await drawn(page, ["A", "B"]);
  const panels = await viewerBox(page).locator("[data-panel]").count();
  const offered = await panelsGroup(page).locator("button, [role=radio]").count();
  if (panels !== 2 || offered !== 2) throw new Error(`at 390 px: ${panels} panels, Panels offers ${offered}`);
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the round scrolls sideways at 390 px");
  // every control of the toolbar in view, Compare a Select
  const out = await toolbar(page).evaluate((el) =>
    [...el.querySelectorAll("button")].filter((c) => c.getBoundingClientRect().left < 0 || c.getBoundingClientRect().right > innerWidth).map((c) => c.textContent.trim()),
  );
  if (out.length || !(await toolbar(page).getByRole("button", { name: /Compare/ }).isVisible())) throw new Error(`the round's toolbar at 390 px: out of view ${JSON.stringify(out)}`);
  await shot(page, "image-compare-candidates-390-dark");
  await page.goto(`${server.base}/a/pair/v/1?panels=2&p2=pair~2~image~~v2.png&cmp=wipe`);
  await drawn(page, ["A", "B"]);
  await shot(page, "image-compare-wipe-390-dark");
  await page.close();
  ok("at 390 px the round shows 2 panels, Panels offers 1–2, every toolbar control is in view with Compare a Select, and nothing scrolls sideways");
}

try {
  server = await startServer("image-compare", SERVER);
  publish("pair", [["image", "v1.png"]]);
  publish("pair", [
    ["image", "v2.png"],
    ["reference", "small.png", "front.png"],
    ["reference", "tall.png", "back view.png"],
  ]);
  publish("concept-char-06", [["image", "tall.png"]]);
  await server.owner("POST", "/api/links", { from: "pair", to: "concept-char-06", type: "made_from" });
  publish("round", [
    ["variant:a", "v1.png", "a.png"],
    ["variant:b", "v2.png", "b.png"],
    ["variant:c", "small.png", "c.png"],
    ["variant:d", "tall.png", "d.png"],
  ]);
  publish("sheet", [["image", "big.png"]]);

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  for (let until = Date.now() + 120_000; ; await sleep(500)) {
    const { files } = await server.owner("GET", "/api/assets/sheet/-/versions/1");
    if (files[0].tiles?.state === "done") {
      await spike(context, `/api/tiles/${files[0].tiles.hash}/image.dzi`);
      break;
    }
    if (Date.now() > until) throw new Error(`big.png's tiles: ${JSON.stringify(files[0].tiles)}`);
  }
  const page = await newPage(context);
  await sideBySide(page);
  await modes(page);
  await concept(page);
  await pictureSource(page);
  await addresses(page);
  await candidates(page);
  await phone(await browser.newContext({ viewport: { width: 390, height: 844 } }));
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
