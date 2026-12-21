// The video viewer's exact frames (ui-spec.md section 33) in headless Chromium against a server of its own,
// on count-24.mp4 (96 frames at 24 fps, each carrying its number in its pixels), published as clip-01:
//   - decoded by VideoDecoder: window.__spiffaVideo.show(n) for 0, 95 and 100 random frames draws frame n on the frame's
//     canvas every time, in mode decode; every VideoFrame the decoder put out is closed, and the decoded frames kept
//     stay within 64 MB;
//   - with no VideoDecoder, the same frames by seeking the <video>, in mode seek;
//   - with no review rate in the file's media (its stats pending or failed), the panel still shows, counting the frames
//     at the proxy's own rate;
//   - in mode seek, a <video> whose copy fails to load fails every frame asked for with the failure line, and one whose
//     copy never comes fails its frame within SEEK_MS, so no request waits for good;
//   - remotely, on a paired device: every request for the video is a Range request for its playable
//     copy, never for its original, with at most 4 in flight;
//   - the console stays clean.
//   node page/tests/video-frames.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
import { join } from "node:path";
import { fakeTunnel, frameNumberOf, launch, mediaFixtures, notOk, ok, pairDevice, seedMedia, startServer } from "./harness.mjs";

const PORTS = { port: 8015, tunnelPort: 8016, metrics: 8017 };
const CANVAS = "canvas[data-frame]";
const BUDGET = 64 << 20;
// frames.js's SEEK_MS, with a margin
const SEEK_WAIT = 15_000 + 5_000;
const FAILURE = "Couldn't read the exact frames";

let server;
let browser;
let tunnel;
const problems = [];

// 0, 95 and 100 frames of 0–95 from a fixed seed, the same in every case
function framesToShow() {
  let seed = 24;
  const random = () => (seed = (seed * 48271) % 2147483647) / 2147483647;
  return [0, 95, ...Array.from({ length: 100 }, () => Math.floor(random() * 96))];
}

// a page of `context` whose console errors and page errors are problems
async function newPage(context) {
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  return page;
}

// clip-01 v1 opened at `base` in `page`, once its first exact frame is drawn; answers the frame source's mode
async function open(page, base) {
  await page.goto(`${base}/a/clip-01/v/1`);
  await page.waitForFunction(() => window.__spiffaVideo, null, { timeout: 30_000 });
  await page.evaluate(() => window.__spiffaVideo.ready());
  return page.evaluate(() => window.__spiffaVideo.mode());
}

// shows each of `frames` through the test hook and reads the number on the canvas; answers the misses ["n read m"]
async function showEach(page, frames) {
  const misses = [];
  for (const n of frames) {
    await page.evaluate((f) => window.__spiffaVideo.show(f), n);
    const read = await frameNumberOf(page, CANVAS);
    if (read !== n) misses.push(`${n} read ${read}`);
  }
  return misses;
}

// VideoDecoder wrapped so the page counts the frames it puts out and those closed, in window.__frameCounts
function countFrames() {
  const counts = { out: 0, closed: 0 };
  window.__frameCounts = counts;
  const Decoder = window.VideoDecoder;
  if (!Decoder) return;
  window.VideoDecoder = class extends Decoder {
    constructor({ output, error }) {
      super({
        output(frame) {
          counts.out++;
          const close = frame.close.bind(frame);
          let closed = false;
          frame.close = () => {
            if (!closed) counts.closed++;
            closed = true;
            close();
          };
          output(frame);
        },
        error,
      });
    }
  };
}

async function decoded() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await context.addInitScript(countFrames);
  const page = await newPage(context);
  const mode = await open(page, server.base);
  if (mode !== "decode") throw new Error(`the frames' mode is ${mode}, want decode`);
  const frames = framesToShow();
  const misses = await showEach(page, frames);
  if (misses.length) throw new Error(`decoded frames read wrong: ${misses.join(", ")}`);
  ok(`decoded by VideoDecoder: frames 0, 95 and 100 random ones each read their own number on the canvas`);

  const { out, closed } = await page.evaluate(() => window.__frameCounts);
  const bytes = await page.evaluate(() => window.__spiffaVideo.cacheBytes());
  if (out === 0 || closed !== out) throw new Error(`the decoder put out ${out} frames, ${closed} closed`);
  if (bytes > BUDGET) throw new Error(`the frames kept hold ${bytes} bytes`);
  ok(`every one of the ${out} VideoFrames the decoder put out was closed, and the frames kept hold ${bytes} bytes (at most 64 MB)`);
  await context.close();
}

async function sought() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await context.addInitScript(() => {
    delete window.VideoDecoder;
  });
  const page = await newPage(context);
  const mode = await open(page, server.base);
  if (mode !== "seek") throw new Error(`without VideoDecoder the frames' mode is ${mode}, want seek`);
  const misses = await showEach(page, framesToShow());
  if (misses.length) throw new Error(`sought frames read wrong: ${misses.join(", ")}`);
  ok("without VideoDecoder the frames come by seeking the <video>: the same frames each read their own number");
  await context.close();
}

// the media of every file the API answers without its review rate, as while its stats are pending or failed
async function withoutRate(route) {
  const res = await route.fetch();
  if (!(res.headers()["content-type"] ?? "").includes("json")) return route.fulfill({ response: res });
  const strip = (v) => {
    if (Array.isArray(v)) v.forEach(strip);
    else if (v && typeof v === "object") {
      if ("filmstripTiles" in v) delete v.rate;
      Object.values(v).forEach(strip);
    }
  };
  const body = await res.json();
  strip(body);
  return route.fulfill({ response: res, json: body });
}

async function noRate() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  let stripped = 0;
  await context.route("**/api/**", (route) => {
    stripped++;
    return withoutRate(route);
  });
  const page = await newPage(context);
  const mode = await open(page, server.base);
  const misses = await showEach(page, framesToShow().slice(0, 30));
  if (misses.length) throw new Error(`frames without a review rate read wrong: ${misses.join(", ")}`);
  if (!stripped) throw new Error("no API answer was stripped of its rate");
  ok(`with no review rate in the file's media the panel shows (mode ${mode}), its frames counted at the proxy's own rate`);
  await context.close();
}

// a page in mode seek whose <video> requests for the copy `media` answers; the page's own errors are problems, the
// failed loads it logs are not
async function seekPage(media) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await context.addInitScript(() => {
    delete window.VideoDecoder;
  });
  await context.route("**/api/blobs/**", (route) => (route.request().resourceType() === "media" ? media(route) : route.fallback()));
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  await page.goto(`${server.base}/a/clip-01/v/1`);
  await page.waitForFunction(() => window.__spiffaVideo, null, { timeout: 30_000 });
  const mode = await page.evaluate(() => window.__spiffaVideo.mode());
  if (mode !== "seek") throw new Error(`without VideoDecoder the frames' mode is ${mode}, want seek`);
  return { context, page };
}

// shows each of `frames` at once; answers how each settled ("ok" or its error), within `wait` ms or throws
async function settled(page, frames, wait) {
  return page.evaluate(
    ([fs, ms]) =>
      Promise.race([
        Promise.all(fs.map((f) => window.__spiffaVideo.show(f).then(() => "ok", (e) => e.message))),
        new Promise((_, reject) => setTimeout(() => reject(new Error(`frames ${fs} still unsettled after ${ms} ms`)), ms)),
      ]),
    [frames, wait],
  );
}

async function seekFailures() {
  let { context, page } = await seekPage((route) => route.abort("failed"));
  const broken = await settled(page, [5, 6, 7], SEEK_WAIT);
  if (broken.includes("ok")) throw new Error(`frames of a copy that failed to load: ${broken}`);
  await page.getByText(FAILURE).waitFor({ timeout: 5_000 });
  ok(`in mode seek a copy that fails to load fails every frame asked for (${broken[0]}), with the failure line`);
  await context.close();

  ({ context, page } = await seekPage(() => {}));
  const started = Date.now();
  // the panel's own frame 0 waits its SEEK_MS first, then frame 5 its own
  const stalled = await settled(page, [5], 2 * SEEK_WAIT);
  if (stalled[0] === "ok") throw new Error("a frame of a copy that never came was drawn");
  await page.getByText(FAILURE).waitFor({ timeout: 5_000 });
  ok(`in mode seek a copy that never comes fails its frame in ${Math.round((Date.now() - started) / 1000)} s (${stalled[0]}), with the failure line`);
  await context.close();
}

async function device() {
  const file = (await server.owner("GET", "/api/assets/clip-01/-/versions/1")).files.find((f) => f.role === "video");
  const [original, proxy] = [file.hash, file.view?.hash];
  const context = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const page = await newPage(context);
  await pairDevice(server, page, { tunnel: tunnel.tunnel });

  const asked = [];
  let inFlight = 0;
  let most = 0;
  const ofVideo = (r) => [original, proxy].some((hash) => new URL(r.url()).pathname === `/api/blobs/${hash}`);
  const done = (r) => ofVideo(r) && inFlight--;
  page.on("request", (r) => {
    if (!ofVideo(r)) return;
    most = Math.max(most, ++inFlight);
    asked.push(r.allHeaders().then((h) => [new URL(r.url()).pathname, h.range]));
  });
  page.on("requestfinished", done);
  page.on("requestfailed", done);

  const mode = await open(page, `http://${tunnel.tunnel}`);
  const misses = await showEach(page, framesToShow().slice(0, 30));
  if (misses.length) throw new Error(`frames on the paired device read wrong: ${misses.join(", ")}`);
  const requests = await Promise.all(asked);
  const wrong = requests.filter(([path, range]) => path !== `/api/blobs/${proxy}` || !/^bytes=\d+-\d*$/.test(range ?? ""));
  if (!requests.length || wrong.length) throw new Error(`the video's requests: ${JSON.stringify(requests)}`);
  if (most > 4) throw new Error(`${most} requests for the video were in flight at once`);
  ok(`remotely (mode ${mode}) the ${requests.length} requests for the video are Range requests for its playable copy, none for its original, at most ${most} in flight`);
  await context.close();
}

let failed = false;
try {
  tunnel = await fakeTunnel(PORTS);
  server = await startServer("video-frames", PORTS);
  browser = await launch();
  await seedMedia(server, "clip-01", "video", [["video", join(mediaFixtures(), "count-24.mp4")]]);
  await decoded();
  await sought();
  await noRate();
  await seekFailures();
  await device();
  if (problems.length) throw new Error(`console: ${problems.join(" | ")}`);
  ok("the console stays clean");
} catch (e) {
  failed = true;
  notOk(e.stack ?? e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(failed);
  tunnel?.close();
}
