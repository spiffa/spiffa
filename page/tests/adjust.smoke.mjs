// Adjust in the 3D viewer (ui-spec.md section 18, "Adjust") in headless Chromium, drawing WebGL2 on SwiftShader, against
// a seeded server of its own: parts (v1 parts-v1.glb, v2 parts-v2.glb, each with fixtures.mjs's parts.json), box
// (box.glb), and the fake profile (tests/profiles/fake), registered and recorded by the owner.
//   node page/tests/adjust.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/adjust.smoke.lock node page/tests/adjust.smoke.mjs
// Screenshots go to page/tests/out/.
import { copyFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { addProfile, BLANK, buildProfile, draftSaved, dropDraftDeletes, fixtures, HANG, launch, notOk, OUT, ok, ownKey, pngInfo, project, run, seedModel, sharp, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, so there is no tunnel
const PORT = 7778;
const TUNNEL_PORT = 7779;
const METRICS = 7780;
const BASE = `http://127.0.0.1:${PORT}`;
const THREADS = (url) => url.pathname === `/api/assets/parts/-/threads`;
// what the Card says while its Send has no answer
const UNANSWERED = "Its Send got no answer: send it again as it is, or Reset all to drop it.";

let server;
let browser;
let context;
let page;
// the fake profile's recorded build, as the address names it
let FAKE;
const problems = [];

async function until(check, what) {
  const end = Date.now() + HANG;
  let last;
  for (;;) {
    last = await check();
    if (last === true) return;
    if (Date.now() > end) throw new Error(`${what}${last !== false && last !== undefined ? `: ${last}` : ""}`);
    await sleep(100);
  }
}

async function newPage(options = {}) {
  const p = await (options.context ?? context).newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && !(m.text().includes("Failed to load resource") && p.aborted) && problems.push(m.text()));
  return p;
}

const owner = (...args) => server.owner(...args);
const threadsOf = (slug) => owner("GET", `/api/assets/${slug}/-/threads`);
const adjustDrafts = async (slug) => (await owner("GET", `/api/drafts?asset=${slug}`)).map((d) => ({ ...d, key: ownKey(d.key) })).filter((d) => /^new:.+\/\d+:adjust:[0-9a-f-]+$/.test(d.key));

// the viewer's canvas box, a panel, the toolbar, the Adjust Card, a handle of the gizmo on a panel
const viewerBox = (p) => p.getByRole("application", { name: /^3D view/ });
const panel = (p, label = "A") => viewerBox(p).locator(`[data-panel="${label}"]`);
const toolbar = (p) => p.getByRole("toolbar", { name: "3D viewer" });
const adjustButton = (p) => toolbar(p).getByRole("button", { name: "Adjust" });
const card = (p) => p.getByRole("region", { name: "Adjust" });
// the Tooltip's trigger round a toolbar button (Toolbar.jsx), which carries a disabled button's reason
const wrapperOf = (button) => button.locator("xpath=ancestor::*[@data-slot='tooltip-trigger'][1]");
const handles = (p, label = "A") => panel(p, label).locator("[data-handle]");

async function review(p, path) {
  await p.goto(BASE + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
}

async function drawn(p, what = p.url()) {
  await p.waitForFunction(() => window.spiffaViewer);
  await p.evaluate(() => window.spiffaViewer.ready());
  const { spread } = await pngInfo(await viewerBox(p).screenshot());
  if (!(spread > BLANK)) throw new Error(`${what}: the viewer is blank (grey levels spread ${spread.toFixed(2)})`);
}

// panel A's picture as spiffaViewer captures it (the render alone, no handles over it)
async function capture(p) {
  await p.evaluate(() => window.spiffaViewer.ready());
  const url = await p.evaluate(() => window.spiffaViewer.capture({ width: 480, height: 480 }));
  return Buffer.from(url.slice(url.indexOf(",") + 1), "base64");
}

// the share of two pictures' pixels that differ by more than a little
async function differing(a, b) {
  const [x, y] = await Promise.all([a, b].map((png) => sharp(png).ensureAlpha().raw().toBuffer()));
  if (x.length !== y.length) return 1;
  let n = 0;
  for (let i = 0; i < x.length; i += 4) {
    if (Math.max(Math.abs(x[i] - y[i]), Math.abs(x[i + 1] - y[i + 1]), Math.abs(x[i + 2] - y[i + 2])) > 8) n++;
  }
  return n / (x.length / 4);
}

// Adjust on, its Card shown, and a part chosen in it
async function openAdjust(p) {
  await adjustButton(p).click();
  await card(p).waitFor();
}
async function choose(p, name) {
  await card(p).getByRole("button", { name: /Part/ }).click();
  await p.getByRole("option", { name, exact: true }).click();
  await p.getByRole("listbox", { name: "Parts" }).waitFor({ state: "detached" });
  await card(p).getByText("in Blender's axes").waitFor();
}
// a screenshot of the page from its top, with the toolbar
async function pageShot(p, name) {
  await p.evaluate(() => scrollTo(0, 0));
  await shot(p, name);
}
const press = (p, name) => card(p).getByRole("button", { name, exact: true }).click();

// the one Adjust draft of an asset on the server, once `check(draft)` holds
async function draftWhen(slug, check, what) {
  let draft;
  await until(
    async () => {
      const list = await adjustDrafts(slug);
      draft = list[0];
      return (list.length === 1 && Boolean(check(draft))) || JSON.stringify(list);
    },
    what,
  );
  return draft;
}

const near = (a, b, eps = 1e-6) => a.length === b.length && a.every((v, i) => Math.abs(v - b[i]) <= eps);
const mirrored = ([x, y, z, w]) => [x, -y, -z, w];
const SIN = Math.sin((7.5 * Math.PI) / 180);
const COS = Math.cos((7.5 * Math.PI) / 180);

// ---- the toolbar at 1440 px, with every control a version with a parts file has

// the toolbar's controls in ui-spec's order (section 18); Compare shows with 2 panels
const CONTROLS = ["Profile", "About this look", "Settings", "View", "Ortho", "Views", "LOD", "Distance", "Section", "Show", "Lineup", "Stand", "Stand options", "Turntable", "Panels", "Compare", "Pin", "Notes", "Adjust", "Screenshot"];

// the toolbar's controls (a group of buttons, such as Panels, as one) by name, each in view, in reading order, none
// over another, and the row not scrolled sideways
async function fits(p, what, compare) {
  await p.evaluate(() => scrollTo(0, 0));
  const { units, bar, width, height } = await toolbar(p).evaluate((el) => {
    const box = (e) => {
      const { left, right, top, bottom } = e.getBoundingClientRect();
      return { left, right, top, bottom };
    };
    // the ScrollShadow the row scrolls in
    const scroller = el.parentElement;
    return {
      units: [...el.querySelectorAll('button, [role="radiogroup"], [role="group"]')]
        .filter((u) => u.parentElement.closest('[role="radiogroup"], [role="group"], [role="toolbar"]') === el)
        .map((u) => ({ name: u.getAttribute("aria-label") ?? u.querySelector("label")?.textContent ?? u.textContent.trim(), ...box(u) })),
      bar: { ...box(scroller), sideways: scroller.scrollWidth > scroller.clientWidth },
      width: innerWidth,
      height: innerHeight,
    };
  });
  const wanted = CONTROLS.filter((name) => compare || name !== "Compare");
  const middle = (u) => (u.top + u.bottom) / 2;
  const over = (a, b) => Math.min(a.right, b.right) - Math.max(a.left, b.left) > 1 && Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 1;
  const out = units.filter((u) => u.left < Math.max(0, bar.left) - 1 || u.right > Math.min(width, bar.right) + 1 || u.top < 0 || u.bottom > height);
  // a control on the row of the one before it (their middles within 8 px) stands right of it, else on a row below
  const sameRow = (u, i) => Math.abs(middle(u) - middle(units[i - 1])) < 8;
  const disordered = units.filter((u, i) => i > 0 && !(sameRow(u, i) ? u.left >= units[i - 1].right - 1 : middle(u) > middle(units[i - 1])));
  const overlapping = units.flatMap((a, i) => units.slice(i + 1).filter((b) => over(a, b)).map((b) => `${a.name}/${b.name}`));
  if (units.map((u) => u.name).join() !== wanted.join() || bar.sideways || out.length || disordered.length || overlapping.length) {
    const where = units.map((u) => `${u.name} ${Math.round(u.left)}-${Math.round(u.right)}@${Math.round(u.top)}`);
    throw new Error(
      `${what}: the toolbar (${Math.round(bar.left)}-${Math.round(bar.right)}${bar.sideways ? ", scrolling sideways" : ""}) holds ${where.join(", ")}; out of view: ${out.map((u) => u.name)}; out of order: ${disordered.map((u) => u.name)}; over each other: ${overlapping}`,
    );
  }
  // the rows it takes
  return 1 + units.filter((u, i) => i > 0 && !sameRow(u, i)).length;
}

async function toolbarFits() {
  await review(page, "/a/parts/v/1");
  await drawn(page);
  const rows = await fits(page, "parts v1");
  await review(page, "/a/parts/v/1?panels=2&p2=parts~1~model~three");
  await drawn(page);
  const rowsTwo = await fits(page, "parts v1 on 2 panels", true);
  ok(
    `at 1440 px the toolbar holds every control in ui-spec's order, each in view and none over another, the row not scrolled sideways: in ${rows} rows, and with 2 panels and Compare in ${rowsTwo}`,
  );
}

// ---- parts v1: a parts file that does not fit, the part list, a step turn and its mirror, a drag, a reload, a Send
// whose answer is lost

// the publish check keeps a parts file that names a node the model lacks off the server, so the page is given one: v1's
// parts file as its address answers it, with shoe_L's node renamed
async function notFitting() {
  const { files } = await owner("GET", "/api/assets/parts/-/versions/1");
  const { hash } = files.find((f) => f.role === "parts");
  const blob = `${BASE}/api/blobs/${hash}`;
  const file = await (await fetch(blob)).json();
  file.parts.find((p) => p.name === "shoe_L").nodes = ["shoe_X"];
  await page.route(blob, (route) => route.fulfill({ contentType: "application/json", body: JSON.stringify(file) }));
  try {
    await review(page, "/a/parts/v/1");
    await drawn(page);
    await until(() => adjustButton(page).isDisabled(), "Adjust is not disabled");
    // the wrapper that carries the reason takes Tab while it does
    if ((await wrapperOf(adjustButton(page)).getAttribute("tabindex")) !== "0") throw new Error("the disabled Adjust's wrapper takes no Tab");
    // a tooltip opens on hover once the pointer is in use: a press on the page's heading first
    await page.getByRole("heading", { name: "Parts", level: 1 }).click();
    const b = await adjustButton(page).boundingBox();
    await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
    await page
      .getByRole("tooltip")
      .filter({ hasText: "The parts file does not fit this model: part shoe_L, node shoe_X: the model has no node of that path or name." })
      .waitFor();
  } finally {
    await page.unroute(blob);
  }
  ok("a parts file that names a node the model lacks shows Adjust disabled, its tooltip naming the part and the node, its wrapper a Tab stop");
}

async function partList() {
  await review(page, "/a/parts/v/1");
  await drawn(page);
  // an enabled Adjust is one Tab stop: its tooltip's wrapper is none
  if ((await wrapperOf(adjustButton(page)).getAttribute("tabindex")) !== "-1") throw new Error("the enabled Adjust's wrapper is a Tab stop of its own");
  await openAdjust(page);
  await card(page).getByRole("button", { name: /Part/ }).click();
  const names = await page.getByRole("listbox", { name: "Parts" }).getByRole("option").allInnerTexts();
  await page.keyboard.press("Escape");
  if (names.map((n) => n.trim()).join(" ") !== "body head hand_L hand_R shoe_L shoe_R") throw new Error(`the parts listed: ${JSON.stringify(names)}`);
  if ((await adjustDrafts("parts")).length) throw new Error("opening Adjust made a draft");
  ok("Adjust on parts v1 is one Tab stop and opens its Card, the part list the parts file's six parts; nothing is a draft before a change");
}

async function turnTwist() {
  const before = await capture(page);
  await choose(page, "shoe_L");
  await handles(page).first().waitFor();
  if ((await handles(page).count()) !== 3) throw new Error(`${await handles(page).count()} handles on panel A`);
  await card(page).getByRole("radio", { name: "15°" }).click();
  await press(page, "Twist +");
  await card(page).getByText("X 0.0° Y −15.0° Z 0.0°").waitFor();
  const draft = await draftWhen("parts", (d) => d.data?.parts?.shoe_R, "no Adjust draft with shoe_L and its mirror");
  const { shoe_L: left, shoe_R: right } = draft.data.parts;
  if (
    !draft.key.startsWith("new:parts/1:adjust:") ||
    draft.data.mirror !== true ||
    !near(left.q, [0, 0, SIN, COS]) ||
    !near(right.q, mirrored(left.q)) ||
    !near(left.t, [0, 0, 0]) ||
    right.s !== 1
  )
    throw new Error(`the draft after Twist +15° on shoe_L: ${JSON.stringify(draft)}`);
  const after = await capture(page);
  const moved = await differing(before, after);
  if (!(moved > 0.0005)) throw new Error(`the shoes turned, and the panel's picture differs at ${(moved * 100).toFixed(3)} % of its pixels`);
  // shoe_R, chosen, reads the mirrored turn
  await choose(page, "shoe_R");
  await card(page).getByText("X 0.0° Y 15.0° Z 0.0°").waitFor();
  await choose(page, "shoe_L");
  await pageShot(page, "adjust-1440-dark");
  await card(page).screenshot({ path: join(OUT, "adjust-card-1440-dark.png") });
  ok(
    `Turn 15° Twist + on shoe_L: the readout says Y −15.0°, shoe_R turned the mirrored way (Y 15.0°, q ${right.q.map((v) => v.toFixed(4))}); its draft ${draft.key.slice(0, 22)}… holds both; the panel shows them turned (${(moved * 100).toFixed(2)} % of its pixels)`,
  );
}

// a handle's spot on the page, `share` of the way along its arrow, and where its arrow points to there
async function arrowOf(p, axis) {
  return panel(p)
    .locator(`[data-handle="${axis}"] path`)
    .last()
    .evaluate((path) => {
      const [[x0, y0], [x1, y1]] = [...path.getAttribute("d").matchAll(/[ML](-?[\d.]+),(-?[\d.]+)/g)].slice(0, 2).map((m) => [Number(m[1]), Number(m[2])]);
      const r = path.ownerSVGElement.getBoundingClientRect();
      return { from: { x: r.left + x0, y: r.top + y0 }, to: { x: r.left + x1, y: r.top + y1 } };
    });
}

async function dragHandle() {
  await viewerBox(page).focus();
  await page.keyboard.press("w");
  await until(async () => (await card(page).getByRole("radio", { name: "Move" }).getAttribute("aria-checked")) === "true", "W did not choose Move");
  const { from, to } = await arrowOf(page, "side");
  const at = (share) => ({ x: from.x + (to.x - from.x) * share, y: from.y + (to.y - from.y) * share });
  await page.mouse.move(at(0.4).x, at(0.4).y);
  await page.mouse.down();
  await page.mouse.move(at(0.9).x, at(0.9).y, { steps: 8 });
  await page.mouse.up();
  const draft = await draftWhen("parts", (d) => Math.hypot(...d.data.parts.shoe_L.t) > 0.005, "the drag did not move shoe_L");
  const { shoe_L: left, shoe_R: right } = draft.data.parts;
  // along shoe_L's side axis, which its twist turned 15° about its length (z)
  const along = Math.hypot(...left.t);
  const side = [Math.cos((15 * Math.PI) / 180), Math.sin((15 * Math.PI) / 180), 0];
  if (!near(left.t.map((v) => v / along), side, 0.01) || !near(right.t, [-left.t[0], left.t[1], left.t[2]], 1e-9) || !near(left.q, [0, 0, SIN, COS]))
    throw new Error(`after a drag along shoe_L's side arrow: ${JSON.stringify(draft.data.parts)}`);
  // E: rings; Esc hides the handles
  await page.keyboard.press("e");
  await until(async () => /Z$/.test((await handles(page).first().locator("path").first().getAttribute("d")) ?? ""), "E did not draw rings");
  await page.keyboard.press("Escape");
  await handles(page).first().waitFor({ state: "detached" });
  await card(page).getByRole("radio", { name: "Move" }).click();
  await handles(page).first().waitFor();
  ok(
    `W, then a drag along shoe_L's side arrow moves it ${(along * 100).toFixed(1)} cm along that axis (turned 15° by its twist), shoe_R the mirrored way; E draws rings, Esc hides the handles`,
  );
}

async function reloadRestores() {
  await page.reload();
  await card(page).waitFor();
  await drawn(page);
  await choose(page, "shoe_L");
  await card(page).getByText("X 0.0° Y −15.0° Z 0.0°").waitFor();
  const readout = await card(page).locator("dl").innerText();
  if (!/Left [1-9]\d*\.\d cm/.test(readout)) throw new Error(`after a reload shoe_L reads ${JSON.stringify(readout)}`);
  ok("a reload before Send opens Adjust again from the server draft: shoe_L still reads its turn and its move");
}

async function abortedSend() {
  const [draft] = await adjustDrafts("parts");
  // the request reaches the server, its answer is lost on the way back
  page.aborted = true;
  await page.route(THREADS, async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    await route.fetch();
    return route.abort("failed");
  });
  const unanswered = draftSaved(page, (d) => d.data?.unanswered === true);
  await press(page, "Send");
  await page.getByText("Couldn't send the adjustment").waitFor();
  await card(page).getByText(UNANSWERED).waitFor();
  if (!(await card(page).getByRole("button", { name: "Twist +" }).isDisabled())) throw new Error("a Send without an answer left the parts free to change");
  // the page's save of the draft's unanswered mark (500 ms after Send) and the write that made the thread have both
  // landed, in either order: the server holds no draft of the sent Adjust, as it dropped the save if it came last
  if (!(await unanswered).ok()) throw new Error("the page's save of the unanswered mark failed");
  const kept = await adjustDrafts("parts");
  if (kept.length) throw new Error(`the draft of an Adjust whose Send made its thread is on the server: ${JSON.stringify(kept)}`);
  await page.unroute(THREADS);
  await page.getByRole("button", { name: "Try again" }).click();
  await until(async () => (await adjustDrafts("parts")).length === 0, "the sent Adjust's draft stayed");
  page.aborted = false;
  const threads = await threadsOf("parts");
  const [t] = threads;
  const parts = t?.anchor?.adjust?.parts ?? {};
  const { shoe_L: left, shoe_R: right } = parts;
  const body = t?.comments[0].body ?? "";
  if (
    threads.length !== 1 ||
    t.version !== 1 ||
    Object.keys(parts).sort().join(" ") !== "shoe_L shoe_R" ||
    t.anchor.adjust.mirror !== true ||
    !near(right.q_gltf, mirrored(left.q_gltf), 0) ||
    !near(right.t_gltf, [-left.t_gltf[0], left.t_gltf[1], left.t_gltf[2]], 0) ||
    !near(left.euler_blender_deg, [0, -15, 0], 0.01) ||
    !near(left.q_gltf, draft.data.parts.shoe_L.q, 1e-6) ||
    t.anchor.camera?.projection !== "perspective" ||
    t.anchor.view?.role !== "model" ||
    !/^shoe_L -?\d+\.\d\/-?\d+\.\d\/-?\d+\.\d cm, shoe_R .+ cm · mirror on$/.test(body.replaceAll("−", "-")) ||
    !t.words.startsWith("adjust: shoe_L move (")
  )
    throw new Error(`a Send whose answer was lost, then Try again: ${JSON.stringify(threads)}`);
  // its thread is beside the viewer, and the parts are back where the model has them
  await page.getByRole("complementary", { name: "Details" }).locator(`[data-thread="${t.id}"]`).waitFor();
  await card(page).getByText("X 0.0° Y 0.0° Z 0.0°").waitFor();
  ok(`Send, its answer lost, then Try again: one thread on v1, "${body}", its anchor shoe_L and shoe_R with mirrored quaternions and moves; the draft is gone`);
}

// Send, then the same address at once, while the page's own delete of the Adjust's draft waits its 500 ms, and that
// delete never lands (harness.mjs dropDraftDeletes): the server removed the draft in the write that made the thread,
// so it is gone, and Adjust does not open again with the change
async function sendThenLeave() {
  await review(page, "/a/parts/v/1");
  await drawn(page);
  const details = page.getByRole("complementary", { name: "Details" });
  await openAdjust(page);
  await choose(page, "shoe_L");
  await card(page).getByRole("radio", { name: "15°" }).click();
  await press(page, "Twist +");
  await draftWhen("parts", (d) => d.data?.parts?.shoe_L, "no Adjust draft of shoe_L's twist");
  const threads = (await threadsOf("parts")).length;
  if (await details.locator("[data-thread]").count()) throw new Error("a thread is open beside the viewer before Send");
  await dropDraftDeletes(page);
  await press(page, "Send");
  // its answer: the thread opens beside the viewer
  await details.locator("[data-thread]").waitFor();
  const read = page.waitForResponse((r) => r.url().startsWith(`${BASE}/api/drafts?asset=parts`));
  await review(page, "/a/parts/v/1");
  await read;
  const sent = await threadsOf("parts");
  if (sent.length !== threads + 1 || !sent.at(-1).anchor?.adjust?.parts?.shoe_L) throw new Error(`the Adjust sent: ${JSON.stringify(sent.at(-1))}`);
  const left = await adjustDrafts("parts");
  if (left.length) throw new Error(`the sent Adjust's draft outlived its Send: ${JSON.stringify(left)}`);
  await drawn(page, "parts v1 right after Send");
  await sleep(500);
  if (await card(page).count()) throw new Error("Adjust opened again with the sent change");
  ok("Send, then the same address at once, the page's delete of the draft dropped: one thread, its draft gone from the server, and Adjust does not open again");
}

// ---- every profile: the fake look in panel A, and an override view

async function everyProfile() {
  for (const [what, query] of [
    ["the fake profile", `profile=${FAKE}`],
    ["the clay view", "o=clay"],
  ]) {
    await review(page, `/a/parts/v/1?${query}`);
    await drawn(page, what);
    const before = await capture(page);
    await openAdjust(page);
    await choose(page, "hand_L");
    await handles(page).first().waitFor();
    await card(page).getByRole("radio", { name: "45°" }).click();
    await press(page, "Swing +");
    await draftWhen("parts", (d) => d.data?.parts?.hand_R, `${what}: no draft of hand_L's swing`);
    const after = await capture(page);
    const moved = await differing(before, after);
    if (!(moved > 0.001) || (await handles(page).count()) !== 3) throw new Error(`${what}: the picture differs at ${(moved * 100).toFixed(3)} %, ${await handles(page).count()} handles`);
    await press(page, "Reset all");
    await until(async () => (await adjustDrafts("parts")).length === 0, `${what}: Reset all left the draft`);
    const back = await differing(before, await capture(page));
    if (!(back < moved / 4)) throw new Error(`${what}: after Reset all the picture still differs at ${(back * 100).toFixed(3)} %`);
    ok(`${what}: the handles show over panel A, Swing +45° on hand_L turns both hands in its picture (${(moved * 100).toFixed(2)} % of its pixels); Reset all puts them back and drops the draft`);
  }
}

// ---- panels: the one pressed on, the one the pointer is over, a panel of another asset

// the pointer over the lower corner of that panel that is on screen, moving as a hand's does, until the handles show
// there
async function pointAt(letter) {
  let off = 20;
  await until(async () => {
    const at = await panel(page, letter).boundingBox();
    await page.mouse.move(at.x + (off ^= 1), Math.min(at.y + at.height, page.viewportSize().height) - 20);
    await sleep(100);
    return (await handles(page, letter).count()) > 0;
  }, `the handles do not show on panel ${letter} with the pointer over it`);
}

async function panels() {
  await review(page, "/a/parts/v/2?panels=2&p2=parts~1~model~three");
  await drawn(page);
  await openAdjust(page);
  await card(page).getByText("Panel A · v2").waitFor();
  const b = await panel(page, "B").boundingBox();
  await page.mouse.click(b.x + b.width / 2, b.y + b.height * 0.9);
  await card(page).getByText("Panel B · v1").waitFor();
  await choose(page, "head");
  await press(page, "Twist +");
  const draft = await draftWhen("parts", (d) => d.data?.parts?.head, "no draft of v1's head");
  if (!draft.key.startsWith("new:parts/1:adjust:")) throw new Error(`a turn on panel B: ${draft.key}`);
  await handles(page, "B").first().waitFor();
  // the pointer over panel A shows the handles there, for v2's head
  await pointAt("A");
  if (await handles(page, "B").count()) throw new Error("the handles show on panel B while the pointer is over A");
  await pageShot(page, "adjust-two-panels-1440-dark");
  await pointAt("B");
  await press(page, "Reset all");
  await until(async () => (await adjustDrafts("parts")).length === 0, "Reset all left v1's draft");

  await review(page, "/a/parts/v/2?panels=2&p2=box~1~model~three");
  await drawn(page);
  await openAdjust(page);
  const other = await panel(page, "B").boundingBox();
  await page.mouse.click(other.x + other.width / 2, other.y + other.height * 0.9);
  await card(page).getByText("Adjust works on this asset's versions").waitFor();
  if (await handles(page, "B").count()) throw new Error("handles over a panel of another asset");
  ok("2 panels: the Card works on A (v2), then on B (v1) once pressed, its turn v1's draft; the handles follow the pointer to A; a panel of box says \"Adjust works on this asset's versions\"");
}

// ---- a panel opened beside an unsent change: it starts from the model at rest, so Reset all puts both panels back
// alike, and its hits are on its parts at rest

// the camera in front of the figure's feet, as the address takes it (cam) and as harness.mjs project() takes it
const FEET = { position: [0, 0.4, 3], target: [0, 0.4, 0], fov: 28 };
const feetCam = [...FEET.position, ...FEET.target, FEET.fov].map((v) => v.toFixed(3)).join(",");
// the middle of shoe_L's front face (fixtures.mjs), in glTF axes
const SHOE_L_FRONT = [0.1, 0.04, 0.18];

// a panel's picture under its header, which two panels of one version, file and camera draw alike
async function underHeader(p, label) {
  const png = await panel(p, label).screenshot();
  const { width, height } = await sharp(png).metadata();
  return sharp(png).extract({ left: 0, top: 56, width, height: height - 56 }).png().toBuffer();
}

async function panelBeside() {
  await review(page, `/a/parts/v/1?panels=2&cam=${feetCam}`);
  await drawn(page, "2 panels of v1");
  await page.mouse.move(5, 5);
  const alike = await differing(await underHeader(page, "A"), await underHeader(page, "B"));
  await review(page, `/a/parts/v/1?cam=${feetCam}`);
  await drawn(page);
  await openAdjust(page);
  await choose(page, "shoe_L");
  await card(page).getByRole("radio", { name: "45°" }).click();
  await press(page, "Swing +");
  await press(page, "Swing +");
  await draftWhen("parts", (d) => d.data?.parts?.shoe_L, "no draft of shoe_L's swing");
  await toolbar(page).getByRole("radio", { name: "2 panels" }).click();
  await panel(page, "B").waitFor();
  await drawn(page, "panel B beside the unsent swing");
  await press(page, "Reset all");
  await until(async () => (await adjustDrafts("parts")).length === 0, "Reset all left the draft");
  await adjustButton(page).click();
  await card(page).waitFor({ state: "detached" });
  await drawn(page, "both panels after Reset all");
  await page.mouse.move(5, 5);
  const after = await differing(await underHeader(page, "A"), await underHeader(page, "B"));
  if (!(after <= alike + 0.002)) throw new Error(`after Reset all panels A and B differ at ${(after * 100).toFixed(2)} % (2 panels of v1 at ${(alike * 100).toFixed(2)} %)`);
  // a pin on panel B where shoe_L's front is at rest hits shoe_L: B's hits are on its own parts
  await toolbar(page).getByRole("button", { name: "Pin" }).click();
  const c = await panel(page, "B").locator("canvas").first().boundingBox();
  const at = project(FEET, SHOE_L_FRONT, c);
  await page.mouse.click(c.x + at.x, c.y + at.y);
  const pins = async () => (await owner("GET", "/api/drafts?asset=parts")).filter((d) => d.key.includes(":pin:"));
  await until(
    async () => (await pins()).length === 1 || ((await page.getByText("Click on the model to pin a note").count()) > 0 && "the pin missed the model"),
    "no pin on panel B",
  );
  const [draft] = await pins();
  if (draft.anchor.pin.node !== "figure/shoe_L") throw new Error(`a pin on panel B at shoe_L's front: ${JSON.stringify(draft.anchor.pin)}`);
  await page.getByRole("region", { name: /^New note on / }).getByRole("button", { name: "Cancel" }).click();
  await until(async () => (await pins()).length === 0, "Cancel left the pin's draft");
  ok(
    `panel B opened beside an unsent Swing of shoe_L starts at rest: after Reset all A and B differ at ${(after * 100).toFixed(2)} % (2 panels of v1: ${(alike * 100).toFixed(2)} %), and a pin on B at shoe_L's front hits shoe_L`,
  );
}

// ---- the phone: the Card under the canvas at 390 px

async function phone() {
  const small = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true });
  const p = await newPage({ context: small });
  await review(p, "/a/parts/v/1");
  await drawn(p, "at 390 px");
  await openAdjust(p);
  await choose(p, "hand_L");
  const [canvas, cardBox] = [await viewerBox(p).boundingBox(), await card(p).boundingBox()];
  if (!(cardBox.y >= canvas.y + canvas.height)) throw new Error(`at 390 px the Card is at ${cardBox.y}, the canvas ends at ${canvas.y + canvas.height}`);
  await card(p).scrollIntoViewIfNeeded();
  await card(p).screenshot({ path: join(OUT, "adjust-card-390-dark.png") });
  await shot(p, "adjust-390-dark");
  await small.close();
  ok("at 390 px the Adjust Card is under the canvas");
}

try {
  server = await startServer("adjust-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const dir = fixtures();
  seedModel(server, "parts", { model: join(dir, "parts-v1.glb"), parts: join(dir, "parts.json") }, { name: "Parts" });
  seedModel(server, "parts", { model: join(dir, "parts-v2.glb"), parts: join(dir, "parts.json") });
  seedModel(server, "box", { model: join(dir, "box.glb") }, { name: "Box" });
  // the fake profile as its build leaves it, registered and its build recorded by the owner (the CLI as the owner)
  const fake = join(server.files, "fake-profile");
  mkdirSync(fake);
  copyFileSync(await buildProfile("fake"), join(fake, "index.js"));
  const cli = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });
  addProfile(server, "fake", { form: "file", path: join(fake, "index.js"), entry: "index.js", title: "Fake look" });
  cli("profile", "record", "fake", "--dir", fake, "--entry", "index.js", "--source", '{"note":"the fake profile"}', "--owner");
  const [recorded] = await owner("GET", "/api/profiles/fake/builds?limit=1");
  FAKE = `fake:${recorded.build}`;
  mkdirSync(OUT, { recursive: true });

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();

  await toolbarFits();
  await notFitting();
  await partList();
  await turnTwist();
  await dragHandle();
  await reloadRestores();
  await abortedSend();
  await sendThenLeave();
  await everyProfile();
  await panels();
  await panelBeside();
  await phone();

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
