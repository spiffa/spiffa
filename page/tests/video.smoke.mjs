// The video viewer (ui-spec.md section 33) in headless Chromium against a server of its own, on the media
// fixtures (each frame carries its number in its pixels): count-24.mp4 (96 frames at 24 fps) as clip-01,
// count-24-noaudio.mp4, vfr.mp4, hlg.mp4, prores.mov, rotated.mov and corrupt.mp4 as clip-02 to clip-07:
//   - keys: → five times reads frames 1–5 from the canvas, Shift+→ 15, Home 0, and → with the focus outside the frame
//     area does nothing; J from frame 20 for 0.5 s reads 8–12 and never throws; L plays (L again 2×, then 4×) and K
//     pauses on an exact frame, the one the time reads;
//   - In at 24, Out at 47, Loop: 2.5 s of play never presents a frame outside 24–47; Shift+X clears them;
//   - the time reads 00:01.000 and f 24 at frame 24; the filmstrip has 64 tiles and a hover shows one; the waveform
//     draws from the file's media.peaks (mocked while the server answers none: then "the server answers the sound
//     track's media.peaks" is a # SKIP), and a video with no sound says "No sound track";
//   - a reload keeps f, in, out and loop;
//   - vfr.mp4 shows the variable frame rate line, hlg.mp4 the HDR chip;
//   - without VideoDecoder, the "Frames by seeking" chip, and → still reads frames 1–5;
//   - remotely, prores.mov, hlg.mp4 and rotated.mov each draw an exact first frame (rotated.mov
//     upright, 320 × 180), fetching only their playable copies, never their originals;
//   - corrupt.mp4 says "Couldn't make a playable copy" with ffmpeg's reason and Download original, and no spinner;
//   - while clip-01 plays in a loop, an agent's reply (CLI), a new version (CLI) and a finished derived file (the thread's
//     video-frame picture through its preview; a # SKIP while the preview answers none) arrive: after each, playback
//     goes on for 2 s, the <video> is the same element, and "Show v2" is offered;
//   - scrubbing: a mouse drag on the filmstrip, its button held, moves the time and the exact picture on the canvas
//     before it is let go (the address waits for the release), and the release shows the exact frame there; a drag
//     while playing pauses the video while held and plays on from the release; → still steps after it; a drag on the
//     waveform scrubs the same; a 2 s drag across a 30 s 1280 × 720 clip (clip-10, made here) reports the distinct
//     frames it painted;
//   - touch at 390 px: a tap on the frame plays and a second pauses on an exact frame, a touch drag on the filmstrip
//     moves the time and the picture before the finger lifts and lifting it shows the exact frame at the playhead, and
//     the step buttons step by a tap;
//   - screenshots at 1440 dark and light and at 390 dark;
//   - compare, count-24.mp4 as clip-08 v1 against count-24-edit.mp4 (frame 30 inverted) as its v2, ?vs=2: side
//     by side the panels are labelled A · v1 and B · v2, and a filmstrip drag shows the same frame on both before it is
//     let go; paused at frame 30 the Difference's mean |A − B| before its
//     ×4 is above 32 grey levels, at frame 5 below 1 (the proxies are lossy encodes, and frames 20–29 sit within x264's
//     reach of the edit; frame 5 does not); while playing Difference is disabled with its tooltip; after 3 s of play
//     each frame B's <video> presents is within 1 of the frame A's shows, and paused both canvases show the same exact
//     frame; Wipe at 25 % clips A to 0–25 % and B to 25–100 %; in A/B flip Space flips and the FlipChip changes; the
//     comparison Alert names the mode on screen (side by side, Wipe, A/B flip); a
//     reload keeps cmp, wipe and g; Stop comparing drops cmp; at 390 px the panels stack and More holds Compare;
//     screenshots at 1440 and 390;
//   - guides: vertical-916.mp4 as clip-09 with the zone "captions" in meta.uiZones shows the zone and its name; clip-01,
//     without zones, has the UI zones item disabled with its tooltip; Title safe, Action safe and 9:16 crop draw;
//   - the console stays clean.
//   node page/tests/video.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Screenshots go to page/tests/out/ (video-*.png).
import { join } from "node:path";
import { BLANK, FFMPEG, fakeTunnel, frameNumberOf, labelledFrame, launch, mediaFixtures, notOk, ok, pairDevice, pngInfo, run, seedMedia, shot, sleep, startServer } from "./harness.mjs";

const PORTS = { port: 8003, tunnelPort: 8004, metrics: 8005 };
const CANVAS = "canvas[data-frame]";
const BOX = "[data-video-box]";
const TIME = "[data-video-time]";
const RATE = 24;

// clip-10's source: 30 s of ffmpeg's testsrc2 at 1280 × 720 and 30 fps, H.264, made once into the media fixtures' folder
function thirtySeconds() {
  const path = join(mediaFixtures(), "thirty-seconds.mp4");
  run(FFMPEG, ["-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=1280x720:r=30:d=30", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "23", path]);
  return path;
}

let server;
let browser;
let tunnel;
const problems = [];

// a page of `context` whose console errors and page errors are problems
async function newPage(context) {
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  return page;
}

// `path` opened at `base` in `page`, once its first exact frame is drawn
async function open(page, path, base = server.base) {
  await page.goto(`${base}${path}`);
  await page.waitForFunction(() => window.__spiffaVideo, null, { timeout: 30_000 });
  await page.evaluate(() => window.__spiffaVideo.ready());
}

// the frame the time reads, once the canvas shows it; answers the number read from the canvas's pixels
async function settled(page) {
  await page.waitForFunction(
    ([time, canvas]) => {
      const at = document.querySelector(time)?.dataset.frame;
      const c = document.querySelector(canvas);
      return at !== undefined && c && !c.hidden && c.dataset.frame === at;
    },
    [TIME, CANVAS],
    { timeout: 10_000 },
  );
  return frameNumberOf(page, CANVAS);
}
const timeFrame = async (page) => Number(await page.locator(TIME).getAttribute("data-frame"));

// what the viewer shows now while a scrub's button is held: {time, drawn, read}, the frame the time reads, the one the
// canvas says it holds and the one its pixels carry (null before the canvas holds one), which the drag goes on changing
async function scrubSample(page) {
  const { beside, drawn, read } = await labelledFrame(page, CANVAS, TIME);
  return { time: beside, drawn, read };
}

// A mouse drag on `locator` at its middle height, pressed at `from` of its width, moved to `to` in `steps` moves `ms`
// apart, the button held: after each move `sample()` is called. The button is still down when it answers the samples;
// the caller lets go (page.mouse.up()).
async function mouseScrub(page, locator, [from, to], { steps = 12, ms = 80, sample = () => scrubSample(page) } = {}) {
  await locator.scrollIntoViewIfNeeded();
  const box = await locator.boundingBox();
  const y = box.y + box.height / 2;
  const x = (f) => box.x + box.width * f;
  await page.mouse.move(x(from), y);
  await page.mouse.down();
  const samples = [];
  for (let i = 1; i <= steps; i++) {
    await page.mouse.move(x(from + ((to - from) * i) / steps), y);
    await sleep(ms);
    samples.push(await sample());
  }
  return samples;
}

// the distinct values of `key` in `samples`, nulls left out
const distinct = (samples, key) => new Set(samples.map((s) => s[key]).filter((v) => v !== null));

// Before the button is let go, the time and the picture moved with the drag: the time read at least `times` frames,
// the canvas's pixels at least `pictures`, and every picture read is the frame its canvas says it holds
function followedDrag(samples, { times, pictures }, what) {
  const t = distinct(samples, "time");
  const read = distinct(samples, "read");
  if (t.size < times) throw new Error(`${what}: while dragging the time read only ${[...t]}`);
  if (read.size < pictures) throw new Error(`${what}: while dragging the canvas showed only frames ${[...read]}`);
  const wrong = samples.filter((s) => s.read !== null && s.read !== s.drawn);
  if (wrong.length) throw new Error(`${what}: the canvas said ${wrong.map((s) => `${s.drawn} but carried ${s.read}`)}`);
  return { times: t.size, pictures: read.size };
}

async function scrubbing() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await withPeaks(context);
  const page = await newPage(context);
  await open(page, "/a/clip-01/v/1");
  const strip = page.locator("[data-filmstrip]");
  await page.waitForFunction(() => document.querySelectorAll("[data-filmstrip] [data-tile]").length === 64, null, { timeout: 60_000 });

  // paused: a drag from 10 % to 80 % of the filmstrip
  const samples = await mouseScrub(page, strip, [0.1, 0.8]);
  const seen = followedDrag(samples, { times: 8, pictures: 4 }, "a mouse drag on the filmstrip");
  const address = new URL(page.url()).searchParams.get("f");
  await page.mouse.up();
  const want = Math.floor(0.8 * 96);
  const landed = await settled(page);
  if (Math.abs(landed - want) > 1 || landed !== (await timeFrame(page))) throw new Error(`released at 80 %, the canvas reads ${landed}, the time ${await timeFrame(page)}, want ${want}`);
  await page.waitForFunction((f) => new URLSearchParams(location.search).get("f") === String(f), landed);
  ok(
    `a mouse drag on the filmstrip, button held: the time read ${seen.times} frames and the canvas showed ${seen.pictures} exact pictures before release (address f stayed ${address}); released, frame ${landed} exactly, written to the address`,
  );

  // playing: the drag pauses it, and it plays on from where it is let go
  await page.locator(BOX).focus();
  await page.keyboard.press("Home");
  await settled(page);
  await page.keyboard.press("k");
  await page.waitForFunction(() => !document.querySelector("video").paused, null, { timeout: 10_000 });
  const whilePlaying = await mouseScrub(page, strip, [0.2, 0.5], {
    steps: 6,
    sample: async () => ({ ...(await scrubSample(page)), paused: await page.evaluate(() => document.querySelector("video").paused) }),
  });
  if (whilePlaying.some((x) => !x.paused)) throw new Error("the video played on during a drag of the filmstrip");
  followedDrag(whilePlaying, { times: 4, pictures: 2 }, "a drag while playing");
  await page.mouse.up();
  await page.waitForFunction(() => !document.querySelector("video").paused, null, { timeout: 5_000 });
  const playedFrom = Math.floor(0.5 * 96);
  await sleep(300);
  const now = await timeFrame(page);
  if (now < playedFrom || now > playedFrom + 24) throw new Error(`after the drag let go at frame ${playedFrom}, playing reads ${now}`);
  await page.keyboard.press("k");
  await settled(page);
  ok(`a drag while playing pauses the video while the button is held, and it plays on from frame ${playedFrom} where it is let go (${now} 0.3 s later)`);

  // the keys still step after a drag
  await page.locator(BOX).focus();
  const before = await settled(page);
  const stepped = await pressAndRead(page, "ArrowRight");
  if (stepped !== before + 1) throw new Error(`→ after a drag read ${stepped}, from ${before}`);
  ok(`→ after a drag steps ${before} → ${stepped}`);

  // the waveform scrubs as the filmstrip does
  const wave = page.locator("[data-waveform]");
  await page.waitForFunction((el) => [...(el.querySelector("div")?.shadowRoot?.querySelectorAll("canvas") ?? [])].some((c) => c.width > 0), await wave.elementHandle());
  const onWave = await mouseScrub(page, wave, [0.1, 0.6]);
  const waved = followedDrag(onWave, { times: 6, pictures: 3 }, "a drag on the waveform");
  await page.mouse.up();
  const waveLanded = await settled(page);
  if (Math.abs(waveLanded - Math.floor(0.6 * 96)) > 2) throw new Error(`released at 60 % of the waveform, the canvas reads ${waveLanded}`);
  ok(`a drag on the waveform scrubs too: ${waved.times} times and ${waved.pictures} pictures before release, frame ${waveLanded} after`);
  await context.close();
  await lyingCanvas();
}

// The drags' check sees a canvas that shows another frame than it says: here one that is drawn a frame late, each time
// the frame it was to show before
async function lyingCanvas() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await context.addInitScript((canvas) => {
    const draw = CanvasRenderingContext2D.prototype.drawImage;
    let before = null;
    CanvasRenderingContext2D.prototype.drawImage = function (picture, ...at) {
      if (!this.canvas.matches(`[data-video-box] canvas, ${canvas}`)) return draw.call(this, picture, ...at);
      draw.call(this, before ?? picture, ...at);
      before = document.createElement("canvas");
      Object.assign(before, { width: picture.width, height: picture.height });
      return draw.call(before.getContext("2d"), picture, 0, 0);
    };
  }, CANVAS);
  const page = await newPage(context);
  await open(page, "/a/clip-01/v/1");
  const samples = await mouseScrub(page, page.locator("[data-filmstrip]"), [0.1, 0.8]);
  let said = "";
  try {
    followedDrag(samples, { times: 1, pictures: 1 }, "a canvas a frame late");
  } catch (e) {
    said = e.message;
  }
  if (!said.startsWith("a canvas a frame late: the canvas said ")) throw new Error(`a canvas that shows another frame than it says passes: ${JSON.stringify(samples)}`);
  ok("a canvas that shows another frame than it says is caught in a drag");
  await context.close();
}

// How many frames a 2 s drag across a 30 s clip (clip-10, 1280 × 720 at 30 fps, 900 frames) shows: the distinct frames
// painted on the canvas and read by the time while the button is held, reported (at least 10 pictures asked)
async function scrubRate() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await newPage(context);
  await open(page, "/a/clip-10/v/1");
  const strip = page.locator("[data-filmstrip]");
  await page.waitForFunction(() => document.querySelectorAll("[data-filmstrip] [data-tile]").length === 64, null, { timeout: 60_000 });
  await page.evaluate(
    ([canvas, time]) => {
      const seen = { painted: new Set(), times: new Set() };
      window.__scrubSeen = seen;
      const c = document.querySelector(canvas);
      const t = document.querySelector(time);
      new MutationObserver(() => seen.painted.add(c.dataset.frame)).observe(c, { attributes: true, attributeFilter: ["data-frame"] });
      new MutationObserver(() => seen.times.add(t.dataset.frame)).observe(t, { attributes: true, attributeFilter: ["data-frame"] });
    },
    [CANVAS, TIME],
  );
  // the pointer moved as fast as the page takes moves, placed by the time gone, from 2 % to 98 % of the strip in 2 s
  await strip.scrollIntoViewIfNeeded();
  const box = await strip.boundingBox();
  const y = box.y + box.height / 2;
  const x = (f) => box.x + box.width * (0.02 + 0.96 * f);
  await page.mouse.move(x(0), y);
  await page.mouse.down();
  const began = Date.now();
  let moves = 0;
  for (let gone = 0; gone < 1; gone = (Date.now() - began) / 2000) {
    await page.mouse.move(x(gone), y);
    moves++;
  }
  await page.mouse.move(x(1), y);
  const took = (Date.now() - began) / 1000;
  const [painted, times] = await page.evaluate(() => [window.__scrubSeen.painted.size, window.__scrubSeen.times.size]);
  await page.mouse.up();
  const landed = await settled(page);
  if (painted < 10) throw new Error(`a ${took.toFixed(1)} s drag across the 30 s clip painted ${painted} frames`);
  ok(`a ${took.toFixed(2)} s drag across a 30 s 1280 × 720 clip (900 frames, ${moves + 1} pointer moves): ${painted} distinct frames painted, the time read ${times}; released at frame ${landed}`);
  await context.close();
}

// frame n shown (the test hook), and the viewer at it
async function showFrame(page, n) {
  await page.evaluate((f) => window.__spiffaVideo.show(f), n);
  if ((await settled(page)) !== n) throw new Error(`frame ${n} is not on the canvas`);
}

// presses `key` and answers the frame then read from the canvas
async function pressAndRead(page, key) {
  await page.keyboard.press(key);
  return settled(page);
}

// the frames the <video> presents from now on, collected in window.__presented
const recordPresented = (page) =>
  page.evaluate((rate) => {
    const v = document.querySelector("video");
    window.__presented = [];
    const each = (_, { mediaTime }) => {
      window.__presented.push(Math.round(mediaTime * rate));
      window.__presenting = v.requestVideoFrameCallback(each);
    };
    window.__presenting = v.requestVideoFrameCallback(each);
  }, RATE);

// a 1 kHz tone's peaks at half scale, 2 channels, 4 s, 200 buckets a second (the JSON of the audio-peaks recipe)
function tonePeaks() {
  const channel = Array.from({ length: 4 * 200 }, () => [0.5, -0.5]).flat();
  return { spiffaPeaks: 1, rate: 200, channels: 2, duration: 4, data: [channel, channel] };
}

// A fallback for when the server answers no peaks for a video's sound track (its file's media.peaks): made-up tone
// peaks are put into clip-01's version answers, but only into a file whose media has no peaks at all; where the server
// answers peaks (any state), the route leaves the answer alone. `mockedPeaks` says whether it ever filled one, and the
// waveform case then reports the server's peaks as a TAP # SKIP.
let mockedPeaks = false;
async function withPeaks(context) {
  const res = await fetch(`${server.base}/api/blobs?name=peaks.json`, { method: "POST", headers: { "X-Spiffa": "1" }, body: JSON.stringify(tonePeaks()) });
  if (!res.ok) throw new Error(`uploading the peaks: ${res.status} ${await res.text()}`);
  const peaks = await res.json();
  await context.route(/\/api\/assets\/clip-01\/-\/versions\/\d+(\?|$)/, async (route) => {
    const answer = await route.fetch();
    const version = await answer.json();
    for (const f of version.files) {
      if (!f.media || f.media.peaks) continue;
      f.media = { ...f.media, peaks: { state: "done", hash: peaks.hash, size: peaks.size, error: "" } };
      mockedPeaks = true;
    }
    await route.fulfill({ response: answer, json: version });
  });
}

// the page at 1440 px in dark and light, scrolled to the viewer's end (the transport and the timeline in view), then at
// 390 px in dark
async function screenshots(page) {
  await page.locator("[data-filmstrip]").evaluate((el) => el.scrollIntoView({ block: "end" }));
  await shot(page, "video-1440-dark");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, "video-1440-light");
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(600);
  await shot(page, "video-390-dark");
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the viewer scrolls sideways at 390 px");
  await page.setViewportSize({ width: 1440, height: 900 });
  await sleep(300);
}

async function keys() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await withPeaks(context);
  const page = await newPage(context);
  await open(page, "/a/clip-01/v/1");
  await page.locator(BOX).focus();
  const read = [];
  for (let i = 0; i < 5; i++) read.push(await pressAndRead(page, "ArrowRight"));
  if (read.join() !== "1,2,3,4,5") throw new Error(`→ five times read ${read}`);
  const ten = await pressAndRead(page, "Shift+ArrowRight");
  const home = await pressAndRead(page, "Home");
  if (ten !== 15 || home !== 0) throw new Error(`Shift+→ read ${ten}, Home ${home}`);
  await page.evaluate(() => document.activeElement?.blur());
  await page.keyboard.press("ArrowRight");
  await sleep(500);
  if ((await settled(page)) !== 0) throw new Error("→ with the focus outside the frame area moved the frame");
  ok("→ five times reads frames 1–5 from the canvas, Shift+→ 15, Home 0; → with the focus outside the frame area does nothing");

  await showFrame(page, 20);
  await page.keyboard.press("j");
  await page.getByText("−1×").waitFor({ timeout: 2_000 });
  await sleep(480);
  await page.keyboard.press("k");
  const back = await settled(page);
  if (back < 8 || back > 12) throw new Error(`J from frame 20 for 0.5 s read ${back}`);
  ok(`J from frame 20 for 0.5 s reads ${back}, with the speed chip −1×`);

  await page.keyboard.press("l");
  await page.waitForFunction(() => !document.querySelector("video").paused, null, { timeout: 10_000 });
  const rates = [await page.locator("video").evaluate((v) => v.playbackRate)];
  for (const chip of ["2×", "4×"]) {
    await page.keyboard.press("l");
    await page.getByText(chip, { exact: true }).waitFor({ timeout: 2_000 });
    rates.push(await page.locator("video").evaluate((v) => v.playbackRate));
  }
  await sleep(300);
  await page.keyboard.press("k");
  const paused = await settled(page);
  const at = await timeFrame(page);
  if (rates.join() !== "1,2,4" || paused !== at || paused <= back) throw new Error(`L played at ${rates}; K paused at ${at}, the canvas reads ${paused}`);
  ok(`L plays at playbackRate ${rates.join(", ")} and K pauses on frame ${at}, exactly the frame on the canvas`);

  await showFrame(page, 24);
  const time = (await page.locator(TIME).innerText()).replace(/\s+/g, " ");
  if (!time.includes("00:01.000") || !time.includes("f 24") || !time.includes("/ 00:04.000")) throw new Error(`the time at frame 24 reads "${time}"`);
  ok(`the time at frame 24 reads "${time}"`);

  await page.keyboard.press("i");
  await showFrame(page, 47);
  await page.keyboard.press("o");
  await page.keyboard.press("Shift+L");
  await page.locator("[data-video-range]").getByText("00:01.000–00:01.958").waitFor({ timeout: 2_000 });
  await recordPresented(page);
  await page.keyboard.press("k");
  await sleep(2500);
  await page.keyboard.press("k");
  const presented = await page.evaluate(() => window.__presented);
  const outside = presented.filter((n) => n < 24 || n > 47);
  const wrapped = presented.some((n, i) => i > 0 && n < presented[i - 1]);
  if (presented.length < 30 || outside.length || !wrapped) throw new Error(`with In 24, Out 47 and Loop, the video presented ${presented}`);
  ok(`In 24, Out 47 and Loop: ${presented.length} frames presented in 2.5 s, all within 24–47, looping back`);
  await settled(page);

  // reload keeps f, in, out and loop
  await showFrame(page, 30);
  const address = new URL(page.url()).searchParams;
  if ([address.get("f"), address.get("in"), address.get("out"), address.get("loop")].join() !== "30,24,47,1") throw new Error(`the address: ${page.url()}`);
  await open(page, `${new URL(page.url()).pathname}${new URL(page.url()).search}`);
  const restored = await settled(page);
  const loop = await page.getByRole("button", { name: "Loop" }).getAttribute("aria-pressed");
  if (restored !== 30 || loop !== "true" || !(await page.locator("[data-video-range]").getByText("00:01.000–00:01.958").isVisible())) {
    throw new Error(`after a reload: frame ${restored}, Loop ${loop}`);
  }
  ok("a reload keeps f, in, out and loop: frame 30, In–Out 00:01.000–00:01.958, Loop on");

  await page.locator(BOX).focus();
  await page.keyboard.press("Shift+X");
  await page.locator("[data-video-range]").waitFor({ state: "detached", timeout: 2_000 });
  const cleared = new URL(page.url()).searchParams;
  if (cleared.has("in") || cleared.has("out")) throw new Error(`after Shift+X: ${page.url()}`);
  ok("Shift+X clears In and Out, on screen and in the address");

  const strip = page.locator("[data-filmstrip]");
  await page.waitForFunction(() => document.querySelectorAll("[data-filmstrip] [data-tile]").length === 64, null, { timeout: 60_000 });
  await strip.scrollIntoViewIfNeeded();
  const box = await strip.boundingBox();
  await page.mouse.move(box.x + box.width * 0.5, box.y + box.height / 2);
  const preview = page.locator("[data-tile-preview]");
  await preview.waitFor({ timeout: 2_000 });
  const tile = await preview.getAttribute("data-tile-preview");
  const label = await preview.innerText();
  await page.mouse.move(box.x + box.width * 0.5, box.y - 200);
  await preview.waitFor({ state: "detached", timeout: 2_000 });
  ok(`the filmstrip has 64 tiles, and a hover at its middle shows tile ${tile} at ${label}`);

  const wave = page.locator("[data-waveform]");
  await wave.waitFor();
  await page.waitForFunction((el) => [...(el.querySelector("div")?.shadowRoot?.querySelectorAll("canvas") ?? [])].some((c) => c.width > 0), await wave.elementHandle());
  await sleep(500);
  const { spread } = await pngInfo(await wave.screenshot());
  if (spread <= BLANK) throw new Error(`the waveform is blank: its grey levels spread ${spread.toFixed(2)}`);
  if (mockedPeaks) {
    ok(`the sound track's waveform draws under the filmstrip from the smoke's made-up peaks (spread ${spread.toFixed(1)})`);
    ok("the server answers the sound track's media.peaks # SKIP the server answered none: the smoke made them up (withPeaks)");
  } else {
    ok(`the sound track's waveform draws under the filmstrip from the server's peaks (spread ${spread.toFixed(1)})`);
  }
  await screenshots(page);
  await context.close();
}

// clip-NN's page at 1440 px in `context`; answers the page once its first exact frame is drawn
async function opened(context, slug) {
  const page = await newPage(context);
  await open(page, `/a/${slug}/v/1`);
  return page;
}

async function states() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  let page = await opened(context, "clip-02");
  await page.getByText("No sound track").waitFor({ timeout: 10_000 });
  ok("count-24-noaudio.mp4 says No sound track under its filmstrip");
  await page.close();

  page = await opened(context, "clip-03");
  await page.getByText("Variable frame rate: shown at 29.97 fps, frames renumbered").waitFor({ timeout: 10_000 });
  ok("vfr.mp4 shows Variable frame rate: shown at 29.97 fps, frames renumbered");
  await page.close();

  page = await opened(context, "clip-04");
  await page.getByText("HDR shown as SDR").waitFor({ timeout: 10_000 });
  ok("hlg.mp4 shows the HDR shown as SDR chip");
  await page.close();

  page = await newPage(context);
  await page.goto(`${server.base}/a/clip-07/v/1`);
  await page.getByText("Couldn't make a playable copy").waitFor({ timeout: 10_000 });
  await page.getByText("moov atom not found").waitFor();
  await page.getByRole("link", { name: "Download original" }).waitFor();
  await sleep(1000);
  const spinners = await page.locator("[data-slot=spinner-icon]").count();
  if (spinners || (await page.locator("video").count())) throw new Error(`a failed copy shows ${spinners} spinners`);
  ok("corrupt.mp4 says Couldn't make a playable copy with ffmpeg's reason (moov atom not found) and Download original, and no spinner");
  await context.close();
}

async function sought() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await context.addInitScript(() => {
    delete window.VideoDecoder;
  });
  const page = await opened(context, "clip-01");
  await page.getByText("Frames by seeking").waitFor({ timeout: 10_000 });
  await showFrame(page, 0);
  await page.locator(BOX).focus();
  const read = [];
  for (let i = 0; i < 5; i++) read.push(await pressAndRead(page, "ArrowRight"));
  if (read.join() !== "1,2,3,4,5") throw new Error(`by seeking, → five times read ${read}`);
  ok("without VideoDecoder the Frames by seeking chip shows, and → five times still reads frames 1–5");
  await context.close();
}

async function remotely() {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const page = await newPage(context);
  await pairDevice(server, page, { tunnel: tunnel.tunnel });
  const asked = [];
  page.on("request", (r) => asked.push(new URL(r.url()).pathname));
  for (const [slug, name] of [
    ["clip-05", "prores.mov"],
    ["clip-04", "hlg.mp4"],
    ["clip-06", "rotated.mov"],
  ]) {
    const file = (await server.owner("GET", `/api/assets/${slug}/-/versions/1`)).files.find((f) => f.role === "video");
    asked.length = 0;
    await open(page, `/a/${slug}/v/1`, `http://${tunnel.tunnel}`);
    const first = await frameNumberOf(page, CANVAS);
    const size = await page.locator(CANVAS).evaluate((c) => [c.width, c.height]);
    const blobs = asked.filter((p) => p.startsWith("/api/blobs/"));
    if (first !== 0) throw new Error(`${name}'s first frame reads ${first}`);
    if (name === "rotated.mov" && size.join() !== "320,180") throw new Error(`rotated.mov is ${size.join(" × ")}`);
    if (!blobs.includes(`/api/blobs/${file.view.hash}`) || blobs.includes(`/api/blobs/${file.hash}`)) throw new Error(`${name} fetched ${blobs}`);
    ok(`remotely ${name} draws its exact first frame at ${size.join(" × ")}, fetching its playable copy and never its original`);
  }
  await context.close();
}

// whether, in the 2 s from now, the <video> `video` keeps playing as the same element: answers the frames it presented
async function playsOn(page, video, what) {
  const before = await page.evaluate(() => window.__presented.length);
  await sleep(2000);
  const [after, same, paused] = await page.evaluate((v) => [window.__presented.length, v === document.querySelector("video"), v.paused], video);
  if (!same || paused || after - before < 24) throw new Error(`after ${what}: same element ${same}, paused ${paused}, ${after - before} frames in 2 s`);
  return after - before;
}

async function live() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await newPage(context);
  const thread = await server.owner("POST", "/api/assets/clip-01/-/threads", {
    version: 1,
    anchor: { kind: "video", frames: [30, 30], rate: [24, 1], point: [0.5, 0.5] },
    body: "The ramp jumps here.",
  });
  await open(page, "/a/clip-01");
  await page.locator(BOX).focus();
  await page.keyboard.press("Shift+L");
  await recordPresented(page);
  await page.keyboard.press("k");
  const video = await page.locator("video").elementHandle();
  await page.waitForFunction(() => window.__presented.length > 5, null, { timeout: 10_000 });

  // the page reads the asset's threads again once the reply's event comes
  const reread = page.waitForResponse((r) => /\/api\/assets\/clip-01\/-\/threads/.test(r.url()), { timeout: 10_000 });
  run(server.bin, ["reply", thread.id.slice(0, 8), "Fixed in the next cut."], { cwd: server.home, env: server.env });
  if (!(await (await reread).text()).includes("Fixed in the next cut.")) throw new Error("the threads read again lack the reply");
  const afterReply = await playsOn(page, video, "an agent's reply");

  await seedMedia(server, "clip-01", "video", [["video", join(mediaFixtures(), "count-24-edit.mp4")]], { wait: false });
  await page.getByRole("button", { name: "Show v2" }).waitFor({ timeout: 10_000 });
  const afterVersion = await playsOn(page, video, "a new version");

  if (!(await page.getByRole("button", { name: "Show v2" }).isVisible())) throw new Error("Show v2 is gone");
  ok(
    `while clip-01 plays in a loop, an agent's reply and a new version arrive: it presents ${afterReply} and ${afterVersion} frames in the 2 s after each, the same <video> throughout, with Show v2 offered`,
  );

  // a finished derived file mid-play: the thread's video-frame picture, made through its preview. When the server
  // answers no preview for the thread (state none), this is a TAP # SKIP, never an ok.
  const preview = await server.owner("GET", `/api/threads/${thread.id}/preview`);
  if (preview.state === "none") {
    ok("a finished derived file mid-play (the thread's frame picture) # SKIP the thread's preview answers none");
  } else {
    for (let p = preview; p.state !== "done"; await sleep(250)) {
      if (p.state === "failed") throw new Error(`the thread's preview failed: ${JSON.stringify(p)}`);
      p = await server.owner("GET", `/api/threads/${thread.id}/preview`);
    }
    const afterDerived = await playsOn(page, video, "the thread's frame picture");
    if (!(await page.getByRole("button", { name: "Show v2" }).isVisible())) throw new Error("Show v2 is gone");
    ok(`while clip-01 plays, the thread's frame picture is made and finishes: it presents ${afterDerived} frames in the 2 s after, the same <video>, with Show v2 offered`);
  }
  await page.keyboard.press("k");
  await context.close();
}

// a one-finger drag of the touchscreen from (x0, y) to (x1, y) in `steps` moves `ms` apart, `sample()` called after
// each while the finger is down; answers the samples
async function touchDrag(page, [x0, x1, y], { steps = 8, ms = 30, sample = async () => null } = {}) {
  const cdp = await page.context().newCDPSession(page);
  const at = (x) => [{ x, y }];
  const samples = [];
  await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: at(x0) });
  for (let i = 1; i <= steps; i++) {
    await cdp.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: at(x0 + ((x1 - x0) * i) / steps) });
    await sleep(ms);
    samples.push(await sample());
  }
  await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  await cdp.detach();
  return samples;
}

async function touch() {
  const context = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const page = await opened(context, "clip-01");
  await page.locator(BOX).tap();
  await page.waitForFunction(() => !document.querySelector("video").paused, null, { timeout: 10_000 });
  await sleep(800);
  await page.locator(BOX).tap();
  const paused = await settled(page);
  if (paused !== (await timeFrame(page)) || paused === 0) throw new Error(`a second tap paused at ${await timeFrame(page)}, the canvas reads ${paused}`);
  ok(`a tap on the frame plays and a second tap pauses on frame ${paused}, exactly the frame on the canvas`);

  const strip = page.locator("[data-filmstrip]");
  await page.waitForFunction(() => document.querySelectorAll("[data-filmstrip] [data-tile]").length === 64, null, { timeout: 60_000 });
  await strip.scrollIntoViewIfNeeded();
  const box = await strip.boundingBox();
  const y = box.y + box.height / 2;
  const touched = await touchDrag(page, [box.x + box.width * 0.1, box.x + box.width * 0.75, y], { steps: 10, ms: 80, sample: () => scrubSample(page) });
  const followed = followedDrag(touched, { times: 6, pictures: 3 }, "a touch drag on the filmstrip");
  const scrubbed = await settled(page);
  const want = Math.floor(0.75 * 96);
  if (Math.abs(scrubbed - want) > 2) throw new Error(`a touch drag to 75 % of the filmstrip shows frame ${scrubbed}, want about ${want}`);
  ok(
    `a touch drag on the filmstrip scrubs: before the finger lifts the time read ${followed.times} frames and the canvas showed ${followed.pictures} pictures; lifting it shows the exact frame ${scrubbed} at the playhead`,
  );

  // a tap on a step button, once the time reads the frame it steps to; answers the frame then on the canvas
  const stepTap = async (name, to) => {
    await page.getByRole("button", { name }).tap();
    await page.locator(`${TIME}[data-frame="${to}"]`).waitFor({ timeout: 3_000 });
    return settled(page);
  };
  const on = await stepTap("Step forward", scrubbed + 1);
  await stepTap("Step back", scrubbed);
  const backTwice = await stepTap("Step back", scrubbed - 1);
  if (on !== scrubbed + 1 || backTwice !== scrubbed - 1) throw new Error(`the step buttons read ${on} then ${backTwice} from ${scrubbed}`);
  const sizes = await page.getByRole("button", { name: /^Step / }).evaluateAll((els) => els.map((el) => Math.min(el.offsetWidth, el.offsetHeight)));
  if (sizes.some((s) => s < 44)) throw new Error(`the step buttons are ${sizes} px`);
  ok(`the step buttons (${sizes.join(", ")} px) step by a tap: ${scrubbed} → ${on} → ${backTwice}`);
  await context.close();
}

// ---- compare and guides

// a side of the comparison, A (the version on screen) or B (the version compared with it)
const side = (page, label) => page.locator(`[data-video-side="${label}"]`);
const transport = (page) => page.getByRole("toolbar", { name: "Video transport" });
const compareGroup = (page) => transport(page).getByRole("radiogroup", { name: "Compare" });
const modeButton = (page, name) => compareGroup(page).getByRole("radio", { name });

// the open menu closed with Escape (the first may close only a tooltip over it)
async function closeMenu(page) {
  for (let i = 0; i < 3 && (await page.getByRole("menu").count()); i++) {
    await page.keyboard.press("Escape");
    await sleep(300);
  }
  await page.getByRole("menu").waitFor({ state: "detached", timeout: 2_000 });
}

// the page scrolled so `locator`'s top is just under the sticky top bar, for a screenshot
const underTopBar = (locator) =>
  locator.evaluate((el) => {
    const bar = document.body.appendChild(Object.assign(document.createElement("div"), { style: "height: var(--spiffa-sticky-h)" }));
    const h = bar.offsetHeight;
    bar.remove();
    scrollTo(0, el.getBoundingClientRect().top + scrollY - h - 8);
  });

// both sides' canvases at the frame the time reads (A's) once drawn; answers the frames read from their pixels
async function bothSettled(page) {
  await page.waitForFunction(
    (time) => {
      const at = document.querySelector(time)?.dataset.frame;
      const drawn = ["A", "B"].map((s) => document.querySelector(`[data-video-side="${s}"] canvas[data-frame]`));
      return at !== undefined && drawn.every((c) => c && !c.hidden && c.dataset.frame === at);
    },
    TIME,
    { timeout: 15_000 },
  );
  return [await frameNumberOf(page, `[data-video-side="A"] canvas[data-frame]`), await frameNumberOf(page, `[data-video-side="B"] canvas[data-frame]`)];
}

// the frame shown moved to n with the keys (Home, then Shift+→ and →), once both sides draw it
// waits until the comparison Alert above the tabs says `words`, the compare mode on screen in them
async function alertSays(page, words) {
  await page.getByText(words).waitFor({ timeout: 5_000 });
}

async function goTo(page, n) {
  await page.locator(BOX).first().focus();
  await page.keyboard.press("Home");
  for (let i = 0; i < Math.floor(n / 10); i++) await page.keyboard.press("Shift+ArrowRight");
  for (let i = 0; i < n % 10; i++) await page.keyboard.press("ArrowRight");
  await page.locator(`${TIME}[data-frame="${n}"]`).waitFor({ timeout: 5_000 });
  const [a, b] = await bothSettled(page);
  // count-24-edit.mp4's frame 30 is inverted, its number blocks with it: it reads 255 − 30
  if (a !== n || (b !== n && !(n === 30 && b === 255 - n))) throw new Error(`at frame ${n} the panels read ${a} and ${b}`);
}

// the Difference drawn for the frame shown: its mean |A − B| per pixel before its gain of 4 (its grey over 4, a lower
// bound where the grey is clamped at white)
async function differenceMean(page, n) {
  const canvas = page.locator(`canvas[data-difference][data-frames="${n},${n}"]`);
  await canvas.waitFor({ timeout: 15_000 });
  return canvas.evaluate((c) => {
    const { data } = c.getContext("2d").getImageData(0, 0, c.width, c.height);
    let sum = 0;
    for (let i = 0; i < data.length; i += 4) sum += data[i];
    return sum / (data.length / 4) / 4;
  });
}

// for `ms` from now, each frame B's <video> presents with the frame A's presented last, [a, b] at 24 fps: what the two
// panels show together each time B's changes (on a loaded machine the second video drops frames, which is no sync)
const presentedPairs = (page, ms) =>
  page.evaluate(
    ([rate, ms]) =>
      new Promise((resolve) => {
        const [a, b] = ["A", "B"].map((s) => document.querySelector(`[data-video-side="${s}"] video`));
        const pairs = [];
        let shownA = null;
        const onA = (_, { mediaTime }) => {
          shownA = Math.round(mediaTime * rate);
          callA = a.requestVideoFrameCallback(onA);
        };
        const onB = (_, { mediaTime }) => {
          if (shownA !== null) pairs.push([shownA, Math.round(mediaTime * rate)]);
          callB = b.requestVideoFrameCallback(onB);
        };
        let callB = b.requestVideoFrameCallback(onB);
        let callA = a.requestVideoFrameCallback(onA);
        setTimeout(() => {
          a.cancelVideoFrameCallback(callA);
          b.cancelVideoFrameCallback(callB);
          resolve(pairs);
        }, ms);
      }),
    [RATE, ms],
  );

async function compare() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await newPage(context);
  await page.goto(`${server.base}/a/clip-08/v/1?vs=2`);
  await bothSettled(page);
  const labels = [await side(page, "A").locator("[data-video-label]").innerText(), await side(page, "B").locator("[data-video-label]").innerText()];
  if (labels.join("|") !== "A · v1|B · v2") throw new Error(`the panels are labelled ${labels}`);
  if ((await modeButton(page, "Side by side").getAttribute("aria-checked")) !== "true") throw new Error("Side by side is not the mode");
  const [a, b] = [await side(page, "A").boundingBox(), await side(page, "B").boundingBox()];
  if (!(b.x >= a.x + a.width - 1)) throw new Error(`side by side, B (${b.x}) is not right of A (${a.x}, ${a.width} wide)`);
  await alertSays(page, "Review shows the two side by side;");
  ok(`side by side the panels are labelled ${labels.join(" and ")}, B right of A, and the comparison Alert says side by side`);

  // a drag on the filmstrip: both panels follow it, painted together
  await page.waitForFunction(() => document.querySelectorAll("[data-filmstrip] [data-tile]").length === 64, null, { timeout: 60_000 });
  const bothDrawn = () =>
    page.evaluate(() => ["A", "B"].map((s) => document.querySelector(`[data-video-side="${s}"] canvas[data-frame]`)?.dataset.frame ?? null).map((f) => (f === null ? null : Number(f))));
  const pairs = await mouseScrub(page, page.locator("[data-filmstrip]"), [0.1, 0.7], { sample: bothDrawn });
  await page.mouse.up();
  const split = pairs.filter(([a, b]) => a !== b);
  const shownA = new Set(pairs.map(([a]) => a));
  if (split.length || shownA.size < 3) throw new Error(`while dragging, the panels showed ${pairs.map((p) => p.join("/")).join(", ")}`);
  const [endA, endB] = await bothSettled(page);
  if (endA !== endB || Math.abs(endA - Math.floor(0.7 * 96)) > 1) throw new Error(`released at 70 %, the panels read ${endA} and ${endB}`);
  ok(`a drag on the filmstrip moves both panels together: ${shownA.size} frames shown before release, A and B always the same; released, both exactly at ${endA}`);

  await modeButton(page, "Difference").click();
  await goTo(page, 30);
  const edited = await differenceMean(page, 30);
  await goTo(page, 5);
  const same = await differenceMean(page, 5);
  if (!(edited > 32) || !(same < 1)) throw new Error(`the Difference's mean |A − B| reads ${edited} at frame 30 and ${same} at frame 5`);
  await page.getByText("Difference ×4", { exact: true }).waitFor();
  ok(`paused, the Difference ×4 of v1 and v2 reads a mean |A − B| of ${edited.toFixed(1)} grey levels at the inverted frame 30 and ${same.toFixed(2)} at frame 5`);

  await page.locator(BOX).first().focus();
  await page.keyboard.press("k");
  await page.waitForFunction(() => [...document.querySelectorAll("video")].every((v) => !v.paused), null, { timeout: 10_000 });
  const diff = modeButton(page, "Difference");
  if (!(await diff.isDisabled())) throw new Error("Difference is not disabled while playing");
  // the pointer is still where Difference was clicked: off it first, so the hover enters the tooltip's trigger
  await page.mouse.move(0, 0);
  await diff.locator("xpath=..").hover();
  await page.getByRole("tooltip").getByText("Pause to see the difference").waitFor({ timeout: 5_000 });
  await page.keyboard.press("k");
  await bothSettled(page);
  await page.mouse.move(0, 0);
  ok("while playing, Difference is disabled with the tooltip Pause to see the difference");

  await modeButton(page, "Side by side").click();
  await goTo(page, 0);
  await page.keyboard.press("k");
  await page.waitForFunction(() => [...document.querySelectorAll("video")].every((v) => !v.paused), null, { timeout: 10_000 });
  await sleep(3000);
  const samples = await presentedPairs(page, 400);
  await page.keyboard.press("k");
  const stopped = await bothSettled(page);
  const apart = Math.max(...samples.map(([x, y]) => Math.abs(x - y)));
  if (apart > 1 || samples.length < 3 || samples[0][0] < 48) throw new Error(`after 3 s of play the panels were at ${JSON.stringify(samples)}`);
  if (stopped[0] !== stopped[1]) throw new Error(`paused, the canvases read ${stopped}`);
  ok(`after 3 s of play the panels' frames differ by at most ${apart} (A/B as B presents ${samples.map((f) => f.join("/")).join(", ")}), and paused both show frame ${stopped[0]}`);

  await modeButton(page, "Wipe").click();
  const slider = page.getByRole("slider", { name: "Wipe" });
  await slider.focus();
  for (let i = 0; i < 5; i++) await page.keyboard.press("ArrowLeft");
  await page.waitForURL((u) => u.searchParams.get("wipe") === "0.25" && u.searchParams.get("cmp") === "wipe");
  const clips = [await side(page, "A").getAttribute("data-clip"), await side(page, "B").getAttribute("data-clip")];
  if (clips.join("|") !== "0,0.25|0.25,1" || (await slider.getAttribute("aria-valuenow")) !== "25") throw new Error(`Wipe at 25 %: clips ${clips}`);
  await alertSays(page, "Review shows the two in Wipe mode;");
  ok("Wipe at 25 %: A shows 0–25 % of the frame, B 25–100 %, the address holds cmp=wipe&wipe=0.25, and the comparison Alert names Wipe");

  await transport(page).getByRole("button", { name: "Guides" }).click();
  await page.getByRole("menuitemcheckbox", { name: "Title safe" }).click();
  await closeMenu(page);
  await page.waitForURL((u) => u.searchParams.get("g") === "title");
  await page.locator("[data-guide=title]").first().waitFor();
  await underTopBar(side(page, "A"));
  await shot(page, "video-compare-wipe-1440-dark");

  await modeButton(page, "A/B flip").click();
  const flip = page.locator("[data-flip]");
  const shown = [await flip.innerText()];
  await page.locator(BOX).first().focus();
  await page.keyboard.press("Space");
  await page.locator("[data-flip]", { hasText: "B" }).waitFor({ timeout: 2_000 });
  shown.push(await flip.innerText());
  const flipClips = [await side(page, "A").getAttribute("data-clip"), await side(page, "B").getAttribute("data-clip")];
  if (shown.join() !== "A,B" || flipClips.join("|") !== "0,0|0,1") throw new Error(`A/B flip: the chip read ${shown}, clips ${flipClips}`);
  if (await page.evaluate(() => [...document.querySelectorAll("video")].some((v) => !v.paused))) throw new Error("Space in A/B flip played the video");
  await alertSays(page, "Review shows the two in A/B flip mode;");
  ok(`in A/B flip Space flips: the FlipChip reads ${shown.join(" then ")}, and only B shows; the comparison Alert names A/B flip`);

  // a reload keeps cmp, wipe and g
  await page.reload();
  await bothSettled(page);
  const q = new URL(page.url()).searchParams;
  if ([q.get("cmp"), q.get("wipe"), q.get("g")].join() !== "flip,0.25,title") throw new Error(`after a reload: ${page.url()}`);
  if ((await modeButton(page, "A/B flip").getAttribute("aria-checked")) !== "true" || (await page.locator("[data-flip]").innerText()) !== "A") throw new Error("after a reload A/B flip is not on");
  await page.locator("[data-guide=title]").first().waitFor();
  await modeButton(page, "Wipe").click();
  if ((await page.getByRole("slider", { name: "Wipe" }).getAttribute("aria-valuenow")) !== "25") throw new Error("after a reload the wipe is not at 25 %");
  ok("a reload keeps cmp (A/B flip), wipe (25 %) and g (Title safe)");

  await page.getByRole("button", { name: "Stop comparing" }).click();
  await page.waitForURL((u) => !u.searchParams.has("vs"));
  await page.waitForFunction(() => !document.querySelector("[data-video-side]") && document.querySelector("canvas[data-frame]"), null, { timeout: 10_000 });
  if (new URL(page.url()).searchParams.has("cmp")) throw new Error(`after Stop comparing: ${page.url()}`);
  if (await transport(page).getByRole("radiogroup", { name: "Compare" }).count()) throw new Error("Compare still shows after Stop comparing");
  ok(`Stop comparing drops cmp and the second panel: ${new URL(page.url()).search}`);
  await context.close();

  // the phone: side by side, one above the other
  const phone = await browser.newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const small = await newPage(phone);
  await small.goto(`${server.base}/a/clip-08/v/1?vs=2&g=action`);
  await bothSettled(small);
  const [top, bottom] = [await side(small, "A").boundingBox(), await side(small, "B").boundingBox()];
  if (!(bottom.y >= top.y + top.height - 1)) throw new Error(`at 390 px B (${bottom.y}) is not under A (${top.y}, ${top.height} high)`);
  await underTopBar(side(small, "A"));
  await shot(small, "video-compare-390-dark");
  if (await small.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the comparison scrolls sideways at 390 px");
  await transport(small).getByRole("button", { name: "More" }).click();
  await small.getByRole("menuitemradio", { name: "Wipe" }).click();
  await small.waitForURL((u) => u.searchParams.get("cmp") === "wipe");
  ok("at 390 px the panels show one above the other, and More holds Compare");
  await phone.close();
}

const ZONE = { name: "captions", top: 0.1, bottom: 0.8, left: 0.05, right: 0.9 };

async function guides() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  let page = await opened(context, "clip-09");
  await transport(page).getByRole("button", { name: "Guides" }).click();
  await page.getByRole("menuitemcheckbox", { name: "captions" }).click();
  await closeMenu(page);
  await page.waitForURL((u) => u.searchParams.get("g") === "zone:captions");
  const zone = page.locator('[data-zone="captions"]');
  await zone.waitFor();
  await zone.getByText("captions", { exact: true }).waitFor();
  // the clear box's place on the frame, in 0–1 of the frame shown: the canvas's picture as object-contain fits it
  const box = await page.locator("canvas[data-frame]").evaluate((c) => {
    const r = c.getBoundingClientRect();
    const scale = Math.min(r.width / c.width, r.height / c.height);
    return { x: r.x + (r.width - c.width * scale) / 2, y: r.y + (r.height - c.height * scale) / 2, width: c.width * scale, height: c.height * scale };
  });
  const clear = await zone.locator("[data-zone-clear]").boundingBox();
  const at = [(clear.x - box.x) / box.width, (clear.y - box.y) / box.height, clear.width / box.width, clear.height / box.height];
  const want = [ZONE.left, ZONE.top, ZONE.right - ZONE.left, ZONE.bottom - ZONE.top];
  if (at.some((v, i) => Math.abs(v - want[i]) > 0.02)) throw new Error(`the zone's clear box is at ${at.map((v) => v.toFixed(3))}, want ${want}`);
  await underTopBar(page.locator(BOX));
  await shot(page, "video-guides-zone-1440-dark");
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(600);
  await underTopBar(page.locator(BOX));
  await shot(page, "video-guides-zone-390-dark");
  await page.setViewportSize({ width: 1440, height: 900 });
  ok(`vertical-916.mp4 with the zone captions in its meta.uiZones shows the zone and its name, its clear box at ${at.map((v) => v.toFixed(2)).join(", ")}`);
  await page.close();

  page = await opened(context, "clip-01");
  await transport(page).getByRole("button", { name: "Guides" }).click();
  const item = page.getByRole("menuitemcheckbox", { name: "UI zones" });
  if ((await item.getAttribute("aria-disabled")) !== "true") throw new Error("UI zones is not disabled on a video without zones");
  // a disabled item hears no pointer: its label's tooltip trigger does
  await item.locator("[data-slot=tooltip-trigger]").hover();
  await page.getByRole("tooltip").getByText("This video names no UI zones").waitFor({ timeout: 5_000 });
  for (const name of ["Title safe", "Action safe", "9:16 crop"]) await page.getByRole("menuitemcheckbox", { name }).click();
  await closeMenu(page);
  await page.waitForURL((u) => u.searchParams.get("g") === "title,action,crop");
  for (const guide of ["title", "action", "crop"]) await page.locator(`[data-guide=${guide}]`).waitFor();
  await underTopBar(page.locator(BOX));
  await shot(page, "video-guides-1440-dark");
  ok("a video without zones has the UI zones item disabled with its tooltip This video names no UI zones; Title safe, Action safe and 9:16 crop draw");
  await context.close();
}

let failed = false;
try {
  tunnel = await fakeTunnel(PORTS);
  server = await startServer("video", PORTS);
  browser = await launch();
  const fixture = (name) => join(mediaFixtures(), name);
  await seedMedia(server, "clip-01", "video", [["video", fixture("count-24.mp4")]]);
  for (const [slug, name] of [
    ["clip-02", "count-24-noaudio.mp4"],
    ["clip-03", "vfr.mp4"],
    ["clip-04", "hlg.mp4"],
    ["clip-05", "prores.mov"],
    ["clip-06", "rotated.mov"],
    ["clip-07", "corrupt.mp4"],
  ]) {
    await seedMedia(server, slug, "video", [["video", fixture(name)]]);
  }
  await seedMedia(server, "clip-08", "video", [["video", fixture("count-24.mp4")]]);
  await seedMedia(server, "clip-08", "video", [["video", fixture("count-24-edit.mp4")]]);
  await seedMedia(server, "clip-09", "video", [["video", fixture("vertical-916.mp4"), { uiZones: [ZONE] }]]);
  await seedMedia(server, "clip-10", "video", [["video", thirtySeconds()]]);
  await keys();
  await scrubbing();
  await scrubRate();
  await states();
  await sought();
  await remotely();
  await touch();
  await compare();
  await guides();
  await live();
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
