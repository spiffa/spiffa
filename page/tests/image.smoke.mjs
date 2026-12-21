// The 2D viewer (ui-spec.md section 29) in headless Chromium against two servers of its own, each with a fake tunnel and
// a device paired through it:
//   - on the main server: a small picture loads as one image, a JPEG named .png draws; a 4096² picture whose zoom tiles
//     are done loads only tiles, Fit and 1:1 change the zoom, the File Select lists the version's pictures, a reload
//     keeps the file and the view, a model's texture opened from the Files panel shows the 2D viewer with its way back,
//     at 390 px the toolbar wraps with every control in view, Channels, Tile 3 × 3, Read colour and Notes in its More
//     Dropdown; a
//     picture whose tiles fail shows the failure card, and the paired device never fetches its original;
//   - Read colour gives the exact value from the master: big.png's RGBA, deep.png's 16 bits, grey.png's one channel,
//     also when the server first answers that the cell is still being cut; Channels → Alpha filters the canvas, Tile
//     3 × 3 draws eight more copies, and a reload keeps both; between 768 and 1280 px the readout is a bottom Drawer;
//   - on the second server, which runs every derive lane but vips, so the tiles stay queued: an image's 4096² picture
//     and a model's 4096² texture:base show their thumbnails with "Making zoom tiles", the paired device fetches neither
//     original, and the local page offers Load original; before the thumbnail is made, "Making zoom tiles" in the
//     canvas's middle, and the thumbnail once the version is read again;
//   - a phone photo stored sideways with EXIF Orientation 6, as a WebP (which Chromium draws as stored) and a JPEG
//     (which it turns): its size is upright (200 × 300), its zoom tiles are made though it is small, the canvas draws
//     its red block top right, and Read colour reads red there; on the second server, while its tiles are queued, the
//     local page offers no Load original for it;
//   - the console stays clean.
//   node page/tests/image.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Screenshots go to page/tests/out/ (image-*.png).
import { copyFileSync } from "node:fs";
import { join } from "node:path";
import { vrWords } from "../src/viewer/content/image.js";
import { fakeTunnel, fixtures, launch, notOk, ok, pairDevice, run, seedModel, sharp, shot, sleep, startServer } from "./harness.mjs";

// the main server's ports (the page, the remote listener, the fake tunnel's metrics) and the second server's
const MAIN = { port: 7944, tunnelPort: 7945, metrics: 7946 };
const QUEUED = { port: 7932, tunnelPort: 7933, metrics: 7934 };
// every derive lane but vips (internal/derive recipes), so zoom tiles stay queued while thumbnails are made
const NO_VIPS = "gltf,image,gzip,browser,build";

const servers = [];
const tunnels = [];
let browser;
const problems = [];

// a page of `context` whose console errors and page errors are problems, and the paths it asks for
async function newPage(context) {
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  page.asked = [];
  page.on("request", (r) => page.asked.push(new URL(r.url()).pathname));
  return page;
}

// publishes an image asset's version as Claude Code: `files` maps roles to fixture names
function publishImage(server, slug, files) {
  const args = ["publish", slug, "--kind", "image", "--name", slug, "--as", "claude-code"];
  for (const [role, name] of Object.entries(files)) {
    copyFileSync(join(fixtures(), name), join(server.files, name));
    args.push("--file", `${role}=${join(server.files, name)}`);
  }
  run(server.bin, args, { cwd: server.home, env: server.env });
}

// a version's file of `role`, as the owner reads it, once `done(file)` holds (within `seconds`)
async function fileWhen(server, slug, role, done, seconds = 120) {
  for (const until = Date.now() + seconds * 1000; ; await sleep(500)) {
    const { files } = await server.owner("GET", `/api/assets/${slug}/-/versions/1`);
    const file = files.find((f) => f.role === role);
    if (done(file)) return file;
    if (Date.now() > until) throw new Error(`${slug} ${role} after ${seconds} s: ${JSON.stringify(file)}`);
  }
}

// the 2D viewer's canvas box, and it once it is drawn
const viewerBox = (page) => page.locator('[role="application"][aria-label^="2D view"]');
async function drawn(page) {
  await page.locator('[role="application"][aria-label^="2D view"][aria-busy="false"]').waitFor({ timeout: 60_000 });
  await sleep(300);
}

// the colours of the canvas box at `points` ([x, y] in CSS pixels from its top left; none: its middle), [[r, g, b], …]
async function colours(page, points) {
  const { data, info } = await sharp(await viewerBox(page).screenshot()).raw().toBuffer({ resolveWithObject: true });
  const scale = info.width / (await viewerBox(page).boundingBox()).width;
  return (points ?? [[info.width / scale / 2, info.height / scale / 2]]).map(([x, y]) => {
    const at = (Math.floor(y * scale) * info.width + Math.floor(x * scale)) * info.channels;
    return [data[at], data[at + 1], data[at + 2]];
  });
}
const middle = async (page) => (await colours(page))[0];
const near = (a, b, by = 6) => a.every((v, i) => Math.abs(v - b[i]) <= by);

const zoomWords = (page) => page.locator("[data-image-zoom]").textContent();

// the page at 1440 px in dark and light, then at 390 px in dark
async function screenshots(page, name) {
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, `image-${name}-1440-dark`);
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, `image-${name}-1440-light`);
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(600);
  await shot(page, `image-${name}-390-dark`);
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, `image-${name}-390-light`);
  await page.getByRole("radio", { name: "Dark" }).click();
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`${name} scrolls sideways at 390 px`);
  await page.setViewportSize({ width: 1440, height: 900 });
  // the toolbar, two rows at 390 px, one again, and the canvas sized to it before the next step reads or fits the view
  await sleep(600);
}

// a device paired through the server's fake tunnel, at 390 px: answers {context, base}
async function pairedAt(server, tunnel) {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const pairing = await newPage(context);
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
  return { context, base: `http://${tunnel.tunnel}` };
}

// ---- Read colour, Channels and Tile 3 × 3

// the address of `page`'s 2D viewer on a picture of `pixels` ([w, h]) with Read colour on, `across` picture pixels
// wide (null: as many as the canvas box is CSS pixels wide, 1:1) and centred on the pixel `at`, so that a click on the
// canvas box's middle reads it
async function readyToRead(page, address, at, pixels, across = null) {
  const url = new URL(address);
  url.searchParams.set("tool", "read");
  await page.goto(url.href);
  await drawn(page);
  const box = await viewerBox(page).boundingBox();
  const [w, h] = pixels;
  const wide = across ?? box.width;
  const vw = wide / w;
  const vh = (wide * box.height) / box.width / h;
  url.searchParams.set("vr", vrWords([(at[0] + 0.5) / w - vw / 2, (at[1] + 0.5) / h - vh / 2, vw]));
  await page.goto(url.href);
  await drawn(page);
  return box;
}

// the readout card once it reads the pixel `at` of the picture at `address` ([w, h] its `pixels`), clicked in a view
// `across` pixels wide (null: 1:1)
async function readAt(page, address, at, pixels, across = null) {
  const box = await readyToRead(page, address, at, pixels, across);
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
  const card = page.getByRole("region", { name: "Colour readout" });
  await card.getByText(`x ${at[0]} · y ${at[1]}`, { exact: true }).waitFor();
  return card;
}

// the card shows `words`, and each of `also` (texts of its own, such as the hex or a Chip)
async function shows(card, words, also = []) {
  for (const text of [words, ...also]) await card.getByText(text, { exact: true }).waitFor({ timeout: 60_000 });
}

async function readout(server, page) {
  const card = await readAt(page, `${server.base}/a/sheet/v/1?file=image:big.png`, [1000, 2000], [4096, 4096]);
  if ((await zoomWords(page)) !== "100 %") throw new Error(`the view to read big.png at is ${await zoomWords(page)}, not 1:1`);
  await shows(card, "R 12 · G 34 · B 56 · A 78", ["#0c2238"]);
  if (await card.getByText(/^(16-bit|Grey)$/).count()) throw new Error("big.png's readout shows a 16-bit or Grey chip");
  await screenshots(page, "readout");
  ok("a 1:1 view at (1000, 2000) of big.png reads R 12 · G 34 · B 56 · A 78 (#0c2238) in the readout card");

  const deep = await readAt(page, `${server.base}/a/deep/v/1`, [10, 10], [512, 512], 32);
  await shows(deep, "R 1000 · G 2000 · B 3000", ["16-bit"]);
  ok("deep.png reads its 16-bit values, R 1000 · G 2000 · B 3000, with the 16-bit chip");

  // the cell's first answer says it is still being cut: the page posts again
  await readyToRead(page, `${server.base}/a/grey/v/1`, [10, 10], [256, 256], 32);
  const posts = [];
  // a region's request, whatever project the address names
  const REGIONS = (url) => url.pathname.endsWith("/regions");
  await page.route(REGIONS, (route) => {
    posts.push(route.request().postDataJSON());
    return posts.length === 1 ? route.fulfill({ json: { state: "running", px: [0, 0, 256, 256], size: [256, 256] } }) : route.continue();
  });
  const box = await viewerBox(page).boundingBox();
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
  const grey = page.getByRole("region", { name: "Colour readout" });
  await shows(grey, "Grey 77", ["Grey", "#4d4d4d", "x 10 · y 10"]);
  await page.unroute(REGIONS);
  if (posts.length < 2) throw new Error(`the readout posted ${posts.length} time(s) after a running answer`);
  await screenshots(page, "readout-grey");
  ok(`grey.png reads Grey 77 with the Grey chip, posted ${posts.length} times after the first answer said running`);

  // between 768 and 1280 px there is no right column: the card is in a bottom Drawer, which a tap opens and Escape
  // closes (ui-spec.md section 29, Place)
  await page.setViewportSize({ width: 1024, height: 768 });
  const tablet = await readyToRead(page, `${server.base}/a/sheet/v/1?file=image:big.png`, [1000, 2000], [4096, 4096]);
  const drawer = page.getByRole("dialog", { name: "Colour readout" });
  await sleep(600);
  if (await page.getByRole("region", { name: "Colour readout" }).count()) throw new Error("at 1024 px the readout shows before a tap");
  await page.mouse.click(tablet.x + tablet.width / 2, tablet.y + tablet.height / 2);
  await drawer.waitFor();
  await shows(drawer.getByRole("region", { name: "Colour readout" }), "R 12 · G 34 · B 56 · A 78", ["#0c2238", "x 1000 · y 2000"]);
  await sleep(600);
  await shot(page, "image-readout-1024-dark");
  await page.keyboard.press("Escape");
  await drawer.waitFor({ state: "detached" });
  if (new URL(page.url()).searchParams.get("tool") !== "read") throw new Error("closing the readout's Drawer turned Read colour off");
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("region", { name: "Colour readout" }).waitFor();
  ok("at 1024 px a tap opens the readout in a bottom Drawer, and Escape closes it with Read colour still on");
}

async function channelsAndTiles(server, page) {
  await page.goto(`${server.base}/a/sheet/v/1?file=image:big.png`);
  await drawn(page);
  const canvasOf = () => page.locator(".openseadragon-container").first().evaluate((el) => el.parentElement.style.filter);
  await page.getByRole("button", { name: /Channels/ }).click();
  await page.getByRole("option", { name: "Alpha" }).click();
  await page.waitForURL((u) => u.searchParams.get("ch") === "a");
  await sleep(500);
  const filter = await canvasOf();
  const alpha = await middle(page);
  // big.png's alpha at its middle row: 64 + 2048 · 191 / 4095
  if (filter !== 'url("#spiffa-ch-a")' || !near(alpha, [159, 159, 159], 8)) throw new Error(`Alpha: the canvas's filter ${filter}, the middle ${alpha}`);
  // the Channels list closed and its exit done before the pictures
  await page.getByRole("listbox", { name: "Channels" }).waitFor({ state: "detached" });
  await sleep(600);
  await screenshots(page, "alpha");
  ok(`Channels → Alpha sets the canvas's filter (${filter}): the middle shows the alpha as grey ${alpha}`);

  const fitted = parseInt(await zoomWords(page), 10);
  await page.getByRole("button", { name: "Tile 3 × 3" }).click();
  await page.waitForURL((u) => u.searchParams.get("tile") === "1");
  await page.getByText("Tiled 3 × 3", { exact: true }).waitFor();
  await page.waitForFunction((was) => parseInt(document.querySelector("[data-image-zoom]").textContent, 10) <= Math.ceil(was / 3) + 1, fitted);
  await sleep(2000);
  // the nine copies' middles: the box's middle and a copy's side away from it, each the alpha's grey
  const tiles = async () => {
    const box = await viewerBox(page).boundingBox();
    const side = Math.min(box.width, box.height) / 3;
    const [cx, cy] = [box.width / 2, box.height / 2];
    const points = [-1, 0, 1].flatMap((row) => [-1, 0, 1].map((col) => [cx + col * side, cy + row * side]));
    return colours(page, points);
  };
  const nine = await tiles();
  if (!nine.every((c) => near(c, alpha, 8))) throw new Error(`Tile 3 × 3: the copies' middles ${JSON.stringify(nine)}`);
  await screenshots(page, "tiled");
  ok(`Tile 3 × 3 adds eight copies around the picture with the chip, fitted at ${await zoomWords(page)} (was ${fitted} %)`);

  await page.reload();
  await drawn(page);
  await page.getByText("Tiled 3 × 3", { exact: true }).waitFor();
  await sleep(2000);
  const url = new URL(page.url());
  const again = await tiles();
  if (url.searchParams.get("ch") !== "a" || url.searchParams.get("tile") !== "1" || (await canvasOf()) !== filter || !again.every((c) => near(c, alpha, 8))) {
    throw new Error(`a reload: ${url.search}, the filter ${await canvasOf()}, the copies ${JSON.stringify(again)}`);
  }
  ok(`a reload keeps ch and tile (${url.search}): Alpha and the nine copies come back`);
}

// ---- Pending: the second server, without the vips lane

// ---- Phone photos: upright everywhere (EXIF orientation)

const isRed = ([r, g, b]) => r > 160 && g < 90 && b < 90;

async function turnedUpright(server, page) {
  for (const [role, name] of [
    ["image", "turned-6.webp"],
    ["variant:jpeg", "turned-6.jpg"],
  ]) {
    const file = await fileWhen(server, "turned", role, (f) => f?.tiles?.state === "done");
    if (String(file.meta?.pixels) !== "200,300" || file.meta?.orientation !== 6) throw new Error(`${name}'s meta: ${JSON.stringify(file.meta)}`);
    const address = `${server.base}/a/turned/v/1?file=${role}:${name}`;
    await readyToRead(page, address, [180, 30], [200, 300], 32);
    const top = await middle(page);
    await readyToRead(page, address, [20, 270], [200, 300], 32);
    const bottom = await middle(page);
    if (!isRed(top) || isRed(bottom)) throw new Error(`${name} drawn: ${top} top right, ${bottom} bottom left; want red top right only`);
    const card = await readAt(page, address, [180, 30], [200, 300], 32);
    await card.getByText(/^R \d+ · G \d+ · B \d+/).waitFor({ timeout: 60_000 });
    const words = (await card.textContent()).match(/R (\d+) · G (\d+) · B (\d+)/);
    if (!words || !isRed(words.slice(1).map(Number))) throw new Error(`${name}'s readout at (180, 30): ${await card.textContent()}`);
  }
  await screenshots(page, "turned");
  ok("a phone photo with EXIF Orientation 6, as a WebP and a JPEG: 200 × 300 upright, tiled though small, drawn and read red top right");
}

async function pending() {
  const server = await startServer("image-queued", { ...QUEUED, env: { SPIFFA_DERIVE_LANES: NO_VIPS } });
  servers.push(server);
  publishImage(server, "big-image", { image: "big.png" });
  publishImage(server, "turned", { image: "turned-6.jpg" });
  seedModel(server, "textured", { model: join(fixtures(), "box.glb"), "texture:base": join(fixtures(), "big.png") });
  const thumbed = (f) => f?.tiles?.state === "queued" && f.tiles.thumb !== "";
  const image = await fileWhen(server, "big-image", "image", thumbed);
  const texture = await fileWhen(server, "textured", "texture:base", thumbed);

  const { context, base } = await pairedAt(server, tunnels.at(-1));
  for (const [address, file, name] of [
    ["/a/big-image/v/1", image, "pending-image"],
    ["/a/textured/v/1?file=texture:base:big.png", texture, "pending-texture"],
  ]) {
    const page = await newPage(context);
    await page.goto(`${base}${address}`);
    await page.getByText("Making zoom tiles").waitFor();
    const thumb = page.getByRole("img", { name: /thumbnail/ });
    await page.waitForFunction((el) => el.complete && el.naturalWidth > 0, await thumb.elementHandle());
    const fit = await thumb.evaluate((el) => getComputedStyle(el).objectFit);
    await sleep(1000);
    const original = `/api/blobs/${file.hash}`;
    if (fit !== "contain" || page.asked.includes(original) || (await page.getByRole("button", { name: /^Load original/ }).count())) {
      throw new Error(`${address} on the paired device: object-fit ${fit}, asked ${page.asked.filter((p) => p.startsWith("/api/blobs/")).join(", ")}`);
    }
    await shot(page, `image-${name}-390-dark`);
    await page.close();
  }
  await context.close();
  ok("tiles queued, on the tunnel: an image's 4096² picture and a model's texture:base show their thumbnails fitted with Making zoom tiles; neither original is fetched, and there is no Load original");

  const context2 = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await newPage(context2);
  await beforeTheThumbnail(server, page);
  await page.goto(`${server.base}/a/big-image/v/1`);
  await page.getByText("Making zoom tiles").waitFor();
  const load = page.getByRole("button", { name: /^Load original \(\d+\.\d MB\)$/ });
  await load.waitFor();
  if (page.asked.includes(`/api/blobs/${image.hash}`)) throw new Error("the local page fetched the original before Load original was pressed");
  await screenshots(page, "pending");
  await load.click();
  await drawn(page);
  if (!page.asked.includes(`/api/blobs/${image.hash}`)) throw new Error("Load original did not load the original");
  ok("tiles queued, locally: Load original (… MB) is offered, and loads the original once pressed");

  // a phone photo turned by its EXIF orientation: tiled though small, and its original never drawn as it is
  const turned = await fileWhen(server, "turned", "image", (f) => f?.tiles?.state === "queued");
  const page2 = await newPage(context2);
  await page2.goto(`${server.base}/a/turned/v/1`);
  await page2.getByText("Making zoom tiles").waitFor();
  await sleep(1000);
  if ((await page2.getByRole("button", { name: /^Load original/ }).count()) || page2.asked.includes(`/api/blobs/${turned.hash}`)) {
    throw new Error("the local page offers or loads the original of a phone photo with an EXIF orientation");
  }
  ok("tiles queued, locally: a phone photo with an EXIF orientation shows Making zoom tiles and no Load original");
  await context2.close();
}

// Before the thumbnail is made: big-image v1 read as it was then (its tiles queued, no thumb), the viewer shows "Making
// zoom tiles" in the canvas's middle, in view at 1440 × 900, with no thumbnail; once the version is read again on a live
// update (here a general comment's), the thumbnail shows in its place
async function beforeTheThumbnail(server, page) {
  let thumbless = true;
  const version = (url) => url.pathname === "/api/assets/big-image/-/versions/1";
  await page.route(version, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    if (thumbless) for (const f of json.files) if (f.tiles) f.tiles.thumb = "";
    await route.fulfill({ response, json });
  });
  await page.goto(`${server.base}/a/big-image/v/1`);
  const making = page.getByText("Making zoom tiles");
  await making.waitFor();
  await sleep(500);
  const box = await making.boundingBox();
  const canvas = await viewerBox(page).boundingBox();
  const middle = (b) => [b.x + b.width / 2, b.y + b.height / 2];
  const [mx, my] = middle(box);
  const [cx, cy] = middle(canvas);
  const thumbs = await page.getByRole("img", { name: /thumbnail/ }).count();
  if (thumbs || box.y < 0 || box.y + box.height > 900 || Math.abs(mx - cx) > canvas.width / 4 || Math.abs(my - cy) > canvas.height / 4) {
    throw new Error(`before the thumbnail: ${thumbs} thumbnails, Making zoom tiles at ${JSON.stringify(box)}, the canvas at ${JSON.stringify(canvas)}`);
  }
  await shot(page, "image-pending-no-thumb-1440-dark");
  thumbless = false;
  await server.owner("POST", "/api/assets/big-image/-/threads", { version: 1, body: "The thumbnail comes" });
  const thumb = page.getByRole("img", { name: /thumbnail/ });
  await thumb.waitFor({ timeout: 15_000 });
  await page.waitForFunction((el) => el.complete && el.naturalWidth > 0, await thumb.elementHandle());
  await making.waitFor();
  await page.unroute(version);
  ok("tiles queued before the thumbnail is made: Making zoom tiles in the canvas's middle, in view, no thumbnail; the version read again swaps the thumbnail in");
}

// ---- The main server: small, mislabelled, done, failed

async function main() {
  const server = await startServer("image-smoke", { ...MAIN });
  servers.push(server);
  publishImage(server, "poster", { image: "small.png" });
  publishImage(server, "concept", { image: "mislabelled.png" });
  publishImage(server, "sheet", { image: "big.png", reference: "v1.png", "render:front": "tall.png" });
  publishImage(server, "broken", { image: "truncated.png" });
  publishImage(server, "deep", { image: "deep.png" });
  publishImage(server, "grey", { image: "grey.png" });
  publishImage(server, "turned", { image: "turned-6.webp", "variant:jpeg": "turned-6.jpg" });
  seedModel(server, "textured", { model: join(fixtures(), "box.glb"), "texture:base": join(fixtures(), "big.png") });
  const big = await fileWhen(server, "sheet", "image", (f) => f?.tiles?.state === "done");
  const broken = await fileWhen(server, "broken", "image", (f) => f?.tiles?.state === "failed");

  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await newPage(context);

  // a small picture: one image, no tiles
  await page.goto(`${server.base}/a/poster/v/1`);
  await drawn(page);
  const small = await middle(page);
  if (!near(small, [180, 150, 110]) || page.asked.some((p) => p.startsWith("/api/tiles/"))) {
    throw new Error(`small.png: the middle ${small}, asked ${page.asked.filter((p) => p.startsWith("/api/")).join(", ")}`);
  }
  await screenshots(page, "small");
  ok(`small.png loads as one image, no zoom tiles (the middle ${small})`);

  // a JPEG named .png
  await page.goto(`${server.base}/a/concept/v/1`);
  await drawn(page);
  const jpeg = await middle(page);
  if (!near(jpeg, [120, 90, 60])) throw new Error(`mislabelled.png: the middle ${jpeg}`);
  ok(`mislabelled.png, a JPEG named .png, draws (the middle ${jpeg})`);

  // the tiles done: only tiles, the zoom, the File Select, a reload
  page.asked.length = 0;
  await page.goto(`${server.base}/a/sheet/v/1`);
  await drawn(page);
  if (page.asked.some((p) => p.startsWith("/api/blobs/")) || !page.asked.some((p) => p.startsWith(`/api/tiles/${big.tiles.hash}/image_files/`))) {
    throw new Error(`big.png with its tiles done asked ${page.asked.filter((p) => p.startsWith("/api/")).join(", ")}`);
  }
  ok("big.png with its tiles done loads only /api/tiles/ entries, and no blob");

  const fitted = await zoomWords(page);
  await page.getByRole("button", { name: "1:1" }).click();
  await page.waitForFunction(() => document.querySelector("[data-image-zoom]").textContent === "100 %");
  await page.getByRole("button", { name: "Fit" }).click();
  await page.waitForFunction((was) => document.querySelector("[data-image-zoom]").textContent === was, fitted);
  await viewerBox(page).focus();
  await page.keyboard.press("1");
  await page.waitForFunction(() => document.querySelector("[data-image-zoom]").textContent === "100 %");
  await page.keyboard.press("0");
  await page.waitForFunction((was) => document.querySelector("[data-image-zoom]").textContent === was, fitted);
  ok(`Fit and 1:1, by button and by key (0, 1), change the zoom: ${fitted} and 100 %`);

  const select = page.getByRole("button", { name: /File/ });
  await select.click();
  const pictures = page.getByRole("listbox", { name: "Pictures" });
  const options = await pictures.getByRole("option").allTextContents();
  if (options.length !== 3 || !["big.png", "v1.png", "tall.png"].every((n) => options.some((o) => o.includes(n)))) {
    throw new Error(`the File Select lists ${JSON.stringify(options)}`);
  }
  await pictures.getByRole("option", { name: /v1\.png/ }).click();
  await page.waitForURL((u) => u.searchParams.get("file") === "reference:v1.png");
  await drawn(page);
  await select.click();
  await pictures.getByRole("option", { name: /big\.png/ }).click();
  await page.waitForURL((u) => u.searchParams.get("file") === "image:big.png");
  await drawn(page);
  ok(`the File Select lists the version's three pictures (${options.join(", ")}) and opens each`);

  await page.getByRole("button", { name: "1:1" }).click();
  await page.waitForURL(/vr=\d\.\d{4},\d\.\d{4},\d\.\d{4}/);
  const before = new URL(page.url());
  const zoomed = await zoomWords(page);
  await page.reload();
  await drawn(page);
  const after = new URL(page.url());
  if (after.searchParams.get("file") !== "image:big.png" || after.searchParams.get("vr") !== before.searchParams.get("vr") || (await zoomWords(page)) !== zoomed) {
    throw new Error(`a reload: ${before.search} (${zoomed}) became ${after.search} (${await zoomWords(page)})`);
  }
  ok(`a reload keeps file and vr (${after.search}) and the zoom ${zoomed}`);
  await screenshots(page, "done");

  await readout(server, page);
  await channelsAndTiles(server, page);
  await turnedUpright(server, page);

  // a model's texture opened from the Files panel
  await page.goto(`${server.base}/a/textured/v/1`);
  await page.getByRole("link", { name: "Open big.png" }).click();
  await page.waitForURL((u) => u.searchParams.get("file") === "texture:base:big.png");
  await drawn(page);
  const back = page.getByRole("link", { name: "← Back to the model" });
  await back.waitFor();
  await screenshots(page, "texture");
  await back.click();
  await page.locator('[role="application"][aria-label^="3D view"]').waitFor();
  if (new URL(page.url()).searchParams.has("file")) throw new Error(`Back to the model left ${page.url()}`);
  ok("a model's texture:base opened from the Files panel shows the 2D viewer with ← Back to the model, which goes back to the 3D viewer");

  // the failure card, with the local Load original
  await page.goto(`${server.base}/a/broken/v/1`);
  await page.getByRole("heading", { name: "Couldn't make zoom tiles" }).waitFor();
  await page.getByText(broken.tiles.error.slice(0, 20), { exact: false }).waitFor();
  await page.getByRole("button", { name: "Retry" }).waitFor();
  await page.getByRole("button", { name: /^Load original/ }).waitFor();
  await screenshots(page, "failed");
  ok(`truncated.png's tiles failed: the card "Couldn't make zoom tiles" with the reason ("${broken.tiles.error.slice(0, 60)}…"), Retry and Load original`);
  await context.close();

  // the paired device: the failure card without the original, and the done picture's toolbar wrapped, each control in view
  const paired = await pairedAt(server, tunnels.at(-1));
  const p = await newPage(paired.context);
  await p.goto(`${paired.base}/a/broken/v/1`);
  await p.getByRole("heading", { name: "Couldn't make zoom tiles" }).waitFor();
  await p.getByRole("button", { name: "Retry" }).waitFor();
  await sleep(1000);
  if (p.asked.includes(`/api/blobs/${broken.hash}`) || (await p.getByRole("button", { name: /^Load original/ }).count())) {
    throw new Error(`the failure card on the paired device asked ${p.asked.filter((a) => a.startsWith("/api/blobs/")).join(", ")}`);
  }
  ok("remotely the failure card shows Retry, no Load original, and the original is not fetched");

  await p.goto(`${paired.base}/a/sheet/v/1`);
  await drawn(p);
  const bar = p.getByRole("toolbar", { name: "2D viewer" });
  const controls = await bar.evaluate((el) =>
    [...el.querySelectorAll("button, [data-image-zoom]")].map((c) => {
      const { left, right } = c.getBoundingClientRect();
      return { name: c.getAttribute("aria-label") ?? c.textContent.trim(), left: Math.round(left), right: Math.round(right), width: innerWidth };
    }),
  );
  const out = controls.filter((c) => c.left < 0 || c.right > c.width);
  const names = controls.map((c) => c.name).join(", ");
  if (out.length || !["Fit", "1:1", "Pin", "Screenshot", "More"].every((n) => names.includes(n)) || p.asked.includes(`/api/blobs/${big.hash}`)) {
    throw new Error(`the toolbar at 390 px holds ${names}; out of view: ${JSON.stringify(out)}`);
  }
  await shot(p, "image-paired-390-dark");
  ok(`at 390 px on the paired device the toolbar wraps, every control in view (${names}), and the done picture loads its tiles only`);

  await bar.getByRole("button", { name: "More" }).click();
  const more = p.getByRole("menu", { name: "More" });
  await more.waitFor();
  // its items, menuitemradio and menuitemcheckbox in their sections
  const item = more.locator('[role^="menuitem"]');
  const items = (await item.allTextContents()).map((t) => t.trim());
  const wanted = ["RGB", "Red", "Green", "Blue", "Alpha", "Tile 3 × 3", "Read colour", "Notes"];
  if (!wanted.every((w) => items.includes(w)) || (await bar.getByRole("button", { name: /Channels|Tile 3 × 3|Read colour|Notes/ }).count())) {
    throw new Error(`the More Dropdown at 390 px holds ${JSON.stringify(items)}`);
  }
  await sleep(600);
  await shot(p, "image-more-390-dark");
  await item.filter({ hasText: "Read colour" }).click();
  await p.waitForURL((u) => u.searchParams.get("tool") === "read");
  ok(`at 390 px the More Dropdown holds Channels, Tile 3 × 3, Read colour and Notes (${items.join(", ")}), and Read colour switches on from it`);
  await paired.context.close();
}

try {
  browser = await launch();
  tunnels.push(await fakeTunnel(MAIN));
  await main();
  tunnels.push(await fakeTunnel(QUEUED));
  await pending();
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  for (const server of servers) await server.stop(process.exitCode === 1);
  for (const tunnel of tunnels) tunnel.close();
}
