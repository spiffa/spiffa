// A model's Review tab in headless Chromium, drawing WebGL2 on SwiftShader, against a seeded server of its own: the
// Assets page loads without the 3D chunk; box.glb and a meshopt + KTX2 GLB are drawn (the canvas is not blank) with
// a clean console; spiffaViewer.capture on a hidden page answers at once that it cannot; a second open of the KTX2 model
// takes both transcoder files from the browser's cache, as the server marks them immutable; and the Assets table shows
// the thumbnails the server drew in the Asset cell of the models and of an image, and the kind icon of a code review.
//   node page/tests/model.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// SPIFFA_TEST_KTX2_GLB names the meshopt + KTX2 GLB: by default tests/fixtures/ktx2-box.glb (fixtures/ktx2-box.mjs makes
// it). Screenshots go to page/tests/out/.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { BLANK, SPIFFA, fixtures, launch, notOk, ok, pngInfo, run, seedCodeReview, seedModel, sharp, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, cloudflared's metrics, so there is no
// tunnel
const PORT = 7760;
const TUNNEL_PORT = 7761;
const METRICS = 7762;
const BASE = `http://127.0.0.1:${PORT}`;
const KTX2_GLB = process.env.SPIFFA_TEST_KTX2_GLB ?? join(SPIFFA, "page", "tests", "fixtures", "ktx2-box.glb");
const TRANSCODER = /^\/dist\/basis-r\d+\/basis_transcoder\.(js|wasm)$/;

// the 3D chunk of the build the server embeds: the one chunk with WebGPURenderer (build.check.mjs)
function chunk3D() {
  const dist = join(SPIFFA, "web", "dist");
  const found = readdirSync(dist).filter((name) => name.endsWith(".js") && readFileSync(join(dist, name), "utf8").includes("WebGPURenderer"));
  if (found.length !== 1) throw new Error(`${found.length} chunks with WebGPURenderer in web/dist`);
  return `/dist/${found[0]}`;
}

let server;
let browser;
try {
  server = await startServer("model-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const box = seedModel(server, "box", { model: join(fixtures(), "box.glb") }, { name: "Box" });
  const ktx2Box = seedModel(server, "ktx2-box", { model: KTX2_GLB }, { name: "KTX2 box" });
  const poster = join(server.files, "poster.png");
  await sharp({ create: { width: 96, height: 64, channels: 3, background: { r: 200, g: 80, b: 40 } } }).png().toFile(poster);
  run(server.bin, ["publish", "poster", "--kind", "image", "--name", "Poster", "--as", "claude-code", "--file", `image=${poster}`], {
    cwd: server.home,
    env: server.env,
  });
  seedCodeReview(server);
  const chunk = chunk3D();

  browser = await launch();
  // the browser's HTTP cache alone, without the service worker's network-first fetches in between
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: "block" });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  let requested = [];
  page.on("request", (r) => requested.push(new URL(r.url()).pathname));

  // the list of the home's project, where the models and the image were published
  await page.goto(`${BASE}/p/${await server.handle()}/`);
  await page.locator("tbody tr", { has: page.getByRole("link", { name: "KTX2 box", exact: true }) }).waitFor();
  await sleep(500);
  if (!requested.includes("/dist/app.js") || requested.includes(chunk) || requested.some((p) => TRANSCODER.test(p))) {
    throw new Error(`loading the asset list fetched ${requested.filter((p) => p.startsWith("/dist/")).join(", ")}`);
  }
  ok(`loading the asset list fetches no 3D chunk (${chunk}) and no transcoder`);

  // the version's model drawn in the Review tab; answers the transcoder files' Resource Timing entries
  const review = async ({ slug, n }) => {
    await page.goto(`${BASE}/a/${slug}/v/${n}`);
    await page.getByRole("tab", { name: /^Review/ }).click();
    // the viewer's canvas box, once its first frame is drawn
    const viewer = page.locator('[role="application"][aria-busy="false"]');
    await viewer.or(page.getByText("Couldn't load this model")).waitFor({ timeout: 30_000 });
    if (await page.getByText("Couldn't load this model").isVisible()) throw new Error(`${slug}: the model did not load`);
    await sleep(300);
    const { spread: s } = await pngInfo(await viewer.screenshot());
    if (!(s > BLANK)) throw new Error(`${slug}: the canvas is blank (grey levels spread ${s.toFixed(2)})`);
    await shot(page, `model-${slug}-1440-dark`);
    const entries = await page.evaluate(() =>
      performance.getEntriesByType("resource").map((e) => ({ path: new URL(e.name).pathname, transferSize: e.transferSize })),
    );
    return { spread: s, transcoder: entries.filter((e) => TRANSCODER.test(e.path)) };
  };

  requested = [];
  const drawnBox = await review(box);
  if (!requested.includes(chunk)) throw new Error(`the model view did not load ${chunk}: ${requested.join(", ")}`);
  ok(`box.glb: the Review tab loads the 3D chunk and draws the model (grey levels spread ${drawnBox.spread.toFixed(1)})`);

  // a page in the background gets no animation frames, so a capture there would wait for good: it answers at once
  const hidden = await page.evaluate(async () => {
    Object.defineProperty(document, "hidden", { configurable: true, get: () => true });
    try {
      await window.spiffaViewer.capture({ width: 64, height: 64 });
      return "captured";
    } catch (e) {
      return e.message;
    } finally {
      delete document.hidden;
    }
  });
  if (!/hidden/.test(hidden)) throw new Error(`spiffaViewer.capture on a hidden page: ${hidden}`);
  ok(`spiffaViewer.capture on a hidden page answers at once: "${hidden}"`);

  const first = await review(ktx2Box);
  if (first.transcoder.length !== 2 || first.transcoder.some((e) => e.transferSize === 0)) {
    throw new Error(`the KTX2 model's first open: transcoder ${JSON.stringify(first.transcoder)}`);
  }
  ok(`${KTX2_GLB}: meshopt and KTX2 decoded, drawn (grey levels spread ${first.spread.toFixed(1)})`);

  requested = [];
  const second = await review(ktx2Box);
  if (second.transcoder.length !== 2 || second.transcoder.some((e) => e.transferSize !== 0)) {
    throw new Error(`the KTX2 model's second open: transcoder ${JSON.stringify(second.transcoder)}`);
  }
  ok("a second open of the KTX2 model takes both transcoder files from the browser's cache");

  // the thumbnails the server draws (the models in Three.js on its own browser lane, the image by resizing it), in the
  // Asset cell in place of the kind icon; a code review keeps its icon
  const pictured = ["Box", "KTX2 box", "Poster"];
  for (const until = Date.now() + 120_000; ; await sleep(1000)) {
    const listed = await server.owner("GET", "/api/assets");
    if (pictured.every((name) => listed.find((a) => a.name === name)?.thumb)) break;
    if (Date.now() > until) throw new Error(`no thumbnails after 2 minutes: ${JSON.stringify(listed.map((a) => [a.name, a.thumb]))}`);
  }
  await page.goto(`${BASE}/p/${await server.handle()}/?tab=all`);
  for (const name of pictured) {
    const cell = page.locator("tbody tr", { has: page.getByRole("link", { name, exact: true }) }).locator("td").first();
    const img = cell.locator("img");
    await img.waitFor();
    await page.waitForFunction((el) => el.complete && el.naturalWidth > 0, await img.elementHandle());
    const size = await img.boundingBox();
    if ((await cell.locator("svg").count()) || Math.round(size.width) !== 40 || Math.round(size.height) !== 40) {
      throw new Error(`${name}: the Asset cell's thumbnail is ${size.width} × ${size.height} px, with ${await cell.locator("svg").count()} icons`);
    }
  }
  await shot(page, "assets-thumbnails-1440-dark");
  // the code review is in the project of its repository
  await page.goto(`${BASE}/p/${await server.handle(join(server.home, "game"))}/?tab=all`);
  const code = page.locator("tbody tr", { has: page.getByRole("img", { name: "Code" }) }).locator("td").first();
  await code.waitFor();
  if ((await code.count()) !== 1 || (await code.locator("img").count())) throw new Error("the code review's Asset cell has no kind icon, or a thumbnail");
  ok("the Assets table shows a 40 px thumbnail in the Asset cell of the two models and the image, and the code review's kind icon");

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
