// The audio viewer (ui-spec.md section 34) in headless Chromium against a server of its own, on sound-01:
//   - v3 (sweep.wav) draws its waveform from the peaks, with no decodeAudioData call (a wrapped counter);
//   - the spectrogram's brightest row at 4 s is within 3 px of hzToY of the sweep's frequency there;
//   - zoom in → tiles of a shorter length load, and the minimap shows;
//   - In, Out and Loop by their keys: 3 s of play stay inside the loop;
//   - a reload keeps t, zoom, in and out;
//   - a drag on the waveform, its button held, moves the time and the playhead with every move while a playing sound
//     pauses, and on release the sound plays on from there;
//   - the Loudness card of v1 (tone-1k.wav) reads −41.1 LUFS, and v2 (the tone 3 dB louder) "(+3.0 since v1)"; v4
//     (silence.wav) reads "—";
//   - v5 (garbage.wav) says "Couldn't read this sound" with ffmpeg's reason and Download, and no spinner; v6
//     (trunc.wav, about 1 s as ffmpeg reads it) and v7 (short.wav) draw their waveforms, with no spinner left;
//   - on room-01, v1 (the room fixture) shows the 2 × 2 grid and near's Reference; the cells show their gains and Raw
//     levels zeroes them; today/near played 1 s, then 2 (mix a) lands with the playhead under 20 ms off the audio clock
//     and an AnalyserNode on the output showing no gap (no 10 ms below −60 dBFS); X toggles the last two cells; a cell
//     whose sound cannot be decoded, or fetched (404), says "Couldn't play far.wav" with the reason in a toast while
//     the cell before plays on and is the playing one again;
//   - while v1's room plays, an agent's reply, a new version (v2, with a mix of new sounds) and its peaks arrive: the
//     playhead goes on (under 20 ms off the audio clock, measured from before each arrives), the engine is
//     the same, and Show v2 is offered, not swapped in;
//   - v3 (variant:a tone-1k.wav, variant:b noise.wav, reference sweep.wav) is one row of A, B and Reference; A played
//     1 s, then 2: B at the same moment with no gap; the Reference (8 s) played from 3 s, A (4 s) at 5 s and B (4 s)
//     at 5.5 s play on silently and the Reference again at 6 s carries on from there; play stops at 8 s, and Play
//     starts again at 0;
//   - v4, a 3 × 4 room of 3-minute WAVs of seeded noise, at 390 px with isMobile and hasTouch: the budget is the
//     phone's 200 MB; after a reload with __spiffaAudioBudget at 2.5 buffers, switching through all 12 cells while
//     playing stays within it, each cell still decoding shows its Spinner while the one before plays on, every switch
//     lands with no gap, and play never stops;
//   - remotely, after a restart with SPIFFA_AUDIOCOPY_MIN=1024, v8 (noise.wav) plays its light copy with the
//     copy's chip, and Load original switches to the original;
//   - screenshots of sweep.wav and of the room at 1440 dark and light and at 390 dark; the console stays clean.
//   flock ~/.cache/spiffa-test/locks/audio.smoke.lock node page/tests/audio.smoke.mjs   (in the checkout)
// Screenshots go to page/tests/out/ (audio-*.png).
import { copyFileSync, mkdirSync } from "node:fs";
import { basename, dirname, join } from "node:path";
import { hzToY, scaleOf } from "../src/audio/scale.js";
import { BLANK, FFMPEG, fakeTunnel, HANG, launch, mediaFixtures, notOk, ok, pairDevice, pngInfo, run, seedMedia, shot, sleep, startServer } from "./harness.mjs";

const PORTS = { port: 8006, tunnelPort: 8007, metrics: 8008 };
const SLUG = "sound-01";
// the sweep's frequency at t seconds (media-fixtures.mjs: 20 Hz to 20 kHz over 8 s by equal ratios)
const sweepHz = (t) => 20 * 1000 ** (t / 8);

let server;
let browser;
let tunnel;
const problems = [];

// a page of `context` whose console errors and page errors are problems, with the paths it asks for ([path, search])
async function newPage(context) {
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  page.asked = [];
  page.on("request", (r) => {
    const url = new URL(r.url());
    page.asked.push([url.pathname, url.searchParams]);
  });
  return page;
}

// a context counting decodeAudioData calls in window.__decodes
async function newContext(options = {}) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, ...options });
  await context.addInitScript(() => {
    window.__decodes = 0;
    const decode = BaseAudioContext.prototype.decodeAudioData;
    BaseAudioContext.prototype.decodeAudioData = function (...args) {
      window.__decodes++;
      return decode.apply(this, args);
    };
  });
  return context;
}

// waits until the view's waveform has drawn its canvases; answers the waveform's locator
async function waveformDrawn(page) {
  const box = page.locator("[data-waveform]");
  await box.waitFor();
  await page.waitForFunction((el) => [...(el.querySelector("div")?.shadowRoot?.querySelectorAll("canvas") ?? [])].some((c) => c.width > 0), await box.elementHandle());
  return box;
}

// the spectrogram tiles' lengths the page asked for
const tileLengths = (page) => page.asked.filter(([path]) => path.endsWith("/spectrogram")).map(([, q]) => Number(q.get("s")));

// the spectrogram canvas's brightest row at `seconds`, in CSS pixels from its top, once that column is drawn
function brightestRow(page, seconds, duration) {
  return page.waitForFunction(
    ([s, d]) => {
      const canvas = document.querySelector("[data-spectrogram] canvas");
      if (!canvas?.width) return null;
      const x = Math.min(canvas.width - 1, Math.round((s / d) * canvas.width));
      const column = canvas.getContext("2d", { willReadFrequently: true }).getImageData(x, 0, 1, canvas.height).data;
      let [best, row] = [0, -1];
      for (let y = 0; y < canvas.height; y++) if (column[4 * y] > best) [best, row] = [column[4 * y], y];
      return best > 64 ? (row + 0.5) * (canvas.clientHeight / canvas.height) : null;
    },
    [seconds, duration],
  ).then((h) => h.jsonValue());
}

// the playhead of the page's engine (window.__spiffaAudio, audio/engine.js), and a seek of it
const engineTime = (page) => page.evaluate(() => window.__spiffaAudio.time());
const seekTo = (page, t) => page.evaluate((s) => window.__spiffaAudio.seek(s), t);

// the Loudness card's value of `key` (integrated, lra, truePeak, duration), once its stats are read
async function loudness(page, key) {
  const value = page.locator(`[data-loudness=${key}] dd`);
  await value.waitFor();
  return value.innerText();
}

async function screenshots(page, name) {
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, `audio-${name}-1440-dark`);
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, `audio-${name}-1440-light`);
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(800);
  await shot(page, `audio-${name}-390-dark`);
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`${name} scrolls sideways at 390 px`);
  await page.setViewportSize({ width: 1440, height: 900 });
  await sleep(300);
}

// v1 and v2: a tone, then the same tone 3 dB louder; v3 the sweep; v4 silence; v5 garbage; v6 trunc; v7 short
async function seed() {
  const fx = mediaFixtures();
  const louder = join(server.files, "tone-1k-plus3.wav");
  run(FFMPEG, ["-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-i", join(fx, "tone-1k.wav"), "-af", "volume=3dB", "-c:a", "pcm_s16le", louder]);
  for (const path of [join(fx, "tone-1k.wav"), louder, ...["sweep.wav", "silence.wav", "garbage.wav", "trunc.wav", "short.wav"].map((f) => join(fx, f))]) {
    await seedMedia(server, SLUG, "audio", [["audio", path]]);
  }
}

async function sweep() {
  const context = await newContext();
  const page = await newPage(context);
  await page.goto(`${server.base}/a/${SLUG}/v/3`);
  const box = await waveformDrawn(page);
  await sleep(300);
  const { spread } = await pngInfo(await box.screenshot());
  if (spread <= BLANK) throw new Error(`the waveform is blank: its grey levels spread ${spread.toFixed(2)}`);
  if ((await page.evaluate(() => window.__decodes)) !== 0) throw new Error("the page decoded the sound");
  ok(`v3 (sweep.wav) draws its waveform from the peaks (spread ${spread.toFixed(1)}), with no decodeAudioData call`);

  const row = await brightestRow(page, 4, 8);
  const want = hzToY(sweepHz(4), 192, scaleOf(48000));
  if (Math.abs(row - want) > 3) throw new Error(`the brightest row at 4 s is ${row.toFixed(1)} px, want ${want.toFixed(1)} (${sweepHz(4).toFixed(0)} Hz)`);
  ok(`the spectrogram's brightest row at 4 s is ${row.toFixed(1)} px, ${Math.abs(row - want).toFixed(1)} px from hzToY of ${sweepHz(4).toFixed(0)} Hz`);

  const before = Math.min(...tileLengths(page));
  if (await page.locator("[data-minimap]").isVisible()) throw new Error("the minimap shows while the whole sound is fitted");
  for (let i = 0; i < 4; i++) await page.getByRole("button", { name: "Zoom in" }).click();
  await page.waitForFunction((s) => Number(document.querySelector("[data-spectrogram]")?.dataset.tileSeconds) < s, before);
  await page.waitForFunction(() => Number(document.querySelector("[data-spectrogram]")?.dataset.tilesFetched) > 0);
  await page.waitForFunction(() => {
    const map = document.querySelector("[data-minimap]");
    const canvases = [...(map?.querySelectorAll("div") ?? [])].flatMap((d) => [...(d.shadowRoot?.querySelectorAll("canvas") ?? [])]);
    return map && !map.hidden && canvases.some((c) => c.width > 0);
  });
  const after = Math.min(...tileLengths(page));
  if (!(after < before)) throw new Error(`zoomed in, the tiles asked for are of ${after} s, as before (${before} s)`);
  ok(`zoomed in, tiles of ${after} s load (fitted: ${before} s), and the minimap shows`);
  for (let i = 0; i < 4; i++) {
    const out = page.getByRole("button", { name: "Zoom out" });
    if (await out.isDisabled()) break;
    await out.click();
  }

  // In at 1 s, Out at 2 s and Loop, by their keys, with the view focused; then 3 s of play
  await page.locator("[data-audio-view]").focus();
  await seekTo(page, 1);
  await page.keyboard.press("i");
  await seekTo(page, 2);
  await page.keyboard.press("o");
  await page.keyboard.press("Shift+L");
  await seekTo(page, 1);
  await page.keyboard.press("Space");
  await page.waitForFunction(() => window.__spiffaAudio.playing());
  const times = [];
  for (const until = Date.now() + 3000; Date.now() < until; await sleep(25)) times.push(await engineTime(page));
  await page.keyboard.press("Space");
  const [low, high] = [Math.min(...times), Math.max(...times)];
  // the time can pass Out by up to a frame before the player takes it back to In
  if (low < 1 - 0.01 || high > 2 + 0.05 || high - low < 0.9) throw new Error(`3 s of looped play went from ${low.toFixed(3)} to ${high.toFixed(3)} s`);
  ok(`In 1 s, Out 2 s, Loop (I, O, Shift+L): 3 s of play stay within ${low.toFixed(3)}–${high.toFixed(3)} s`);

  // a reload keeps t, zoom, in and out
  await page.waitForFunction(() => !window.__spiffaAudio.playing());
  await seekTo(page, 1.5);
  await page.getByRole("button", { name: "Zoom in" }).click();
  await page.waitForFunction(() => new URLSearchParams(location.search).has("zoom") && new URLSearchParams(location.search).get("t") === "1.500");
  const address = new URL(page.url()).searchParams;
  await page.reload();
  await waveformDrawn(page);
  await page.waitForFunction(() => document.querySelector("[data-audio-time]")?.dataset.seconds === "1.500");
  const range = await page.locator("[data-audio-range]").innerText();
  const again = new URL(page.url()).searchParams;
  for (const key of ["t", "zoom", "in", "out", "loop"]) if (again.get(key) !== address.get(key)) throw new Error(`after the reload ${key} is ${again.get(key)}, was ${address.get(key)}`);
  if (range !== "00:01.000–00:02.000" || !(await page.locator("[data-minimap]").isVisible())) throw new Error(`after the reload the range reads ${range}, and the minimap is hidden`);
  ok(`a reload keeps t=${address.get("t")}, zoom=${address.get("zoom")}, in=${address.get("in")} and out=${address.get("out")}`);

  await page.goto(`${server.base}/a/${SLUG}/v/3`);
  await waveformDrawn(page);
  await brightestRow(page, 4, 8);
  await screenshots(page, "sweep");
  await context.close();
}

// A drag on v3's waveform, its button held: the time and the engine's playhead follow every move before it is let go,
// a sound playing pauses meanwhile, and on release it plays on from there and the address's t is written.
async function waveDrag() {
  const context = await newContext();
  const page = await newPage(context);
  await page.goto(`${server.base}/a/${SLUG}/v/3`);
  const wave = await waveformDrawn(page);
  const box = await wave.boundingBox();
  // the waveform under the time ruler
  const y = box.y + box.height - 30;
  const x = (f) => box.x + box.width * f;
  await page.locator("[data-audio-view]").focus();
  await seekTo(page, 0);
  await page.keyboard.press("Space");
  await page.waitForFunction(() => window.__spiffaAudio.playing());
  await page.mouse.move(x(0.1), y);
  await page.mouse.down();
  const samples = [];
  for (let i = 1; i <= 10; i++) {
    await page.mouse.move(x(0.1 + (0.5 * i) / 10), y);
    await sleep(60);
    samples.push(
      await page.evaluate(() => ({ shown: document.querySelector("[data-audio-time]")?.dataset.seconds, at: window.__spiffaAudio.time(), playing: window.__spiffaAudio.playing(), t: new URLSearchParams(location.search).get("t") })),
    );
  }
  const shown = new Set(samples.map((s) => s.shown));
  if (samples.some((s) => s.playing)) throw new Error("the sound played on while the waveform was dragged");
  if (shown.size < 6) throw new Error(`while dragging the waveform the time read only ${[...shown]}`);
  const last = samples.at(-1).at;
  if (Math.abs(last - 0.6 * 8) > 0.2) throw new Error(`dragged to 60 % of 8 s, the playhead is at ${last.toFixed(3)} s`);
  const addressed = new Set(samples.map((s) => s.t));
  await page.mouse.up();
  await page.waitForFunction(() => window.__spiffaAudio.playing());
  const resumed = await engineTime(page);
  if (resumed < 4.7 || resumed > 5.6) throw new Error(`let go at 4.8 s, the sound plays from ${resumed.toFixed(3)} s`);
  await page.keyboard.press("Space");
  await page.waitForFunction(() => !window.__spiffaAudio.playing());
  await page.waitForFunction(() => Number(new URLSearchParams(location.search).get("t")) >= 4.7);
  ok(
    `a drag on the waveform, button held: the time read ${shown.size} values and the playhead reached ${last.toFixed(2)} s before release, the sound paused meanwhile (the address's t ${[...addressed].join(", ") || "unset"}); let go, it plays on from ${resumed.toFixed(2)} s`,
  );
  await context.close();
}

async function loudnessCards() {
  const context = await newContext();
  const page = await newPage(context);
  await page.goto(`${server.base}/a/${SLUG}/v/1`);
  const v1 = await loudness(page, "integrated");
  if (v1 !== "−41.1 LUFS") throw new Error(`v1's integrated loudness reads ${v1}`);
  await page.goto(`${server.base}/a/${SLUG}/v/2`);
  const v2 = await loudness(page, "integrated");
  if (!v2.endsWith("(+3.0 since v1)")) throw new Error(`v2's integrated loudness reads ${v2}`);
  await page.goto(`${server.base}/a/${SLUG}/v/4`);
  const v4 = await loudness(page, "integrated");
  if (v4 !== "—") throw new Error(`silence.wav's integrated loudness reads ${v4}`);
  ok(`the Loudness card: tone-1k.wav ${v1}, 3 dB louder ${v2}, silence.wav ${v4}`);
  await context.close();
}

async function unreadable() {
  const context = await newContext();
  const page = await newPage(context);
  await page.goto(`${server.base}/a/${SLUG}/v/5`);
  await page.getByRole("heading", { name: "Couldn't read this sound" }).waitFor();
  await page.getByText("no 'fmt ' or 'XMA2' tag found").waitFor();
  await page.getByRole("link", { name: "Download" }).waitFor();
  const spinners = await page.locator("[data-slot=spinner-icon]").count();
  if (spinners) throw new Error(`garbage.wav shows ${spinners} spinners`);
  ok("v5 (garbage.wav) says Couldn't read this sound with ffmpeg's reason (no 'fmt ' or 'XMA2' tag found) and Download, and no spinner");
  for (const [n, name] of [
    [6, "trunc.wav"],
    [7, "short.wav"],
  ]) {
    await page.goto(`${server.base}/a/${SLUG}/v/${n}`);
    await waveformDrawn(page);
    await page.locator("[data-loudness=integrated] dd").waitFor();
    await sleep(500);
    const spinning = await page.locator("[data-slot=spinner-icon]").count();
    if (spinning) throw new Error(`${name} shows ${spinning} spinners once drawn`);
    const time = await page.locator("[data-audio-time]").innerText();
    ok(`v${n} (${name}) draws its waveform (${time.replace(/\s+/g, " ")}), with no spinner left`);
  }
  await context.close();
}

// v8, noise.wav published after a restart with a light copy for any WAV over 1 KiB, on a paired device
async function lightCopy() {
  await server.restart({ SPIFFA_AUDIOCOPY_MIN: "1024" });
  await seedMedia(server, SLUG, "audio", [["audio", join(mediaFixtures(), "noise.wav")]]);
  let file;
  for (const until = Date.now() + HANG; ; await sleep(500)) {
    file = (await server.owner("GET", `/api/assets/${SLUG}/-/versions/8`)).files[0];
    if (file.view?.state === "done") break;
    if (Date.now() > until) throw new Error(`v8's light copy: ${JSON.stringify(file.view)}`);
  }
  const context = await newContext({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });
  const page = await newPage(context);
  // the server reads the fake tunnel's address again within seconds of a read that timed out while the CLI, run
  // synchronously above, held this process
  for (let tries = 0; ; tries++) {
    try {
      await pairDevice(server, page, { tunnel: tunnel.tunnel });
      break;
    } catch (e) {
      if (tries > 20 || !/the quick tunnel is not running/.test(e.message)) throw e;
      await sleep(1000);
    }
  }
  await page.goto(`http://${tunnel.tunnel}/a/${SLUG}/v/8`);
  await page.getByText("Light copy · FLAC 48 kHz").waitFor();
  await waveformDrawn(page);
  const fetched = (hash) => page.asked.some(([path]) => path === `/api/blobs/${hash}`);
  // nothing is decoded before the first play, which plays the copy
  await page.getByRole("button", { name: "Play" }).tap();
  await page.waitForFunction((hash) => window.__spiffaAudio.playing() && window.__spiffaAudio.current().includes(hash), file.view.hash);
  if (!fetched(file.view.hash) || fetched(file.hash)) throw new Error(`remotely the copy was fetched: ${fetched(file.view.hash)}, the original: ${fetched(file.hash)}`);
  await page.getByRole("button", { name: /^Load original/ }).tap();
  await page.waitForFunction((hash) => window.__spiffaAudio.playing() && window.__spiffaAudio.current().includes(hash), file.hash);
  if (!fetched(file.hash)) throw new Error("Load original fetched nothing of the original");
  ok("remotely v8 plays its light copy with the chip Light copy · FLAC 48 kHz, and Load original switches to the original as it plays");
  await context.close();
}

// ---- the listening room (room-01)

const ROOM = "room-01";
// the 3 × 4 room's sounds: 3 minutes of seeded noise each, mono at 24 kHz, its mixes across and its situations down
const BIG = { mixes: ["today", "a", "b", "c"], situations: ["near", "mid", "far"], seconds: 180, rate: 24000 };
// a decoded buffer of the big room at the engine's 48 kHz: float32, one channel
const BIG_BUFFER = BIG.seconds * 48000 * 4;
let published = 0;

// Publishes the next version of ROOM through the CLI as Claude Code: `files` lists [role, path], each copied into a
// folder of its own under the server's files so names may repeat across roles. Unless `wait` is false it waits until
// every sound's stats and peaks are made. Answers the version's number.
async function publishRoom(files, { wait = true } = {}) {
  const args = ["publish", ROOM, "--kind", "audio", "--name", ROOM, "--as", "claude-code"];
  for (const [role, path] of files) {
    const dir = join(server.files, ROOM, String(++published));
    mkdirSync(dir, { recursive: true });
    const copy = join(dir, basename(path));
    copyFileSync(path, copy);
    args.push("--file", `${role}=${copy}`);
  }
  const said = run(server.bin, args, { cwd: server.home, env: server.env });
  const n = Number(said.match(/^Published \S+ v(\d+)/m)?.[1]);
  if (!n) throw new Error(`spiffa publish ${ROOM} said: ${said}`);
  if (wait) await roomMade(n);
  return n;
}

// version n of ROOM's files once every sound's stats and peaks are made
async function roomMade(n, seconds = 900) {
  const path = `/api/assets/${ROOM}/-/versions/${n}`;
  for (const until = Date.now() + seconds * 1000; ; await sleep(500)) {
    const { files } = await server.owner("GET", path);
    const stats = await Promise.all(files.map((f) => server.owner("GET", `${path}/media-stats?${new URLSearchParams({ role: f.role, name: f.name })}`)));
    if (stats.every((s) => s.state !== "pending") && files.every((f) => f.media?.peaks?.state === "done")) return files;
    if (Date.now() > until) throw new Error(`${ROOM} v${n} after ${seconds} s: stats ${stats.map((s) => s.state)}, peaks ${files.map((f) => f.media?.peaks?.state)}`);
  }
}

// the file of `files` of `role` named `name`
const fileNamed = (files, role, name) => files.find((f) => f.role === role && f.name === name);

// Taps the page's engine (window.__spiffaAudio): an AnalyserNode on its output that holds the last 0.68 s of what it
// plays, and every frame [wall ms, playhead, playing, decoded bytes, audio clock] in window.__samples, the playhead and
// the clock of one moment; the engine is kept as window.__first, to tell it is the same one later.
function tapEngine(page) {
  return page.evaluate(() => {
    const engine = window.__spiffaAudio;
    const analyser = engine.output.context.createAnalyser();
    analyser.fftSize = 32768;
    engine.output.connect(analyser);
    Object.assign(window, { __first: engine, __analyser: analyser, __samples: [] });
    const sample = () => {
      // the audio clock goes on while this runs, and for long where the page has to wait for the processor in between
      let [clock, at] = [];
      do {
        clock = analyser.context.currentTime;
        at = engine.time();
      } while (analyser.context.currentTime !== clock);
      window.__samples.push([performance.now(), at, engine.playing(), engine.decodedBytes(), clock]);
      requestAnimationFrame(sample);
    };
    requestAnimationFrame(sample);
  });
}

// the quietest 10 ms (in steps of 5 ms) of the last 0.68 s the engine played, in dBFS
function quietest(page) {
  return page.evaluate(() => {
    const analyser = window.__analyser;
    const data = new Float32Array(analyser.fftSize);
    analyser.getFloatTimeDomainData(data);
    const w = Math.round(analyser.context.sampleRate * 0.01);
    let least = Infinity;
    for (let i = 0; i + w <= data.length; i += Math.floor(w / 2)) {
      let sum = 0;
      for (let j = i; j < i + w; j++) sum += data[j] * data[j];
      least = Math.min(least, 10 * Math.log10(sum / w + 1e-20));
    }
    return least;
  });
}

// What the samples since wall time `since` (ms) say of the playhead, against the audio clock, which is what is heard (on
// a busy machine it falls behind the wall clock): {slip}, the most it moved off it between two frames, in seconds (a loop
// of `loop` seconds wrapping is none); {stall}, the least it moved in any 100 ms of it; {playing}, whether it played
// throughout; {decoded}, the most decoded bytes; {frames}, how many samples there are.
function playhead(page, since, loop = 0) {
  return page.evaluate(
    ([from, length]) => {
      const samples = window.__samples.filter(([wall]) => wall >= from);
      const unlooped = (off) => (length ? off - Math.round(off / length) * length : off);
      let [slip, stall, playing, decoded] = [0, Infinity, true, 0];
      for (const [i, [, t, on, bytes, clock]] of samples.entries()) {
        playing &&= on;
        decoded = Math.max(decoded, bytes);
        if (i === 0) continue;
        const [, before, , , clockBefore] = samples[i - 1];
        slip = Math.max(slip, Math.abs(unlooped(t - before - (clock - clockBefore))));
        const later = samples.find(([, , , , c]) => c >= clock + 0.1);
        if (later && !length) stall = Math.min(stall, later[1] - t);
      }
      return { slip, stall, playing, decoded, frames: samples.length };
    },
    [since, loop],
  );
}

const wallNow = (page) => page.evaluate(() => performance.now());
const playingHash = (page, hash) => page.waitForFunction((h) => window.__spiffaAudio.playing() && window.__spiffaAudio.current()?.includes(h), hash);
// the texts of the room's cells, row by row
const cellTexts = (page) => page.locator("[data-room-cell]").allInnerTexts();

// A switch by `press` while playing to the file `to`: it lands with the playhead going on, under 20 ms off the audio
// clock it plays on from frame to frame across the switch, and no 10 ms below −60 dBFS. Answers {slip, quiet}. `loop` is
// the length of the loop it plays in, if it does.
async function switchCheck(page, press, to, loop = 0) {
  const since = await wallNow(page);
  await press();
  await playingHash(page, to.hash);
  await sleep(200);
  const quiet = await quietest(page);
  const { slip, playing } = await playhead(page, since - 200, loop);
  if (!playing || !(slip < 0.02) || !(quiet >= -60)) {
    throw new Error(`a switch to ${to.role}:${to.name}: playing ${playing}, the playhead slipped ${(slip * 1000).toFixed(1)} ms, the quietest 10 ms ${quiet.toFixed(1)} dBFS`);
  }
  return { slip, quiet };
}

// v1, the room fixture: today and a by near and far, with near's Reference
async function roomFixture() {
  const fx = join(mediaFixtures(), "room");
  const n = await publishRoom([
    ["mix:today", join(fx, "today", "near.wav")],
    ["mix:today", join(fx, "today", "far.wav")],
    ["mix:a", join(fx, "a", "near.wav")],
    ["mix:a", join(fx, "a", "far.wav")],
    ["situation:near", join(fx, "ref-near.wav")],
  ]);
  const { files } = await server.owner("GET", `/api/assets/${ROOM}/-/versions/${n}`);
  const context = await newContext();
  const page = await newPage(context);
  await page.goto(`${server.base}/a/${ROOM}/v/${n}`);
  await page.locator("[data-room]").waitFor();
  await waveformDrawn(page);
  const cols = await page.locator("[data-room] thead th").allInnerTexts();
  const rows = await page.locator("[data-room] tbody th").allInnerTexts();
  const empty = await page.locator("[data-room] td").getByText("—", { exact: true }).count();
  if (cols.join() !== "today,a,Reference" || rows.join() !== "near,far" || (await page.locator("[data-room-cell]").count()) !== 5 || empty !== 1) {
    throw new Error(`the room reads columns ${cols}, rows ${rows}, ${empty} empty`);
  }
  ok("the room fixture shows today and a across, near and far down, and near's Reference (far's —)");

  // the gains once every cell's loudness is read: the quietest 0.0 dB, the others turned down; Raw levels zeroes them
  await page.waitForFunction(() => [...document.querySelectorAll("[data-room-cell]")].filter((c) => c.innerText !== "0.0 dB").length >= 3);
  const gains = await cellTexts(page);
  if (!gains.includes("0.0 dB") || !gains.every((g) => /^(0\.0|−\d+\.\d) dB$/.test(g))) throw new Error(`the cells' gains read ${gains}`);
  await page.getByText("Level-matched").click();
  await page.getByText("Raw levels").waitFor();
  const raw = await cellTexts(page);
  if (!raw.every((g) => g === "0.0 dB") || new URL(page.url()).searchParams.get("raw") !== "1") throw new Error(`with Raw levels the cells read ${raw} at ${page.url()}`);
  await page.getByText("Raw levels").click();
  await page.getByText("Level-matched").waitFor();
  ok(`the cells show their gains (${gains.join(", ")}), and Raw levels zeroes them with raw=1`);

  // today/near played for 1 s, then 2: mix a, at the same moment. It plays in a loop, as the sounds are 3 s long, which
  // the way to the next step may outlast on a busy machine
  const [todayNear, aNear] = [fileNamed(files, "mix:today", "near.wav"), fileNamed(files, "mix:a", "near.wav")];
  await tapEngine(page);
  await page.locator("[data-audio-view]").focus();
  await page.keyboard.press("Shift+L");
  await page.keyboard.press("Space");
  await playingHash(page, todayNear.hash);
  await sleep(1000);
  const { slip, quiet } = await switchCheck(page, () => page.keyboard.press("2"), aNear, 3);
  if (new URL(page.url()).searchParams.get("cell") !== "a~near") throw new Error(`after 2 the address is ${page.url()}`);
  ok(`today/near played 1 s, then 2: mix a with the playhead ${(slip * 1000).toFixed(1)} ms off the audio clock and no gap (quietest 10 ms ${quiet.toFixed(1)} dBFS), cell=a~near`);

  await page.keyboard.press("x");
  await playingHash(page, todayNear.hash);
  await page.keyboard.press("x");
  await playingHash(page, aNear.hash);
  await page.keyboard.press("Space");
  ok("X goes back to today/near and X again to a/near");

  // a/near plays; today/far's sound cannot be decoded, a/far's cannot be fetched: each says so in a toast, and a/near
  // plays on as the playing cell
  const [todayFar, aFar] = [fileNamed(files, "mix:today", "far.wav"), fileNamed(files, "mix:a", "far.wav")];
  await page.route(`**/api/blobs/${todayFar.hash}*`, (r) => r.fulfill({ status: 200, contentType: "audio/wav", body: "not a sound" }));
  await page.route(`**/api/blobs/${aFar.hash}*`, (r) => r.fulfill({ status: 404, contentType: "text/plain", body: "gone" }));
  await page.keyboard.press("Space");
  await playingHash(page, aNear.hash);
  const reasons = [];
  for (const [f, reason] of [
    [todayFar, /decode/i],
    [aFar, /The server answered 404/],
  ]) {
    const toasts = page.getByText("Couldn't play far.wav");
    const before = await toasts.count();
    await page.locator(`[data-room-cell="${f.id}"]`).click();
    await page.waitForFunction((n) => [...document.querySelectorAll("*")].filter((e) => e.childElementCount === 0 && e.textContent === "Couldn't play far.wav").length > n, before);
    const said = await page.getByText(reason).last().innerText();
    reasons.push(said);
    await page.waitForFunction((id) => document.querySelector(`[data-room-cell="${id}"]`)?.dataset.playing !== undefined, aNear.id);
    const state = await page.evaluate((id) => ({ playing: window.__spiffaAudio.playing(), spinners: document.querySelectorAll("[data-room-cell] [data-slot=spinner-icon]").length, cell: new URLSearchParams(location.search).get("cell") }), f.id);
    if (!state.playing || !(await page.evaluate((h) => window.__spiffaAudio.current().includes(h), aNear.hash)) || state.spinners || state.cell !== "a~near") {
      throw new Error(`after ${f.role}:${f.name} failed: playing ${state.playing}, ${state.spinners} spinners, cell=${state.cell}`);
    }
  }
  await page.keyboard.press("Space");
  // the 404 is the browser's console error the failure was made of, not the page's
  problems.splice(0, problems.length, ...problems.filter((p) => !/status of 404/.test(p)));
  ok(`a cell that cannot be decoded or fetched says Couldn't play far.wav (${reasons.join("; ")}) while a/near plays on as the playing cell`);
  await context.close();
}

// While v1's room plays in a loop: an agent's reply, a new version (v2, v1's room with a new mix b of sounds never
// published, so their peaks are made anew) and that version's peaks made (their derivative.done events). After each,
// the playhead goes on, the engine is the same, and Show v2 is offered.
async function liveRoom() {
  const thread = await server.owner("POST", `/api/assets/${ROOM}/-/threads`, { version: 1, body: "The far mix sounds thin." });
  const context = await newContext();
  const page = await newPage(context);
  // what the page hears of the server's events: its WebSocket's frames, or its polls' answers
  const events = [];
  page.on("websocket", (socket) => socket.on("framereceived", ({ payload }) => events.push(String(payload))));
  page.on("response", async (r) => {
    if (/\/api\/events/.test(r.url())) events.push(await r.text().catch(() => ""));
  });
  await page.goto(`${server.base}/a/${ROOM}`);
  await waveformDrawn(page);
  await tapEngine(page);
  await page.locator("[data-audio-view]").focus();
  await page.keyboard.press("Shift+L");
  await page.keyboard.press("Space");
  await page.waitForFunction(() => window.__spiffaAudio.playing());
  await sleep(500);
  // whether, from wall time `since` (taken before the event was made) to 2 s after it landed, the room played on as it
  // did, with the same engine
  const playsOn = async (what, since) => {
    await sleep(2000);
    const { slip, playing, frames } = await playhead(page, since, 3);
    const same = await page.evaluate(() => window.__spiffaAudio === window.__first);
    if (!playing || !same || !(slip < 0.02) || frames < 5) throw new Error(`after ${what}: playing ${playing}, same engine ${same}, the playhead slipped ${(slip * 1000).toFixed(1)} ms over ${frames} frames`);
    return slip;
  };

  const reread = page.waitForResponse((r) => new RegExp(`/api/assets/${ROOM}/-/threads`).test(r.url()));
  const beforeReply = await wallNow(page);
  run(server.bin, ["reply", thread.id.slice(0, 8), "Thickened in the next mix."], { cwd: server.home, env: server.env });
  if (!(await (await reread).text()).includes("Thickened in the next mix.")) throw new Error("the threads read again lack the reply");
  const afterReply = await playsOn("an agent's reply", beforeReply);

  const fx = join(mediaFixtures(), "room");
  const mixB = ["near", "far"].map((situation, i) => {
    const path = join(server.files, "mix-b", `${situation}.wav`);
    mkdirSync(dirname(path), { recursive: true });
    run(FFMPEG, ["-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", `anoisesrc=seed=${7 + i}:color=pink:amplitude=0.1:r=48000:d=3`, "-c:a", "pcm_s16le", path]);
    return ["mix:b", path];
  });
  const beforeVersion = await wallNow(page);
  const n = await publishRoom(
    [
      ["mix:today", join(fx, "today", "near.wav")],
      ["mix:today", join(fx, "today", "far.wav")],
      ["mix:a", join(fx, "a", "near.wav")],
      ["mix:a", join(fx, "a", "far.wav")],
      ...mixB,
    ],
    { wait: false },
  );
  await page.getByRole("button", { name: `Show v${n}` }).waitFor();
  const afterVersion = await playsOn("a new version", beforeVersion);

  await roomMade(n);
  for (const until = Date.now() + HANG; !events.some((e) => e.includes('"derivative.done"') && e.includes(`"version":${n}`)); await sleep(200)) {
    if (Date.now() > until) throw new Error(`the page heard no derivative.done of v${n}`);
  }
  // the peaks may be made as soon as the version is published: from then on
  const afterPeaks = await playsOn("v2's peaks made", beforeVersion);
  if (!(await page.getByRole("button", { name: `Show v${n}` }).isVisible())) throw new Error(`Show v${n} is gone`);
  ok(
    `while v1's room plays in a loop, an agent's reply, v${n} and v${n}'s peaks arrive: the playhead keeps to the audio clock within ${[afterReply, afterVersion, afterPeaks].map((s) => (s * 1000).toFixed(1)).join(", ")} ms, the same engine throughout, Show v${n} offered`,
  );
  await page.keyboard.press("Space");
  await context.close();
}

// variant:a tone-1k.wav, variant:b noise.wav and reference sweep.wav, one row of candidates
async function candidates() {
  const fx = mediaFixtures();
  const n = await publishRoom([
    ["variant:a", join(fx, "tone-1k.wav")],
    ["variant:b", join(fx, "noise.wav")],
    ["reference", join(fx, "sweep.wav")],
  ]);
  const { files } = await server.owner("GET", `/api/assets/${ROOM}/-/versions/${n}`);
  const context = await newContext();
  const page = await newPage(context);
  await page.goto(`${server.base}/a/${ROOM}/v/${n}`);
  await page.locator("[data-room]").waitFor();
  await waveformDrawn(page);
  const cols = await page.locator("[data-room] thead th").allInnerTexts();
  const rows = await page.locator("[data-room] tbody th").allInnerTexts();
  if (cols.join() !== "A,B,Reference" || rows.join() !== "Candidates") throw new Error(`the candidates' room reads columns ${cols}, rows ${rows}`);
  await tapEngine(page);
  await page.locator("[data-audio-view]").focus();
  await page.keyboard.press("Shift+L"); // the sounds are 4 s long
  await page.keyboard.press("Space");
  await playingHash(page, fileNamed(files, "variant:a", "tone-1k.wav").hash);
  await sleep(1000);
  const [a, b, reference] = [fileNamed(files, "variant:a", "tone-1k.wav"), fileNamed(files, "variant:b", "noise.wav"), fileNamed(files, "reference", "sweep.wav")];
  const { slip, quiet } = await switchCheck(page, () => page.keyboard.press("2"), b, 4);
  await page.keyboard.press("Space");
  await page.keyboard.press("Shift+L");
  ok(`v${n}'s candidates are one row, A, B and Reference; A played 1 s, then 2: B with the playhead ${(slip * 1000).toFixed(1)} ms off the audio clock and no gap (quietest ${quiet.toFixed(1)} dBFS)`);

  // the Reference (8 s) from 3 s; at 5 s A (4 s) and at 5.5 s B (4 s), two cells in a row shorter than the playhead:
  // silent, the playhead runs on; at 6 s the Reference again, carrying on from there
  await page.waitForFunction(() => !window.__spiffaAudio.playing());
  await page.keyboard.press("3");
  await page.waitForFunction((h) => window.__spiffaAudio.current()?.includes(h), reference.hash);
  await seekTo(page, 3);
  await page.keyboard.press("Space");
  // the keys are pressed in the page, at their moments: the play goes on, and ends at 8 s, however long a key takes to
  // get there from here
  const { since, at } = await page.evaluate(
    async ([a, b, reference]) => {
      const engine = window.__spiffaAudio;
      const until = async (so) => {
        for (const end = performance.now() + 60_000; !so(); await new Promise(requestAnimationFrame)) {
          if (performance.now() > end) throw new Error(`the play stands at ${engine.time()} s`);
        }
      };
      const press = async (digit, hash) => {
        document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: digit, code: `Digit${digit}`, bubbles: true, cancelable: true }));
        await until(() => engine.current()?.includes(hash));
      };
      await until(() => engine.time() >= 5);
      const since = performance.now();
      await press("1", a);
      await until(() => engine.time() >= 5.5);
      await press("2", b);
      await until(() => engine.time() >= 6);
      await press("3", reference);
      await until(() => engine.time() >= 6.3);
      return { since, at: engine.time() };
    },
    [a.hash, b.hash, reference.hash],
  );
  const across = await playhead(page, since);
  if (!across.playing || !(across.slip < 0.02) || !(at > 6)) {
    throw new Error(`A (4 s) at 5 s, B (4 s) at 5.5 s, then the Reference at 6 s: playing ${across.playing}, the playhead slipped ${(across.slip * 1000).toFixed(1)} ms, at ${at.toFixed(3)} s`);
  }
  // it plays to the Reference's end, then Play starts again from 0
  await page.waitForFunction(() => !window.__spiffaAudio.playing());
  const ended = await engineTime(page);
  if (Math.abs(ended - 8) > 0.01) throw new Error(`the play stopped at ${ended.toFixed(3)} s, not the Reference's end`);
  await page.keyboard.press("Space");
  await page.waitForFunction(() => window.__spiffaAudio.playing());
  await sleep(300);
  const again = await engineTime(page);
  await page.keyboard.press("Space");
  if (!(again > 0.1 && again < 7)) throw new Error(`Play at the end played from ${again.toFixed(3)} s on`);
  ok(`the Reference from 3 s, A (4 s) at 5 s, B (4 s) at 5.5 s and the Reference at 6 s: the playhead ran on within ${(across.slip * 1000).toFixed(1)} ms of the audio clock to ${at.toFixed(3)} s; the play stopped at ${ended.toFixed(3)} s, and Play started again from 0 (${again.toFixed(3)} s)`);
  await context.close();
}

// v3: a 3 × 4 room of 3-minute sounds on a phone
async function bigRoom() {
  const dir = join(server.files, "big-room");
  const files = [];
  let seed = 10;
  for (const situation of BIG.situations) {
    for (const mix of BIG.mixes) {
      const path = join(dir, mix, `${situation}.wav`);
      mkdirSync(dirname(path), { recursive: true });
      run(FFMPEG, ["-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", `anoisesrc=seed=${++seed}:color=white:amplitude=0.1:r=${BIG.rate}:d=${BIG.seconds}`, "-c:a", "pcm_s16le", "-ac", "1", path]);
      files.push([`mix:${mix}`, path]);
    }
  }
  const n = await publishRoom(files);
  const { files: made } = await server.owner("GET", `/api/assets/${ROOM}/-/versions/${n}`);
  const phone = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true };

  // the phone's default budget, then a budget of 2.5 buffers
  let context = await newContext(phone);
  let page = await newPage(context);
  await page.goto(`${server.base}/a/${ROOM}/v/${n}`);
  await page.locator("[data-room]").waitFor();
  const budget = await page.evaluate(() => window.__spiffaAudio.budget());
  if (budget !== 200 * 1024 ** 2) throw new Error(`on the phone the budget is ${budget} bytes`);
  await context.close();
  context = await newContext(phone);
  await context.addInitScript((bytes) => (window.__spiffaAudioBudget = bytes), 2.5 * BIG_BUFFER);
  page = await newPage(context);
  await page.goto(`${server.base}/a/${ROOM}/v/${n}`);
  await page.locator("[data-room]").waitFor();
  await waveformDrawn(page);
  await tapEngine(page);
  // a Spinner seen in a cell while another plays: the cell's file id
  await page.evaluate(() => {
    window.__spun = new Set();
    new MutationObserver(() => {
      for (const spinner of document.querySelectorAll("[data-room-cell] [data-slot=spinner-icon]")) {
        if (window.__spiffaAudio.playing()) window.__spun.add(spinner.closest("[data-room-cell]").dataset.roomCell);
      }
    }).observe(document.body, { subtree: true, childList: true });
  });
  await page.getByRole("button", { name: "Play" }).tap();
  const order = BIG.situations.flatMap((s) => BIG.mixes.map((m) => fileNamed(made, `mix:${m}`, `${s}.wav`)));
  await playingHash(page, order[0].hash);
  const actual = await page.evaluate(() => window.__spiffaAudio.budget());
  let [worstSlip, quietestAll, stall, decoded] = [0, Infinity, Infinity, 0];
  for (const file of order.slice(1)) {
    // on a busy machine the way through the cells may outlast the sounds
    if ((await engineTime(page)) > BIG.seconds / 2) await seekTo(page, 0);
    await sleep(1000);
    const since = (await wallNow(page)) - 500;
    const { slip, quiet } = await switchCheck(page, () => page.locator(`[data-room-cell="${file.id}"]`).tap(), file);
    if (!(await page.evaluate((id) => window.__spun.has(String(id)), file.id))) throw new Error(`${file.role}:${file.name} showed no Spinner while it was decoded`);
    const way = await playhead(page, since);
    if (!way.playing || way.stall < 0.05 || way.decoded > actual) throw new Error(`to ${file.role}:${file.name}: playing ${way.playing}, the least 100 ms of play moved ${way.stall.toFixed(3)} s, the most decoded ${way.decoded} of ${actual} bytes`);
    [worstSlip, quietestAll] = [Math.max(worstSlip, slip), Math.min(quietestAll, quiet)];
    [stall, decoded] = [Math.min(stall, way.stall), Math.max(decoded, way.decoded)];
  }
  await page.getByRole("button", { name: "Pause" }).tap();
  ok(
    `a 3 × 4 room of 3-minute sounds at 390 px: the phone's budget is 200 MB; within ${(actual / 2 ** 20).toFixed(0)} MB (2.5 buffers) every cell switched to while playing (each showing its Spinner while the one before played on) landed within ${(worstSlip * 1000).toFixed(1)} ms of the audio clock with no gap (quietest 10 ms ${quietestAll.toFixed(1)} dBFS), at most ${(decoded / 2 ** 20).toFixed(0)} MB decoded, and play never stopped (the least 100 ms moved ${(stall * 1000).toFixed(0)} ms)`,
  );
  await context.close();
}

// the room fixture's screenshots
async function roomScreenshots() {
  const context = await newContext();
  const page = await newPage(context);
  await page.goto(`${server.base}/a/${ROOM}/v/1`);
  await page.locator("[data-room]").waitFor();
  await waveformDrawn(page);
  await page.waitForFunction(() => [...document.querySelectorAll("[data-room-cell]")].some((c) => c.innerText !== "0.0 dB"));
  await brightestRow(page, 1.5, 3);
  await screenshots(page, "room");
  await context.close();
}

let failed = false;
try {
  tunnel = await fakeTunnel(PORTS);
  server = await startServer("audio", PORTS);
  browser = await launch();
  await seed();
  await sweep();
  await waveDrag();
  await loudnessCards();
  await unreadable();
  await roomFixture();
  await liveRoom();
  await candidates();
  await bigRoom();
  await roomScreenshots();
  await lightCopy();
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
