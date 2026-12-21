// Lineups (ui-spec.md section 28): several model versions in one panel, from a version's lineup file or the address's
// `line`, in headless Chromium drawing WebGL2 on SwiftShader, against a seeded server of its own: six assets rig-a …
// rig-f (rig.glb, 1.7 m figures with the clips idle and wave) and lineup-six (a lineup file of the six in a row);
// parts (parts-v1.glb with its parts file); figure (parts-v1.glb with box.glb as lod:far) linked replaces box
// (box.glb); and the fake profile recorded by the owner.
//   flock ~/.cache/spiffa-test/locks/lineup.smoke.lock node page/tests/lineup.smoke.mjs      (in the checkout)
// It checks:
//   - lineup-six draws six figures, each with its floating name ("rig-a v1" …) within 4 px of where the camera puts
//     its bounds' top + 0.15 m;
//   - clip=wave poses all six (each one's part of the picture changes between two times);
//   - a pin on the fourth goes on rig-d v1 with page naming <project>:lineup-six v1, and shows on the lineup and on rig-d's page;
//     a Screenshot pin on the fifth names that member (rig-e v1 in its panel's line) and shows once, on the fifth;
//   - Stats says "One model at a time", Four sides is disabled with "One model at a time", and Concept is disabled with "Concept pictures show on one model" on a lineup;
//     on parts v1 lined up by Four sides Adjust is disabled with "One model at a time";
//   - under the fake profile all six draw, each prepared (tinted) by its prepareModel;
//   - Four sides on rig-a writes line with yaws 0, 90, 180, −90 and opens at the row's own first view; a pin on its
//     third member lands there (one marker, within 2 px of that member's spot as it stands) with the four members in
//     view.line and view.member 2; its Go
//     to this note's view from rig-a's plain view brings line back;
//   - the Lineup menu lists its four items; With what it replaces on figure adds box's newest version at the row's end;
//     Add a model… adds one more; Clear lineup clears line; below 640 px Lineup is in the More Dropdown;
//   - a lineup never lists a draft: Add a model… on box offers v2 and v1, not its draft v3, and on box v3 (the draft)
//     Four sides is disabled with "A lineup never lists a draft";
//   - figure lined up with box under the fake profile at lod=game&d=30: pickLod is asked for each member with its own
//     roles and its own pixelHeight, and the level line names Far;
//   - remotely with SPIFFA_VIEWCOPY_MIN=1024 and the gltf lane off, no member's original is fetched and the names
//     read "… · light copy being made"; once every lane runs the copies load;
//   - lineup-six's first view (no camera in the address) fills 80–90 % of panel A's width or height, whichever binds,
//     measured on the members' pixels with the names hidden, at 1440 × 900 and 390 × 844 (rowView's 88 % for the
//     bounds' corners); at 390 × 844 the long names of lineup-long (six members labelled "rig-a · a long label" …) are
//     staggered over rows so that no two overlap, each whole inside the panel;
//   - screenshots of the lineup and the Lineup menu at 1440 × 900 and 390 × 844, and of the paired device's lineup while its
//     copies are made and once they load, into page/tests/out/lineup-*.png.
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import {
  addProfile,
  buildProfile,
  camOf,

  fakeTunnel,
  fixtures,
  glb,
  HANG,
  launch,
  notOk,
  ok,
  pairDevice,
  project,
  run,
  seedModel,
  sharp,
  shot,
  sleep,
  startServer,
  unglb,
} from "./harness.mjs";
import { placePoint } from "../src/viewer/lineup.js";

// this test's ports (8049–8051): the page, the remote listener and the fake tunnel's metrics
const PORT = 8049;
const TUNNEL_PORT = 8050;
const METRICS = 8051;
const BASE = `http://127.0.0.1:${PORT}`;
const ONE_AT_A_TIME = "One model at a time";
const ONE_MODEL = "Concept pictures show on one model";
const NO_DRAFTS = "A lineup never lists a draft";
const SIX = ["rig-a", "rig-b", "rig-c", "rig-d", "rig-e", "rig-f"];
const MAKING = "light copy being made";
// a camera that sees a row of six figures whole
const CAM = "0,1.2,10,0,0.9,0,28";

let server;
let metrics;
let browser;
let context;
let page;
let FAKE;
const problems = [];
let restarting = false;
let restartedAt = 0;
const lostServer = (text) => (restarting || Date.now() - restartedAt < 3000) && /ERR_CONNECTION_REFUSED|WebSocket connection to .* failed/.test(text);
const owner = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });

async function newPage(c = context) {
  const p = await c.newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && !lostServer(m.text()) && problems.push(m.text()));
  return p;
}

const viewerBox = (p) => p.getByRole("application", { name: /^3D view/ });
const panelA = (p) => viewerBox(p).locator('[data-panel="A"]');
const toolbar = (p) => p.getByRole("toolbar", { name: "3D viewer" });
const details = (p) => p.getByRole("complementary", { name: "Details" });
const query = (p) => Object.fromEntries(new URL(p.url()).searchParams);
const lineOf = (p) => (query(p).line ? JSON.parse(Buffer.from(query(p).line, "base64url").toString()) : null);
const lineParam = (members) => Buffer.from(JSON.stringify(members)).toString("base64url");
const lineupMenu = (p) => p.getByRole("menu", { name: "Lineup" });
const apart = (a, b) => Math.hypot(a.x - b.x, a.y - b.y);

async function review(p, path, base = BASE) {
  await p.goto(base + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
  await p.waitForFunction(() => window.spiffaViewer);
  await p.evaluate(() => window.spiffaViewer.ready());
}

async function until(what, check) {
  for (const end = Date.now() + HANG; !(await check()); await sleep(250)) {
    if (Date.now() > end) throw new Error(`waited ${HANG / 1000} s for ${what}`);
  }
}

// the members' floating names on panel A: {name, x, y, top, place} (x, y in the panel's CSS pixels; top the world
// point the name stands at; place its member's placement, {position, yaw, scale}), once there are `count` of them and
// they stand still; after HANG as they are
async function labelsOf(p, count) {
  const read = () =>
    panelA(p)
      .locator("[data-lineup-label]")
      .evaluateAll((list) =>
        list.map((t) => ({
          name: t.textContent,
          x: Number(t.getAttribute("x")),
          y: Number(t.getAttribute("y")),
          top: t.dataset.top.split(",").map(Number),
          place: JSON.parse(t.dataset.place),
        })),
      );
  let [was, now] = [null, await read()];
  for (const end = Date.now() + HANG; (now.length !== count || JSON.stringify(now) !== JSON.stringify(was)) && Date.now() < end; ) {
    await sleep(300);
    [was, now] = [now, await read()];
  }
  return now;
}
// where the camera puts a member's own point (a pin's, at the rest pose its spot on the surface: what panel.locate
// gives) as the member's placement puts it, in panel A's CSS pixels
const onMember = (camera, point, label, box) => project(camera, placePoint(point, label.place), box);

// panel A's picture on screen, as raw RGBA with its size
async function pixelsOf(p) {
  const png = await panelA(p).screenshot();
  const { data, info } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  return { data, width: info.width, height: info.height };
}
// how many pixels of the columns [from, to) of two pictures differ by more than 8 in some channel
function changedIn(a, b, from, to) {
  let n = 0;
  for (let y = 0; y < a.height; y++) {
    for (let x = Math.max(0, Math.round(from)); x < Math.min(a.width, Math.round(to)); x++) {
      const i = 4 * (y * a.width + x);
      if (Math.max(Math.abs(a.data[i] - b.data[i]), Math.abs(a.data[i + 1] - b.data[i + 1]), Math.abs(a.data[i + 2] - b.data[i + 2])) > 8) n++;
    }
  }
  return n;
}
// how many red pixels (the fake's red tint) the columns [from, to) of a picture hold
function redIn(a, from, to) {
  let n = 0;
  for (let y = 0; y < a.height; y++) {
    for (let x = Math.max(0, Math.round(from)); x < Math.min(a.width, Math.round(to)); x++) {
      const i = 4 * (y * a.width + x);
      if (a.data[i] > a.data[i + 1] + 40 && a.data[i] > a.data[i + 2] + 40) n++;
    }
  }
  return n;
}
// each member's columns on screen, from its name's x half-way to its neighbours'
const stripsOf = (labels) =>
  labels.map((l, i) => {
    const step = (labels.at(-1).x - labels[0].x) / Math.max(1, labels.length - 1);
    return [l.x - step / 2 + 2, l.x + step / 2 - 2];
  });

// a pin put by a click at (x, y) of panel A, with `text`, sent; answers the thread made
async function pinAt(p, { x, y }, text, slug) {
  const box = await panelA(p).boundingBox();
  await toolbar(p).getByRole("button", { name: "Pin" }).click();
  await p.mouse.click(box.x + x, box.y + y);
  const composer = p.getByRole("region", { name: /^New note on / });
  await composer.waitFor();
  await composer.getByRole("textbox", { name: "Note" }).fill(text);
  await composer.getByRole("button", { name: "Send" }).click();
  await composer.waitFor({ state: "detached" });
  const threads = await server.owner("GET", `/api/assets/${slug}/-/threads`);
  const t = threads.find((x) => x.comments?.[0]?.body === text || x.body === text) ?? threads.at(-1);
  if (!t) throw new Error(`no thread on ${slug} after the pin "${text}"`);
  return t;
}
// panel A's pins on screen, each {n, x, y} in the panel's CSS pixels
async function pinsOf(p) {
  const box = await panelA(p).boundingBox();
  return panelA(p)
    .locator("[data-pin]")
    .evaluateAll(
      (list, at) =>
        list.map((b) => {
          const r = b.getBoundingClientRect();
          return { n: b.dataset.pin, x: r.left + r.width / 2 - at.x, y: r.top + r.height / 2 - at.y };
        }),
      { x: box.x, y: box.y },
    );
}

// panel A's pins once they are as `so` says, as a panel puts them in place after a picture it drew; after HANG as they are
async function pinsWhen(p, so) {
  let pins = await pinsOf(p);
  for (const end = Date.now() + HANG; !so(pins) && Date.now() < end; pins = await pinsOf(p)) await sleep(100);
  return pins;
}

async function openLineup(p) {
  await toolbar(p).getByRole("button", { name: "Lineup" }).click();
  await lineupMenu(p).waitFor();
}
async function chooseLineup(p, name) {
  await openLineup(p);
  await lineupMenu(p).getByRole("menuitem", { name }).click();
  await lineupMenu(p).waitFor({ state: "detached" });
}

// ---- A lineup file of six: their names, a clip for all, a pin on the fourth

async function sixInARow() {
  await review(page, `/a/lineup-six/v/1?cam=${CAM}`);
  const labels = await labelsOf(page, 6);
  const box = await panelA(page).boundingBox();
  const camera = camOf(CAM);
  if (labels.map((l) => l.name).join() !== SIX.map((s) => `${s} v1`).join()) throw new Error(`the names: ${JSON.stringify(labels)}`);
  const off = labels.map((l) => apart(l, project(camera, l.top, box)));
  // the row: side by side along +x at equal steps, centred on 0, every top at one height
  const xs = labels.map((l) => l.top[0]);
  const step = xs[1] - xs[0];
  const even = xs.every((x, i) => Math.abs(x - (xs[0] + i * step)) < 1e-6) && Math.abs(xs[0] + xs.at(-1)) < 1e-6 && step > 0.3;
  if (off.some((d) => d > 4) || !even || labels.some((l) => Math.abs(l.top[1] - labels[0].top[1]) > 1e-6 || l.top[1] < 1.6)) {
    throw new Error(`the names' places: ${JSON.stringify(labels)}, off by ${off.map((d) => d.toFixed(2))}`);
  }
  const pixels = await pixelsOf(page);
  const strips = stripsOf(labels);
  // each member drawn: its strip of the picture is not one colour
  const background = { data: Buffer.alloc(pixels.data.length), width: pixels.width, height: pixels.height };
  for (let i = 0; i < pixels.data.length; i += 4) pixels.data.copy(background.data, i, 0, 4);
  const drawn = strips.map(([from, to]) => changedIn(pixels, background, from, to));
  if (drawn.some((n) => n < 200)) throw new Error(`a member is not drawn: ${drawn}`);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "lineup-1440-dark");
  ok(`lineup-six draws six figures, each named ${labels.map((l) => `"${l.name}"`).join(", ")} within ${Math.max(...off).toFixed(2)} px of its bounds' top + 0.15 m`);

  const cam = CAM;
  await review(page, `/a/lineup-six/v/1?cam=${cam}&clip=wave&t=0.250`);
  const early = await pixelsOf(page);
  await review(page, `/a/lineup-six/v/1?cam=${cam}&clip=wave&t=1.000`);
  const later = await pixelsOf(page);
  const moved = strips.map(([from, to]) => changedIn(early, later, from, to));
  if (moved.some((n) => n < 20)) throw new Error(`clip=wave: the members' pictures changed by ${moved} pixels`);
  ok(`clip=wave poses all six: each one's part of the picture changes between 0.25 s and 1 s (${moved.join(", ")} pixels)`);

  await review(page, `/a/lineup-six/v/1?cam=${cam}`);
  const fourth = labels[3];
  const chest = project(camera, [fourth.top[0], 1.1, fourth.top[2]], box);
  const t = await pinAt(page, chest, "The fourth's chest", "rig-d");
  // the page a note was made on is named by its project and slug (rig-d's and the lineup's project are one)
  if (t.version !== 1 || t.anchor.page?.asset !== `${t.handle || "-"}:lineup-six` || t.anchor.page.version !== 1 || t.anchor.view?.line) {
    throw new Error(`the pin on the fourth: ${JSON.stringify(t)}`);
  }
  await review(page, `/a/lineup-six/v/1?cam=${cam}`);
  const onLineup = await pinsWhen(page, (pins) => pins.length === 1 && apart(pins[0], chest) <= 2);
  if (onLineup.length !== 1 || apart(onLineup[0], chest) > 2) throw new Error(`the pin on the lineup: ${JSON.stringify(onLineup)}, put at ${JSON.stringify(chest)}`);
  await review(page, "/a/rig-d/v/1");
  if ((await pinsWhen(page, (pins) => pins.length === 1)).length !== 1) throw new Error("the pin does not show on rig-d's own page");
  ok("a pin on the fourth goes on rig-d v1 with page lineup-six v1, and shows on the lineup where it was put and on rig-d's page");

  // a Screenshot pin on the fifth: the lineup's Screenshot keeps the six in its panel's line, and its pin names the
  // fifth (member 4, rig-e v1) with its spot on rig-e's own model; its marker shows once, on the fifth
  await review(page, `/a/lineup-six/v/1?cam=${cam}`);
  const fifth = labels[4];
  const waist = project(camera, [fifth.top[0], 1.0, fifth.top[2]], box);
  await toolbar(page).getByRole("button", { name: "Screenshot" }).click();
  const overlay = page.getByRole("dialog", { name: "Screenshot" });
  const picture = overlay.getByRole("img", { name: "The screenshot" });
  await until("the Screenshot's picture", () => picture.evaluate((img) => img.complete && img.naturalWidth > 0));
  await overlay.getByRole("radio", { name: "Pin" }).click();
  const pb = await picture.boundingBox();
  await page.mouse.click(pb.x + (pb.width * waist.x) / box.width, pb.y + (pb.height * waist.y) / box.height);
  await overlay.getByRole("textbox", { name: "Pin 1" }).fill("The fifth's waist");
  await overlay.getByRole("button", { name: "Send" }).click();
  await overlay.waitFor({ state: "detached" });
  const shotThread = (await server.owner("GET", "/api/assets/lineup-six/-/threads")).find((x) => x.anchor?.screenshot);
  const [mark] = shotThread?.comments[0].data?.pins ?? [];
  const shotLine = shotThread?.anchor.screenshot.panels[0].line ?? [];
  const own = mark?.pin && placePoint(mark.pin.point, fifth.place);
  if (
    shotThread?.version !== 1 ||
    shotLine.map((m) => `${m.asset}@${m.version}:${m.role}`).join() !== SIX.map((s) => `${s}@1:model`).join() ||
    mark?.member !== 4 ||
    !own ||
    Math.abs(own[0] - fifth.top[0]) > 0.5
  ) {
    throw new Error(`the Screenshot pin on the fifth: ${JSON.stringify(shotThread)}`);
  }
  await review(page, `/a/lineup-six/v/1?cam=${cam}`);
  const shotPinsOf = (pins) => pins.filter((m) => m.n.includes("."));
  const shotOffOf = (pins) => (pins.length === 1 ? apart(pins[0], onMember(camera, mark.pin.point, fifth, box)) : Infinity);
  const shotPins = shotPinsOf(await pinsWhen(page, (pins) => shotOffOf(shotPinsOf(pins)) <= 2));
  const shotOff = shotOffOf(shotPins);
  if (!(shotOff <= 2)) throw new Error(`the Screenshot pin's markers on the lineup: ${JSON.stringify(shotPins)}`);
  ok(
    `a Screenshot pin on the fifth is on rig-e v1 (member 4 of its panel's line of the six) in rig-e's own model, and shows one marker, ${shotOff.toFixed(2)} px from the fifth's spot`,
  );
}

// ---- The first view's framing, and names staggered on a narrow panel

// the box of panel A's pixels unlike the background (its top row's middle pixel), the names and pins hidden and the
// panel's rounded corners (CORNER px squares) left out, over the panel's size: {width, height} as shares of it
const CORNER = 24;
async function membersExtent(p) {
  await panelA(p).locator("svg").evaluateAll((list) => list.forEach((svg) => (svg.style.visibility = "hidden")));
  const { data, width, height } = await pixelsOf(p);
  await panelA(p).locator("svg").evaluateAll((list) => list.forEach((svg) => (svg.style.visibility = "")));
  let [left, right, top, bottom] = [width, -1, height, -1];
  const b = 4 * Math.floor(width / 2);
  const corner = (x, y) => (x < CORNER || x >= width - CORNER) && (y < CORNER || y >= height - CORNER);
  for (let y = 0; y < height; y++)
    for (let x = 0; x < width; x++) {
      const i = 4 * (y * width + x);
      if (corner(x, y) || Math.max(Math.abs(data[i] - data[b]), Math.abs(data[i + 1] - data[b + 1]), Math.abs(data[i + 2] - data[b + 2])) <= 8) continue;
      [left, right, top, bottom] = [Math.min(left, x), Math.max(right, x), Math.min(top, y), Math.max(bottom, y)];
    }
  return { width: (right - left + 1) / width, height: (bottom - top + 1) / height };
}

async function framingAndNames() {
  const fills = [];
  for (const viewport of [
    { width: 1440, height: 900 },
    { width: 390, height: 844 },
  ]) {
    const c = await browser.newContext({ viewport });
    try {
      const p = await newPage(c);
      await review(p, "/a/lineup-six/v/1");
      await sleep(500);
      const { width, height } = await membersExtent(p);
      const fill = Math.max(width, height);
      if (!(fill >= 0.8 && fill <= 0.9)) throw new Error(`lineup-six's first view at ${viewport.width} px: the members span ${(width * 100).toFixed(1)} % of the width, ${(height * 100).toFixed(1)} % of the height`);
      fills.push(`${viewport.width} px: ${(width * 100).toFixed(0)} % × ${(height * 100).toFixed(0)} %`);
      if (viewport.width === 390) {
        await review(p, "/a/lineup-long/v/1");
        await sleep(500);
        const names = await panelA(p)
          .locator("[data-lineup-label]")
          .evaluateAll((list) =>
            list.map((t) => {
              const b = t.getBBox();
              return { name: t.textContent, row: Number(t.dataset.row), x: b.x, y: b.y, width: b.width, height: b.height, at: Number(t.getAttribute("x")) };
            }),
          );
        const overlaps = [];
        for (const a of names)
          for (const b of names) if (a !== b && a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height) overlaps.push(`${a.name} / ${b.name}`);
        const across = (await panelA(p).boundingBox()).width;
        const cut = names.filter((n) => n.x < 0 || n.x + n.width > across);
        if (names.length !== 6 || overlaps.length || cut.length || new Set(names.map((n) => n.row)).size < 2) {
          throw new Error(`lineup-long's names at 390 px: ${JSON.stringify(names)}; overlapping ${overlaps.join(", ")}; cut by the panel's sides ${cut.map((n) => n.name).join(", ")}`);
        }
        await p.evaluate(() => scrollTo(0, 0));
        await shot(p, "lineup-long-names-390-dark");
      }
    } finally {
      await c.close();
    }
  }
  ok(`lineup-six's first view fills its panel as rowView asks (${fills.join("; ")}), and at 390 px lineup-long's six long names are staggered over rows, none overlapping and each whole inside the panel`);
}

// ---- One model at a time

async function oneAtATime() {
  await review(page, "/a/lineup-six/v/1");
  await details(page).getByText(ONE_AT_A_TIME).waitFor();
  await toolbar(page).getByRole("button", { name: "Show" }).click();
  const concept = page.getByRole("switch", { name: "Concept picture" });
  await concept.waitFor();
  if (!(await concept.isDisabled())) throw new Error("Concept picture is enabled on a lineup");
  await page.getByRole("dialog", { name: "Show" }).locator('[data-slot="tooltip-trigger"]').filter({ has: concept }).hover();
  await page.getByText(ONE_MODEL, { exact: true }).waitFor();
  await page.keyboard.press("Escape");
  // the first Escape may close the reason's tooltip alone: again until the Show popover is gone
  await until("the Show popover closed", async () => {
    if (!(await page.getByRole("dialog", { name: "Show" }).count())) return true;
    await page.keyboard.press("Escape");
    return false;
  });
  // Four sides on the lineup's own version: disabled, with the lineup's reason
  await openLineup(page);
  const four = lineupMenu(page).getByRole("menuitem", { name: /^Four sides/ });
  const fourWords = (await four.innerText()).split("\n").map((x) => x.trim());
  if ((await four.getAttribute("aria-disabled")) !== "true" || fourWords[1] !== ONE_AT_A_TIME) throw new Error(`Four sides on a lineup: ${JSON.stringify(fourWords)}, aria-disabled ${await four.getAttribute("aria-disabled")}`);
  await page.keyboard.press("Escape");
  await lineupMenu(page).waitFor({ state: "detached" });

  await review(page, `/a/parts/v/1?line=${lineParam([0, 90, 180, -90].map((yaw) => ({ asset: "parts", version: 1, yaw })))}`);
  const adjust = toolbar(page).getByRole("button", { name: "Adjust" });
  if (!(await adjust.isDisabled())) throw new Error("Adjust is enabled on a lineup");
  // a tooltip opens on hover once the pointer is in use: a press on the page's heading first
  await page.getByRole("heading", { name: "Parts", level: 1 }).click();
  const b = await adjust.boundingBox();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
  await page.getByRole("tooltip").filter({ hasText: ONE_AT_A_TIME }).waitFor();
  await details(page).getByText(ONE_AT_A_TIME).waitFor();
  ok(`on a lineup Stats says "${ONE_AT_A_TIME}", Four sides is disabled with "${ONE_AT_A_TIME}", Concept picture is disabled with "${ONE_MODEL}", and on parts v1's Four sides Adjust is disabled with "${ONE_AT_A_TIME}"`);
}

// ---- The fake profile prepares each member

async function underTheLook() {
  const ps = Buffer.from(JSON.stringify({ tint: "red" })).toString("base64url");
  await review(page, `/a/lineup-six/v/1?profile=${FAKE}&ps=${ps}`);
  const prepared = await page.evaluate(() => globalThis.__fakePrepared ?? []);
  const labels = await labelsOf(page, 6);
  const pixels = await pixelsOf(page);
  const red = stripsOf(labels).map(([from, to]) => redIn(pixels, from, to));
  if (prepared.filter((tint) => tint === "red").length < 6 || red.some((n) => n < 50)) throw new Error(`under the fake look: prepared ${prepared}, red pixels ${red}`);
  ok(`under the fake profile all six draw, each prepared by its prepareModel and tinted (red pixels per member: ${red.join(", ")})`);
}

// ---- Four sides, a pin on the third, and Go to view

async function fourSides() {
  await review(page, "/a/rig-a/v/1");
  await chooseLineup(page, "Four sides");
  await until("line in the address", async () => lineOf(page)?.length === 4);
  if (lineOf(page).map((m) => `${m.asset}@${m.version}:${m.yaw}`).join() !== "rig-a@1:0,rig-a@1:90,rig-a@1:180,rig-a@1:-90") throw new Error(`Four sides: ${JSON.stringify(lineOf(page))}`);
  // the row opens at its own first view, every name in it
  await page.evaluate(() => window.spiffaViewer.ready());
  const sides = await labelsOf(page, 4);
  if (sides.length !== 4 || query(page).cam) throw new Error(`Four sides' first view: ${JSON.stringify(sides)}, ${page.url()}`);
  await review(page, `/a/rig-a/v/1?cam=${CAM}&line=${query(page).line}`);
  const labels = await labelsOf(page, 4);
  const box = await panelA(page).boundingBox();
  const third = labels[2];
  const spot = project(camOf(CAM), [third.top[0], 1.1, third.top[2]], box);
  const t = await pinAt(page, spot, "The third side", "rig-a");
  const line = t.anchor.view?.line ?? [];
  if (t.anchor.page?.asset !== `${t.handle || "-"}:rig-a` || line.map((m) => m.yaw).join() !== "0,90,180,-90" || t.anchor.view.member !== 2) {
    throw new Error(`the pin on the third side: ${JSON.stringify(t.anchor)}`);
  }
  // one marker, on the third member: where the camera puts the pin's spot of that member's model as it stands
  const at = labels.map((l) => onMember(camOf(CAM), t.anchor.pin.point, l, box));
  const pins = await pinsWhen(page, (shown) => shown.length === 1 && apart(shown[0], at[2]) <= 2);
  const off = pins.length === 1 ? apart(pins[0], at[2]) : Infinity;
  const others = Math.min(...[0, 1, 3].map((i) => apart(at[i], at[2])));
  if (!(off <= 2) || !(others > 20)) throw new Error(`the markers on Four sides: ${JSON.stringify(pins)}, the third member's spot ${JSON.stringify(at[2])}, the others ${others.toFixed(1)} px away`);
  ok(
    `Four sides writes line with yaws 0, 90, 180, −90; a pin on the third goes on rig-a v1 with the four in view.line and view.member 2, and shows one marker, ${off.toFixed(2)} px from the third member's spot (the others' are ${others.toFixed(0)} px or more away)`,
  );

  await review(page, "/a/rig-a/v/1");
  if (query(page).line) throw new Error("the plain view has a line");
  const n = (await pinsWhen(page, (shown) => shown.length > 0))[0]?.n;
  await panelA(page).locator(`[data-pin="${n}"]`).first().click();
  await details(page).getByRole("button", { name: "Go to this note's view" }).click();
  await until("line back in the address", async () => lineOf(page)?.length === 4);
  ok("Go to this note's view from rig-a's plain view brings line back, with its four members");
}

// ---- With what it replaces, Add a model…, and LOD per member

async function replacesAndLod() {
  await review(page, "/a/figure/v/1");
  await openLineup(page);
  const items = (await lineupMenu(page).getByRole("menuitem").allInnerTexts()).map((x) => x.split("\n")[0].trim());
  if (items.join() !== "With what it replaces,Four sides,Add a model…,Clear lineup") throw new Error(`the Lineup menu: ${JSON.stringify(items)}`);
  await sleep(300);
  await shot(page, "lineup-menu-1440-dark");
  await page.keyboard.press("Escape");
  await chooseLineup(page, "With what it replaces");
  await until("line in the address", async () => lineOf(page)?.length === 2);
  if (lineOf(page).map((m) => `${m.asset}@${m.version}`).join() !== "figure@1,box@2") throw new Error(`With what it replaces: ${JSON.stringify(lineOf(page))}`);
  await page.evaluate(() => window.spiffaViewer.ready());
  await chooseLineup(page, "Add a model…");
  const dialog = page.getByRole("dialog", { name: "Add a model" });
  await dialog.waitFor();
  await dialog.getByRole("combobox", { name: "Model" }).fill("rig-b");
  await page.getByRole("option", { name: "rig-b" }).click();
  await dialog.getByRole("button", { name: "Add" }).click();
  await until("three in the line", async () => lineOf(page)?.length === 3);
  if (lineOf(page).at(-1).asset !== "rig-b" || lineOf(page).at(-1).version !== 1) throw new Error(`Add a model…: ${JSON.stringify(lineOf(page))}`);
  await page.evaluate(() => window.spiffaViewer.ready());
  const three = await labelsOf(page, 3);
  if (three.map((l) => l.name).join() !== "figure v1,box v2,rig-b v1") throw new Error(`the names: ${JSON.stringify(three)}`);
  await chooseLineup(page, "Clear lineup");
  await until("no line", async () => !query(page).line);
  ok("the Lineup menu lists With what it replaces, Four sides, Add a model… and Clear lineup; With what it replaces on figure adds box v2 (its newest, not its draft) at the row's end, Add a model… adds rig-b v1, Clear lineup clears line");

  // a lineup never lists a draft: Add a model… offers box's v2 and v1, not its draft v3; on the draft Four sides is off
  await chooseLineup(page, "Add a model…");
  const adding = page.getByRole("dialog", { name: "Add a model" });
  await adding.waitFor();
  await adding.getByRole("combobox", { name: "Model" }).fill("box");
  await page.getByRole("listbox", { name: "Models" }).getByRole("option", { name: /^box\b/ }).click();
  const versionSelect = adding.getByRole("button", { name: /Version/ });
  await until("box's versions read", async () => !(await versionSelect.isDisabled()));
  await versionSelect.click();
  const offered = (await page.getByRole("listbox", { name: "Versions" }).getByRole("option").allInnerTexts()).map((x) => x.trim());
  if (offered.join() !== "v2,v1") throw new Error(`Add a model… offers box ${JSON.stringify(offered)}, want v2, v1 (no draft)`);
  await page.keyboard.press("Escape");
  await adding.getByRole("button", { name: "Cancel" }).click();
  await adding.waitFor({ state: "detached" });
  await review(page, "/a/box/v/3");
  await openLineup(page);
  const fourOnDraft = lineupMenu(page).getByRole("menuitem", { name: /^Four sides/ });
  const draftWords = (await fourOnDraft.innerText()).split("\n").map((x) => x.trim());
  if ((await fourOnDraft.getAttribute("aria-disabled")) !== "true" || draftWords[1] !== NO_DRAFTS) throw new Error(`Four sides on a draft: ${JSON.stringify(draftWords)}, aria-disabled ${await fourOnDraft.getAttribute("aria-disabled")}`);
  await page.keyboard.press("Escape");
  await lineupMenu(page).waitFor({ state: "detached" });
  ok(`a lineup never lists a draft: Add a model… offers box ${offered.join(", ")}, and on box v3 (a draft) Four sides is disabled with "${NO_DRAFTS}"`);

  // below 640 px Lineup is in the More Dropdown
  const narrow = await browser.newContext({ viewport: { width: 390, height: 844 } });
  try {
    const p = await newPage(narrow);
    await review(p, "/a/figure/v/1");
    await toolbar(p).getByRole("button", { name: "More" }).click();
    await p.getByRole("menu", { name: "More" }).getByRole("menuitem", { name: "Lineup" }).click();
    await lineupMenu(p).waitFor();
    await p.evaluate(() => scrollTo(0, 0));
    await sleep(300);
    await shot(p, "lineup-menu-390-dark");
    await lineupMenu(p).getByRole("menuitem", { name: "Four sides" }).click();
    await until("line in the address", async () => lineOf(p)?.length === 4);
    if (await p.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  } finally {
    await narrow.close();
  }
  ok("at 390 px Lineup is in the More Dropdown, and its Four sides writes line");

  const line = lineParam([
    { asset: "figure", version: 1 },
    { asset: "box", version: 2 },
  ]);
  await review(page, `/a/figure/v/1?profile=${FAKE}&lod=game&d=30&line=${line}`);
  await page.evaluate(() => (globalThis.__fakeLods = []));
  await page.evaluate(() => window.spiffaViewer.ready());
  // a frame drawn anew: the questions of one frame
  await until("pickLod asked", async () => (await page.evaluate(() => globalThis.__fakeLods.length)) > 0);
  const asked = await page.evaluate(() => globalThis.__fakeLods);
  // each question's 2 × radius, from pixelHeight = 2r / span × viewportHeight, span the view's height at its distance
  const diameter = (q) => (q.pixelHeight * 2 * q.distance * Math.tan((q.fov * Math.PI) / 360)) / q.viewportHeight;
  const byRoles = new Map();
  for (const q of asked) byRoles.set(q.roles.join(), [...(byRoles.get(q.roles.join()) ?? []), diameter(q)]);
  const sizes = Object.fromEntries([...byRoles].map(([roles, list]) => [roles, [Math.min(...list), Math.max(...list)]]));
  const flat = (key) => sizes[key] && sizes[key][1] - sizes[key][0] < 1e-6;
  if (byRoles.size !== 2 || !flat("model,lod:far") || !flat("model") || Math.abs(sizes.model[0] - Math.sqrt(3)) > 1e-3 || Math.abs(sizes["model,lod:far"][0] - Math.sqrt(3)) < 1e-2) {
    throw new Error(`pickLod was asked: ${JSON.stringify(sizes)}`);
  }
  const words = viewerBox(page).locator("xpath=following::ul[@aria-label='About this view'][1]");
  await words.getByText(/^The game draws Far at this distance/).waitFor();
  ok(`under the fake profile at lod=game&d=30, pickLod is asked for each member with its own roles and size (2r ${Object.entries(sizes).map(([k, [v]]) => `${k}: ${v.toFixed(3)}`).join("; ")}), and the level line names Far`);
}

// ---- Light copies per member, remotely

async function lightCopies() {
  await page.goto("about:blank");
  restarting = true;
  try {
    await server.restart({ SPIFFA_DERIVE_LANES: "image,gzip,browser,build", SPIFFA_VIEWCOPY_MIN: "1024" });
  } finally {
    restarting = false;
    restartedAt = Date.now();
  }
  // two figures under another generator, so their bytes are new and no copy is made of them yet
  const made = join(server.files, "made");
  mkdirSync(made, { recursive: true });
  const heavy = (as) => {
    const { json, bin } = unglb(readFileSync(join(fixtures(), "rig.glb")));
    json.asset.generator = `lineup.smoke ${as}`;
    writeFileSync(join(made, `${as}.glb`), glb(json, bin));
    return join(made, `${as}.glb`);
  };
  seedModel(server, "heavy-a", { model: heavy("heavy-a") }, { name: "Heavy A" });
  seedModel(server, "heavy-b", { model: heavy("heavy-b") }, { name: "Heavy B" });
  const file = join(made, "lineup-heavy.json");
  writeFileSync(file, JSON.stringify({ spiffaLineup: 1, layout: "row", members: [{ asset: "heavy-a", version: 1 }, { asset: "heavy-b", version: 1 }] }));
  owner("publish", "lineup-heavy", "--kind", "model", "--name", "Heavy lineup", "--file", `lineup=${file}`, "--as", "claude-code");
  const originals = [];
  for (const slug of ["heavy-a", "heavy-b"]) {
    const { files } = await server.owner("GET", `/api/assets/${slug}/-/versions/1`);
    originals.push(files.find((f) => f.role === "model"));
  }
  if (originals.some((f) => f.view?.state !== "queued")) throw new Error(`the heavy members' copies: ${JSON.stringify(originals.map((f) => f.view))}`);

  const paired = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const pairing = await newPage(paired);
  // the server reads the fake tunnel's address again within seconds of a read that timed out while the CLI, run
  // synchronously above, held this process
  for (let tries = 0; ; tries++) {
    try {
      await pairDevice(server, pairing, { tunnel: metrics.tunnel });
      break;
    } catch (e) {
      if (tries > 20 || !/the quick tunnel is not running/.test(e.message)) throw e;
      await sleep(1000);
    }
  }
  await pairing.close();
  const p = await newPage(paired);
  const asked = [];
  await p.route(
    (url) => url.pathname.startsWith("/api/blobs/"),
    (route) => {
      asked.push(new URL(route.request().url()).pathname.split("/")[3]);
      return route.continue();
    },
  );
  await review(p, "/a/lineup-heavy/v/1", `http://${metrics.tunnel}`);
  await until("the names", async () => (await panelA(p).locator("[data-lineup-label]").count()) === 2);
  const waiting = (await labelsOf(p, 2)).map((l) => l.name);
  await sleep(1500);
  if (waiting.join() !== `heavy-a v1 · ${MAKING},heavy-b v1 · ${MAKING}` || originals.some((f) => asked.includes(f.hash))) {
    throw new Error(`on the paired device while the copies are made: ${JSON.stringify(waiting)}, asked ${asked}`);
  }
  await p.evaluate(() => scrollTo(0, 0));
  await shot(p, "lineup-copies-pending-390-dark");
  ok(`remotely with the gltf lane off, no member's original is fetched and the names read "heavy-a v1 · ${MAKING}"`);

  restarting = true;
  try {
    await server.restart({ SPIFFA_DERIVE_LANES: undefined });
  } finally {
    restarting = false;
    restartedAt = Date.now();
  }
  await until("the copies drawn", async () => (await labelsOf(p, 2)).map((l) => l.name).join() === "heavy-a v1,heavy-b v1");
  await p.evaluate(() => window.spiffaViewer.ready());
  const copies = [];
  for (const slug of ["heavy-a", "heavy-b"]) {
    const { files } = await server.owner("GET", `/api/assets/${slug}/-/versions/1`);
    copies.push(files.find((f) => f.role === "model").view);
  }
  if (copies.some((c) => c?.state !== "done" || !asked.includes(c.hash)) || originals.some((f) => asked.includes(f.hash))) {
    throw new Error(`once every lane runs: the copies ${JSON.stringify(copies)}, asked ${asked}`);
  }
  await p.evaluate(() => scrollTo(0, 0));
  await shot(p, "lineup-390-dark");
  await paired.close();
  ok("once every lane runs, each member's light copy loads by itself and no original is fetched");
}

// ---- The server: models, a lineup and the fake look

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
  metrics = await fakeTunnel({ tunnelPort: TUNNEL_PORT, metrics: METRICS });
  server = await startServer("lineup-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const dir = fixtures();
  for (const slug of SIX) seedModel(server, slug, { model: join(dir, "rig.glb") });
  const lineup = join(server.files, "lineup-six.json");
  writeFileSync(lineup, JSON.stringify({ spiffaLineup: 1, layout: "row", members: SIX.map((asset) => ({ asset, version: 1 })) }));
  owner("publish", "lineup-six", "--kind", "model", "--name", "Six", "--file", `lineup=${lineup}`, "--as", "claude-code");
  const long = join(server.files, "lineup-long.json");
  writeFileSync(long, JSON.stringify({ spiffaLineup: 1, layout: "row", members: SIX.map((asset) => ({ asset, version: 1, label: `${asset} · a long label` })) }));
  owner("publish", "lineup-long", "--kind", "model", "--name", "Long names", "--file", `lineup=${long}`, "--as", "claude-code");
  seedModel(server, "parts", { model: join(dir, "parts-v1.glb"), parts: join(dir, "parts.json") }, { name: "Parts" });
  // box v1 and v2, and v3 a draft, which With what it replaces passes over: box.glb under generators of their own
  const boxes = join(server.files, "boxes");
  mkdirSync(boxes);
  const boxOf = (n) => {
    const { json, bin } = unglb(readFileSync(join(dir, "box.glb")));
    json.asset.generator = `lineup.smoke box ${n}`;
    writeFileSync(join(boxes, `box-${n}.glb`), glb(json, bin));
    return join(boxes, `box-${n}.glb`);
  };
  seedModel(server, "box", { model: boxOf(1) }, { name: "Box" });
  seedModel(server, "box", { model: boxOf(2) });
  owner("publish", "box", "--draft", "--file", `model=${boxOf(3)}`, "--as", "claude-code");
  const figureDir = join(server.files, "figure");
  mkdirSync(figureDir);
  copyFileSync(join(dir, "parts-v1.glb"), join(figureDir, "parts-v1.glb"));
  copyFileSync(join(dir, "box.glb"), join(figureDir, "box.glb"));
  owner(
    "publish",
    "figure",
    "--kind",
    "model",
    "--name",
    "Figure",
    "--file",
    `model=${join(figureDir, "parts-v1.glb")}`,
    "--file",
    `lod:far=${join(figureDir, "box.glb")}`,
    "--link",
    "replaces=box",
    "--as",
    "claude-code",
  );
  FAKE = await recordLook("fake", await buildProfile("fake"));

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();

  await sixInARow();
  await framingAndNames();
  await oneAtATime();
  await underTheLook();
  await fourSides();
  await replacesAndLod();
  await lightCopies();

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
  metrics?.close();
}

