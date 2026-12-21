// The 2D viewer's Screenshot (ui-spec.md section 29, Notes: section 18's overlay over the server's exact pixels of the
// view) and a linked picture in the 3D viewer's panel B on zoom tiles, in headless Chromium against a server of its own
// with a fake tunnel: sheet (big.png, 4096 × 4096 on zoom tiles), pair (v1.png, then v2.png with a red box), and a
// model, figure, with big.png's copy linked to it as its concept:
//   - Screenshot at a 1:1 view of big.png: the overlay's picture is at least 1400 px, and its pixel under big.png's
//     (1000, 2000) is exactly [12, 34, 56] (alpha 78);
//   - two pins, a reload before Send (the overlay opens again with them), a Send whose answer is lost, then Try again:
//     one thread, its first pin's point within 0.0005 of the point clicked, its words "big.png screenshot …", its
//     picture away from the pins exactly the clean picture's pixels (alpha below 255);
//   - in Difference the sent picture is the difference: black but for v2's red box;
//   - remotely, the model's panel B showing the linked 4096² concept fetches its tiles, never the picture;
//   - the overlay at 1440 and at 390 px; the console stays clean.
//   node page/tests/image-screenshot.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/image-screenshot.smoke.lock node page/tests/image-screenshot.smoke.mjs
// Screenshots go to page/tests/out/ (image-screenshot-*.png).
import { copyFileSync } from "node:fs";
import { join } from "node:path";
import { vrWords } from "../src/viewer/content/image.js";
import { draftSaved, fakeTunnel, fixtures, launch, notOk, ok, pairDevice, run, seedModel, sharp, shot, sleep, startServer } from "./harness.mjs";

const SERVER = { port: 7909, tunnelPort: 7910, metrics: 7911 };
const BIG = [4096, 4096];
// big.png's pixel there is RGBA [12, 34, 56, 78]
const SPOT = [1000, 2000];
const SPOT_RGBA = [12, 34, 56, 78];
const UNANSWERED = "Its Send got no answer: send it again as it is, or cancel it.";

let server;
let tunnel;
let browser;
let context;
let page;
const problems = [];

async function until(check, ms, what) {
  const end = Date.now() + ms;
  let last;
  for (;;) {
    last = await check();
    if (last === true) return;
    if (Date.now() > end) throw new Error(`${what}${last !== false && last !== undefined ? `: ${last}` : ""}`);
    await sleep(100);
  }
}

async function newPage(of = context) {
  const p = await of.newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && !(m.text().includes("Failed to load resource") && p.aborted) && problems.push(m.text()));
  p.asked = [];
  p.on("request", (r) => p.asked.push(new URL(r.url()).pathname));
  return p;
}

// publishes the next version of an image asset as Claude Code: `files` is [[role, fixture]]
function publish(slug, files, more = []) {
  const args = ["publish", slug, "--kind", "image", "--name", slug, "--as", "claude-code", ...more];
  for (const [role, fixture] of files) {
    copyFileSync(join(fixtures(), fixture), join(server.files, fixture));
    args.push("--file", `${role}=${join(server.files, fixture)}`);
  }
  run(server.bin, args, { cwd: server.home, env: server.env });
}

const owner = (...args) => server.owner(...args);
const threadsOf = (slug) => owner("GET", `/api/assets/${slug}/-/threads`);
const shotDrafts = async (slug) => (await owner("GET", `/api/drafts?asset=${slug}`)).filter((d) => /^new:.+\/\d+:screenshot:[0-9a-f-]+$/.test(d.key));
const blob = async (hash) => Buffer.from(await (await fetch(`${server.base}/api/blobs/${hash}`)).arrayBuffer());

// ---- the page

const viewerBox = (p) => p.locator('[role="application"][aria-label^="2D view"]');
const panelBox = (p, label = "A") => viewerBox(p).locator(`[data-panel="${label}"]`);
const toolbar = (p) => p.getByRole("toolbar", { name: "2D viewer" });
const overlay = (p) => p.getByRole("dialog", { name: "Screenshot" });
const picture = (p) => overlay(p).getByRole("img", { name: "The screenshot" });
const shotPin = (p, n) => overlay(p).locator(`[data-shot-pin="${n}"]`);

async function review(p, path) {
  await p.goto(server.base + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
}

async function drawn(p) {
  await p.locator('[role="application"][aria-label^="2D view"][aria-busy="false"]').waitFor({ timeout: 60_000 });
  await sleep(500);
}

// `path` at 1:1, centred on the pixel `at` of a picture `pixels` wide
async function oneToOne(p, path, at, pixels) {
  await review(p, path);
  await drawn(p);
  const b = await panelBox(p).boundingBox();
  const vw = b.width / pixels[0];
  const vh = b.height / pixels[1];
  const url = new URL(p.url());
  url.searchParams.set("vr", vrWords([(at[0] + 0.5) / pixels[0] - vw / 2, (at[1] + 0.5) / pixels[1] - vh / 2, vw]));
  await p.goto(url.href);
  await drawn(p);
  const zoom = await toolbar(p).locator("[data-image-zoom]").innerText();
  if (zoom !== "100 %") throw new Error(`the view to take the Screenshot at is ${zoom}, not 1:1`);
}

// Screenshot, then its overlay with its picture loaded: answers the picture's natural size
async function openShot(p) {
  await toolbar(p).getByRole("button", { name: "Screenshot" }).click();
  await overlay(p).waitFor({ timeout: 10_000 });
  return loaded(p);
}
async function loaded(p) {
  await until(() => picture(p).evaluate((img) => img.complete && img.naturalWidth > 0), 60_000, "the Screenshot's picture did not load");
  return picture(p).evaluate((img) => [img.naturalWidth, img.naturalHeight]);
}

// the overlay's picture as the page has it (its local address, or its blob), as PNG bytes
async function overlayPng(p) {
  const b64 = await picture(p).evaluate(async (img) => {
    const bytes = new Uint8Array(await (await fetch(img.src)).arrayBuffer());
    let s = "";
    for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
    return btoa(s);
  });
  return Buffer.from(b64, "base64");
}

// RGBA of the pixel (x, y) of a PNG
async function rgbaAt(png, [x, y]) {
  const { data, info } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  const i = (y * info.width + x) * info.channels;
  return [...data.subarray(i, i + 4)];
}

// where the picture point `at` (0–1) of the Screenshot panel `index` is in its picture, in its pixels, from the draft's
// parts ({frame, part} of each panel)
function inShot(draft, index, [x, y]) {
  const [width, height] = draft.anchor.screenshot.image;
  const { frame, part } = draft.data.parts[index];
  return [(frame[0] + ((x - part[0]) / part[2]) * frame[2]) * width, (frame[1] + ((y - part[1]) / part[3]) * frame[3]) * height];
}
// and back: a point of the Screenshot's picture (its pixels) as a point of panel `index`'s picture
function fromShot(draft, index, [sx, sy]) {
  const [width, height] = draft.anchor.screenshot.image;
  const { frame, part } = draft.data.parts[index];
  return [part[0] + ((sx / width - frame[0]) / frame[2]) * part[2], part[1] + ((sy / height - frame[1]) / frame[3]) * part[3]];
}

// the one Screenshot draft of an asset on the server, once `check(draft)` holds
async function draftWhen(slug, check, what) {
  let draft;
  await until(
    async () => {
      const list = await shotDrafts(slug);
      draft = list[0];
      return (list.length === 1 && check(draft)) || JSON.stringify(list);
    },
    20_000,
    what,
  );
  return draft;
}

// ---- sheet: exact pixels, pins, a reload, a Send whose answer is lost

async function exactPixels() {
  await oneToOne(page, "/a/sheet/v/1", SPOT, BIG);
  const [width, height] = await openShot(page);
  if (Math.max(width, height) < 1400) throw new Error(`the Screenshot's picture is ${width} × ${height}`);
  const draft = await draftWhen("sheet", (d) => d.attachments?.some((f) => f.role === "screenshot") && d.data?.parts?.length === 1, "the Screenshot's draft with its clean picture");
  if (draft.anchor.screenshot.image[0] !== width || draft.anchor.screenshot.image[1] !== height) throw new Error(`the anchor's picture is ${draft.anchor.screenshot.image}, the overlay's ${width} × ${height}`);
  // the middle of big.png's pixel (1000, 2000) in the Screenshot
  const [sx, sy] = inShot(draft, 0, [(SPOT[0] + 0.5) / BIG[0], (SPOT[1] + 0.5) / BIG[1]]).map(Math.floor);
  const got = await rgbaAt(await overlayPng(page), [sx, sy]);
  if (got.join() !== SPOT_RGBA.join()) throw new Error(`the Screenshot's pixel under big.png's (1000, 2000), its (${sx}, ${sy}), is ${got}`);
  // and the stored clean picture is the same
  const clean = await rgbaAt(await blob(draft.attachments.find((f) => f.role === "screenshot").hash), [sx, sy]);
  if (clean.join() !== SPOT_RGBA.join()) throw new Error(`the stored clean picture's pixel there is ${clean}`);
  await shot(page, "image-screenshot-overlay-1440-dark");
  ok(`Screenshot at 1:1 of big.png: the overlay's picture is ${width} × ${height}, its pixel under (1000, 2000) exactly ${got.join(", ")}, as stored`);
  return draft;
}

async function pinsReloadSend(first) {
  // pin 1 on big.png's (1000, 2000), pin 2 further off
  const b = await picture(page).boundingBox();
  const [width, height] = first.anchor.screenshot.image;
  const [sx, sy] = inShot(first, 0, [(SPOT[0] + 0.5) / BIG[0], (SPOT[1] + 0.5) / BIG[1]]);
  const click = { x: b.x + (sx / width) * b.width, y: b.y + (sy / height) * b.height };
  await overlay(page).getByRole("radio", { name: "Pin" }).click();
  await page.mouse.click(click.x, click.y);
  await page.mouse.click(click.x + 120, click.y - 60);
  await shotPin(page, 2).waitFor();
  await overlay(page).getByRole("textbox", { name: "Pin 1" }).fill("This pixel");
  const draft = await draftWhen("sheet", (d) => d.data?.pins?.length === 2 && d.data.pins[0].text === "This pixel", "the two pins in the draft");
  // the point the click was at, from where the page clicked
  const clicked = fromShot(draft, 0, [((click.x - b.x) / b.width) * width, ((click.y - b.y) / b.height) * height]);

  // a reload before Send: the overlay opens again with both pins
  await page.reload();
  await overlay(page).waitFor({ timeout: 30_000 });
  await loaded(page);
  await shotPin(page, 2).waitFor({ timeout: 10_000 });
  if ((await overlay(page).getByRole("textbox", { name: "Pin 1" }).inputValue()) !== "This pixel") throw new Error("the reload lost pin 1's text");
  ok("a reload before Send opens the overlay again with its picture and both pins");

  // a Send whose answer is lost, then Try again: one thread
  const THREADS = (url) => url.pathname === `/api/assets/sheet/-/threads`;
  page.aborted = true;
  let sends = 0;
  await page.route(THREADS, async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    await route.fetch();
    sends++;
    return route.abort("failed");
  });
  const unanswered = draftSaved(page, (d) => d.data?.unanswered === true);
  await overlay(page).getByRole("button", { name: "Send" }).click();
  await page.getByText("Couldn't send the screenshot").waitFor({ timeout: 10_000 });
  await overlay(page).getByText(UNANSWERED).waitFor({ timeout: 5000 });
  if (!(await unanswered).ok()) throw new Error("the page's save of the unanswered mark failed");
  await page.unroute(THREADS);
  page.aborted = false;
  await page.getByRole("button", { name: "Try again" }).click();
  await overlay(page).waitFor({ state: "detached", timeout: 15_000 });
  const sent = (await threadsOf("sheet")).filter((t) => t.anchor?.screenshot);
  if (sends !== 1 || sent.length !== 1) throw new Error(`a Send whose answer was lost, then Try again: ${sends} sends, ${sent.length} threads`);
  const [t] = sent;
  const [p1, p2] = t.comments[0].data.pins;
  const off = Math.max(...p1.pin.point.map((v, i) => Math.abs(v - clicked[i])));
  if (!(off <= 0.0005) || !p2.pin || p1.panel !== 0) throw new Error(`the pins: ${JSON.stringify(t.comments[0].data.pins)}, clicked ${clicked}`);
  if (!new RegExp(`^big\\.png screenshot ${width}×${height}`).test(t.words)) throw new Error(`the thread's words: ${t.words}`);
  const sentFile = t.comments[0].attachments.find((f) => f.role === "screenshot");
  if (!sentFile) throw new Error("the thread has no screenshot");
  if ((await shotDrafts("sheet")).length) throw new Error("the Screenshot's draft stayed after Send");
  // the sent picture away from the pins (a block at its bottom left, every pixel of it below alpha 255) is the clean
  // picture's exact pixels
  const raw = async (png) => sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  const [burned, clean] = await Promise.all([raw(await blob(sentFile.hash)), raw(await blob(first.attachments.find((f) => f.role === "screenshot").hash))]);
  if (burned.info.width !== width || burned.info.height !== height) throw new Error(`the sent picture is ${burned.info.width} × ${burned.info.height}`);
  const [bx, by] = [Math.floor(width * 0.1), Math.floor(height * 0.85)];
  let translucent = 0;
  for (let y = by; y < by + 32; y++)
    for (let x = bx; x < bx + 32; x++) {
      const i = (y * width + x) * 4;
      const [a, c] = [[...burned.data.subarray(i, i + 4)], [...clean.data.subarray(i, i + 4)]];
      if (a.join() !== c.join()) throw new Error(`the sent picture's pixel (${x}, ${y}) is ${a}, the clean picture's ${c}`);
      if (c[3] < 255) translucent++;
    }
  if (translucent !== 32 * 32) throw new Error(`only ${translucent} of the block's pixels are below alpha 255`);
  ok(`a Send whose answer is lost, then Try again, makes one thread, "${t.words}", its first pin's point ${off.toFixed(6)} from the point clicked, its picture away from the pins the clean picture's exact pixels`);
}

// ---- pair: Difference

async function difference() {
  await review(page, "/a/pair/v/2?panels=2&p2=pair~1~image~~v1.png&cmp=diff");
  await drawn(page);
  await openShot(page);
  await draftWhen("pair", (d) => d.attachments?.some((f) => f.role === "screenshot"), "the Difference Screenshot's draft");
  await overlay(page).getByRole("textbox", { name: "Note" }).fill("What changed");
  await overlay(page).getByRole("button", { name: "Send" }).click();
  await overlay(page).waitFor({ state: "detached", timeout: 15_000 });
  const t = (await threadsOf("pair")).find((x) => x.comments[0].body === "What changed");
  const png = await blob(t.comments[0].attachments.find((f) => f.role === "screenshot").hash);
  const { data, info } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  // v2's red box is 100 × 100 at (700, 700) of 1024 × 1024, the rest the same as v1
  const [width, height] = t.anchor.screenshot.image;
  const at = (fx, fy) => {
    const i = (Math.floor(fy * height) * info.width + Math.floor(fx * width)) * info.channels;
    return [...data.subarray(i, i + 4)];
  };
  const inBox = at(750 / 1024, 750 / 1024);
  const outside = [at(0.2, 0.2), at(0.5, 0.9), at(0.9, 0.3)];
  if (t.anchor.screenshot.panels.length !== 2 || t.anchor.view.cmp !== "diff") throw new Error(`the anchor: ${JSON.stringify(t.anchor)}`);
  if (!outside.every((c) => c.slice(0, 3).every((v) => v === 0) && c[3] === 255) || !(Math.max(...inBox.slice(0, 3)) > 60))
    throw new Error(`the sent difference: in the box ${inBox}, outside it ${JSON.stringify(outside)}`);
  ok(`in Difference the sent picture is the difference: black but for v2's red box (${inBox.slice(0, 3).join(", ")} there)`);
}

// ---- the overlay at 390 px

async function narrow() {
  const phoneContext = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true });
  const p = await newPage(phoneContext);
  await review(p, "/a/sheet/v/1");
  await drawn(p);
  const [width] = await openShot(p);
  if (width < 1400) throw new Error(`the Screenshot at 390 px is ${width} px wide`);
  if (await p.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  await sleep(500);
  await shot(p, "image-screenshot-overlay-390-dark");
  await overlay(p).getByRole("button", { name: "Cancel" }).click();
  await overlay(p).waitFor({ state: "detached" });
  await phoneContext.close();
  ok(`at 390 px the overlay shows a ${width} px picture with its tools, pins and Send under it`);
}

// ---- figure: a linked 4096² concept in the model viewer's panel B, remotely

async function linkedOnTiles(concept) {
  const phoneContext = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const pairing = await newPage(phoneContext);
  for (let tries = 0; ; tries++) {
    try {
      await pairDevice(server, pairing, { tunnel: tunnel.tunnel });
      break;
    } catch (e) {
      if (tries > 20 || !/the quick tunnel is not running/.test(e.message)) throw e;
      await sleep(1000);
    }
  }
  await pairing.close();
  const p = await newPage(phoneContext);
  await p.goto(`http://${tunnel.tunnel}/a/figure/v/1?panels=2&p2=concept~1~image~~big.png`);
  const b = p.getByRole("group", { name: "Panel B" });
  await b.locator('[data-phase="ready"]').waitFor({ timeout: 60_000 });
  await sleep(1000);
  const tiles = p.asked.filter((path) => path.startsWith(`/api/tiles/${concept.tiles.hash}/`));
  if (p.asked.includes(`/api/blobs/${concept.hash}`) || !tiles.some((path) => path.endsWith(".webp")))
    throw new Error(`panel B remotely asked for ${p.asked.filter((path) => /^\/api\/(blobs|tiles)\//.test(path)).join(", ")}`);
  await shot(p, "image-screenshot-linked-390-dark");
  await phoneContext.close();
  ok(`remotely the model's panel B shows its linked 4096² concept from ${tiles.length} tile requests, and never fetches the picture`);
}

try {
  tunnel = await fakeTunnel(SERVER);
  server = await startServer("image-screenshot", SERVER);
  publish("sheet", [["image", "big.png"]]);
  publish("pair", [["image", "v1.png"]]);
  publish("pair", [["image", "v2.png"]]);
  seedModel(server, "figure", { model: join(fixtures(), "box.glb") });
  publish("concept", [["image", "big.png"]], ["--link", "related=figure"]);
  const tiled = async (slug) => {
    for (let end = Date.now() + 120_000; ; await sleep(500)) {
      const { files } = await owner("GET", `/api/assets/${slug}/-/versions/1`);
      if (files[0].tiles?.state === "done") return files[0];
      if (Date.now() > end) throw new Error(`${slug}'s tiles: ${JSON.stringify(files[0].tiles)}`);
    }
  };
  await tiled("sheet");
  const concept = await tiled("concept");
  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();
  const draft = await exactPixels();
  await pinsReloadSend(draft);
  await difference();
  await narrow();
  await linkedOnTiles(concept);
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(`${e.message}${problems.length ? ` (the console: ${problems.join(" | ")})` : ""}`);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
  tunnel?.close();
}
