// The page's media base (ui-spec.md sections 33 and 34) in headless Chromium against a server of its own:
//   - a video asset (clip-01) of count-24.mp4 plays its playable copy: the network shows the proxy's hash answered
//     206 and never the original's; a canvas draws the playing proxy and reads its pixels back (blobs' CSP: sandbox),
//     the frame read from them is the frame sought; a Range: bytes=0-99 fetch from the page gets 206;
//   - with the transcode lane off, v2 (count-24-noaudio.mp4) shows "Making a playable copy" and plays nothing, and
//     loads by itself once the server runs every lane again, where it plays without a sound track;
//   - a model asset's reference video (char-06) opened with ?file=reference:count-24.mp4 shows in the video view;
//   - an audio asset (sound-01) of tone-1k.wav plays, and its waveform draws from a peaks file made here (a 1 kHz tone,
//     2 channels, 4 s), put into the file's media by a route on the version's answer, with no decodeAudioData call before play;
//   - / fetches no media chunk, and the console stays clean.
//   node page/tests/media.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Screenshots go to page/tests/out/ (media-*.png).
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { BLANK, SPIFFA, fixtures, frameNumberOf, launch, mediaFixtures, notOk, ok, pngInfo, seedMedia, shot, sleep, startServer } from "./harness.mjs";

const PORTS = { port: 8000, tunnelPort: 8001, metrics: 8002 };
// every derive lane but transcode (internal/derive recipes), so a video's playable copy stays queued
const NO_TRANSCODE = "gltf,image,vips,gzip,browser,build,ffmpeg";

let server;
let browser;
const problems = [];

// a page of `context` whose console errors and page errors are problems, with the paths it asks for and the answers
// it gets ([path, status])
async function newPage(context) {
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  page.asked = [];
  page.answers = [];
  page.on("request", (r) => page.asked.push(new URL(r.url()).pathname));
  page.on("response", (r) => page.answers.push([new URL(r.url()).pathname, r.status()]));
  return page;
}

// the page at 1440 px in dark and light, then at 390 px in dark
async function screenshots(page, name) {
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, `media-${name}-1440-dark`);
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, `media-${name}-1440-light`);
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(600);
  await shot(page, `media-${name}-390-dark`);
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`${name} scrolls sideways at 390 px`);
  await page.setViewportSize({ width: 1440, height: 900 });
  await sleep(300);
}

// plays the media element `selector` finds until its time passes `seconds`; answers its time
async function plays(page, selector, seconds = 0.5) {
  const media = page.locator(selector);
  await media.evaluate((m) => m.play());
  await page.waitForFunction(([el, s]) => el.currentTime > s, [await media.elementHandle(), seconds], { timeout: 20_000 });
  return media.evaluate((m) => m.currentTime);
}

// the hashes of version n's file of `role`: [original, playable copy]
async function hashesOf(slug, n, role) {
  const file = (await server.owner("GET", `/api/assets/${slug}/-/versions/${n}`)).files.find((f) => f.role === role);
  return [file.hash, file.view?.hash];
}

async function video() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await newPage(context);
  await seedMedia(server, "clip-01", "video", [["video", join(mediaFixtures(), "count-24.mp4")]]);
  const [original, proxy] = await hashesOf("clip-01", 1, "video");
  if (!proxy) throw new Error("clip-01 v1 has no playable copy");
  await page.goto(`${server.base}/a/clip-01/v/1`);
  const time = await plays(page, "video", 1);
  const blob = (hash) => page.answers.filter(([path]) => path === `/api/blobs/${hash}`).map(([, status]) => status);
  if (!blob(proxy).includes(206) || blob(original).length) {
    throw new Error(`the proxy answered ${blob(proxy)}, the original ${blob(original)}`);
  }
  ok(`clip-01 plays its proxy to ${time.toFixed(2)} s: ${blob(proxy).length} answers for the proxy's hash, with 206, none for the original's`);

  const read = await page.locator("video").evaluate((v) => {
    const canvas = document.createElement("canvas");
    Object.assign(canvas, { width: v.videoWidth, height: v.videoHeight });
    const ctx = canvas.getContext("2d");
    ctx.drawImage(v, 0, 0);
    return ctx.getImageData(0, 0, canvas.width, canvas.height).data.length;
  });
  await page.locator("video").evaluate((v) => {
    v.pause();
    v.currentTime = 10.5 / 24;
    return new Promise((resolve) => v.addEventListener("seeked", resolve, { once: true }));
  });
  const frame = await frameNumberOf(page, "video");
  if (frame !== 10) throw new Error(`the frame at 10.5 / 24 s reads ${frame}`);
  ok(`a canvas draws the playing proxy and reads its ${read} bytes back (blobs' CSP: sandbox); seeking to frame 10 reads 10 from its pixels`);

  const range = await page.evaluate(async (url) => {
    const res = await fetch(url, { headers: { Range: "bytes=0-99" } });
    return [res.status, (await res.arrayBuffer()).byteLength];
  }, `/api/blobs/${proxy}`);
  if (range[0] !== 206 || range[1] !== 100) throw new Error(`a Range: bytes=0-99 fetch: ${range}`);
  ok("a Range: bytes=0-99 fetch of the proxy from the page gets 206 and 100 bytes");
  await screenshots(page, "video");

  // the playable copy queued: v2 waits for it, then loads by itself once the server runs every lane again
  await server.restart({ SPIFFA_DERIVE_LANES: NO_TRANSCODE });
  await seedMedia(server, "clip-01", "video", [["video", join(mediaFixtures(), "count-24-noaudio.mp4")]], { wait: false });
  await page.goto(`${server.base}/a/clip-01/v/2`);
  await page.getByText("Making a playable copy").waitFor();
  await page.getByRole("link", { name: /^Download original \(\d+\.\d [KMG]B\)$/ }).waitFor();
  await sleep(1000);
  const [quiet] = await hashesOf("clip-01", 2, "video");
  if ((await page.locator("video").count()) || page.asked.includes(`/api/blobs/${quiet}`)) throw new Error("v2 plays something while its copy is made");
  await shot(page, "media-making-1440-dark");
  ok("with the transcode lane off, clip-01 v2 shows Making a playable copy with Download original, and nothing plays");
  await server.restart({ SPIFFA_DERIVE_LANES: undefined });
  await page.locator("video").waitFor({ timeout: 120_000 });
  const [, copy] = await hashesOf("clip-01", 2, "video");
  const at = await plays(page, "video");
  if (!page.asked.includes(`/api/blobs/${copy}`) || page.asked.includes(`/api/blobs/${quiet}`)) throw new Error(`v2 asked ${page.asked.filter((p) => p.startsWith("/api/blobs/"))}`);
  ok(`once the server runs every lane, v2 (count-24-noaudio.mp4) loads by itself and plays its proxy to ${at.toFixed(2)} s`);

  await seedMedia(server, "char-06", "model", [
    ["model", join(fixtures(), "box.glb")],
    ["reference", join(mediaFixtures(), "count-24.mp4")],
  ]);
  await page.goto(`${server.base}/a/char-06/v/1?file=reference:count-24.mp4`);
  await page.getByRole("link", { name: "← Back to the model" }).waitFor();
  const reference = await plays(page, "video");
  ok(`a model's reference video opened with ?file=reference:count-24.mp4 plays in the video view (${reference.toFixed(2)} s), with the way back to the model`);
  await context.close();
}

// the peaks of a 1 kHz tone at half scale, 2 channels, 4 s: [max, min] per bucket at 200 buckets a second
function tonePeaks() {
  const rate = 200;
  const per = 48000 / rate;
  const bucket = (b) => {
    let [max, min] = [-1, 1];
    for (let i = b * per; i < (b + 1) * per; i++) {
      const v = 0.5 * Math.sin((2 * Math.PI * 1000 * i) / 48000);
      [max, min] = [Math.max(max, v), Math.min(min, v)];
    }
    return [Number(max.toFixed(4)), Number(min.toFixed(4))];
  };
  const channel = Array.from({ length: 4 * rate }, (_, b) => bucket(b)).flat();
  return { spiffaPeaks: 1, rate, channels: 2, duration: 4, data: [channel, channel] };
}

async function sound() {
  await seedMedia(server, "sound-01", "audio", [["audio", join(mediaFixtures(), "tone-1k.wav")]]);
  const res = await fetch(`${server.base}/api/blobs?name=peaks.json`, { method: "POST", headers: { "X-Spiffa": "1" }, body: JSON.stringify(tonePeaks()) });
  if (!res.ok) throw new Error(`uploading the peaks: ${res.status} ${await res.text()}`);
  const peaks = await res.json();

  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await context.addInitScript(() => {
    window.__decodes = 0;
    const decode = BaseAudioContext.prototype.decodeAudioData;
    BaseAudioContext.prototype.decodeAudioData = function (...args) {
      window.__decodes++;
      return decode.apply(this, args);
    };
  });
  const page = await newPage(context);
  // the audio-peaks file Spiffa makes once its recipe lands, in the version's answer
  await page.route((url) => url.pathname === "/api/assets/sound-01/-/versions/1", async (route) => {
    const answer = await route.fetch();
    const version = await answer.json();
    for (const f of version.files) f.media = { ...f.media, peaks: { state: "done", hash: peaks.hash, size: peaks.size, error: "" } };
    await route.fulfill({ response: answer, json: version });
  });
  await page.goto(`${server.base}/a/sound-01/v/1`);
  const box = page.locator("[data-waveform]");
  await box.waitFor();
  await page.waitForFunction((el) => [...(el.querySelector("div")?.shadowRoot?.querySelectorAll("canvas") ?? [])].some((c) => c.width > 0), await box.elementHandle());
  await sleep(500);
  const { spread } = await pngInfo(await box.screenshot());
  if (spread <= BLANK) throw new Error(`the waveform is blank: its grey levels spread ${spread.toFixed(2)}`);
  // the waveform draws before anything is decoded; the engine (window.__spiffaAudio, audio/engine.js) decodes on play
  const decodes = await page.evaluate(() => window.__decodes);
  if (decodes !== 0) throw new Error(`${decodes} decodeAudioData calls before play`);
  await page.getByRole("button", { name: "Play", exact: true }).click();
  await page.waitForFunction(() => window.__spiffaAudio?.playing() && window.__spiffaAudio.time() > 0.5, null, { timeout: 20_000 });
  const time = await page.evaluate(() => window.__spiffaAudio.time());
  await page.getByRole("button", { name: "Pause", exact: true }).click();
  ok(`sound-01 (tone-1k.wav) plays to ${time.toFixed(2)} s; its waveform draws from the peaks (spread ${spread.toFixed(1)}), with no decodeAudioData call before play`);
  await screenshots(page, "audio");
  await context.close();
}

// the built chunks a media view loads: the views' own and those holding a media library
function mediaChunks() {
  const dist = join(SPIFFA, "page", "public", "dist");
  const marked = (name) => /wavesurfer was destroyed|MultiBufferStream/.test(readFileSync(join(dist, name), "utf8"));
  return readdirSync(dist).filter((name) => name.endsWith(".js") && (/^(Video|Audio)-/.test(name) || marked(name)));
}

async function home() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await newPage(context);
  // the asset list of the home's project, where the media were published
  await page.goto(`${server.base}/p/${await server.handle()}/`);
  await page.getByText("clip-01").first().waitFor();
  await sleep(1000);
  const chunks = mediaChunks();
  const fetched = page.asked.filter((path) => chunks.some((name) => path === `/dist/${name}`));
  if (chunks.length < 2 || fetched.length) throw new Error(`the media chunks ${chunks}; the asset list fetched ${fetched}`);
  ok(`the asset list fetches none of the ${chunks.length} media chunks (${chunks.join(", ")})`);
  await context.close();
}

let failed = false;
try {
  server = await startServer("media", PORTS);
  browser = await launch();
  await video();
  await sound();
  await home();
  if (problems.length) throw new Error(`console: ${problems.join(" | ")}`);
  ok("the console stays clean");
} catch (e) {
  failed = true;
  notOk(e.stack ?? e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(failed);
}
