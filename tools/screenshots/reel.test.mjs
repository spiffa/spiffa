// The reel (reel.mjs) in the headless shell the smoke tests use (page/tests/harness.mjs), filming fixtures/counter.html,
// a page that draws the number of the film frame its clock is at. The clips are read back with ffmpeg and ffprobe
// (SPIFFA_FFMPEG and SPIFFA_FFPROBE when set) and their frames with sharp.
//   node --test tools/screenshots/reel.test.mjs        (in the checkout, after make derive)
import assert from "node:assert/strict";
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { closeSync, existsSync, mkdtempSync, openSync, readdirSync, readSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, test } from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";
import { launch, sharp } from "../../page/tests/harness.mjs";
import { encode, openReel } from "./reel.mjs";

const FFMPEG = process.env.SPIFFA_FFMPEG || "ffmpeg";
const FFPROBE = process.env.SPIFFA_FFPROBE || "ffprobe";
const FIXTURES = fileURLToPath(new URL("fixtures/", import.meta.url));
// a small window at device scale 1, so a test films in seconds
const SMALL = { size: { width: 320, height: 200 }, scale: 1 };
const LOOSE = { maxBytes: 1e9, maxSeconds: 10 };

const fixtureUrl = (name) => pathToFileURL(join(FIXTURES, name)).href;
let browser;
let dir;
const out = (name) => join(dir, name);
// the reel's temporary folders in the temp folder, or in `temp`
const reelDirs = (temp = tmpdir()) => readdirSync(temp).filter((name) => name.startsWith("spiffa-reel-"));
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

before(async () => {
  browser = await launch();
  dir = mkdtempSync(join(tmpdir(), "reel-test-"));
});
after(async () => {
  await browser?.close();
  if (dir) rmSync(dir, { recursive: true, force: true });
});

// a reel at the counter page
async function counterReel(name, options = {}) {
  const reel = await openReel(browser, { name, ...SMALL, ...options });
  await reel.page.goto(fixtureUrl("counter.html"));
  return reel;
}

// every frame of a video or picture file, decoded to grey levels: [{data, info}]
async function framesOf(file) {
  const frames = mkdtempSync(join(dir, "frames-"));
  execFileSync(FFMPEG, ["-nostdin", "-hide_banner", "-loglevel", "error", "-i", file, join(frames, "f%05d.png")]);
  return Promise.all(readdirSync(frames).sort().map((name) => sharp(join(frames, name)).greyscale().raw().toBuffer({ resolveWithObject: true })));
}

// the number a counter frame carries in its 8 blocks, read in the middle of their 40 rows
function counterOf({ data, info }) {
  let n = 0;
  for (let bit = 0; bit < 8; bit++) {
    const x = Math.round(((bit + 0.5) * info.width) / 8);
    n = n * 2 + (data[20 * info.width + x] > 128 ? 1 : 0);
  }
  return n;
}
const countersOf = async (file) => (await framesOf(file)).map(counterOf);

// how far two frames differ in the box [x0, x1) × [y0, y1): the mean of their grey levels' differences
function difference(a, b, [x0, y0, x1, y1]) {
  let sum = 0;
  for (let y = y0; y < y1; y++) for (let x = x0; x < x1; x++) sum += Math.abs(a.data[y * a.info.width + x] - b.data[y * b.info.width + x]);
  return sum / ((x1 - x0) * (y1 - y0));
}

const probe = (file) => JSON.parse(execFileSync(FFPROBE, ["-v", "error", "-show_streams", "-show_format", "-of", "json", file]).toString());

test("one frame of clock per frame of film", async () => {
  const reel = await openReel(browser, { name: "t", size: { width: 320, height: 200 }, scale: 1 });
  await reel.page.goto(fixtureUrl("counter.html"));
  await reel.frames(3);
  const { seconds } = await reel.finish(out("t.mp4"), { maxBytes: 1e9, maxSeconds: 10 });
  const counts = await countersOf(out("t.mp4"));
  assert.equal(counts.length, 3);
  assert.deepEqual(
    counts.map((c) => c - counts[0]),
    [0, 1, 2],
  );
  assert.equal(seconds, 0.1);
});

test("a second of film moves the clock by a second, frame by frame", async () => {
  const reel = await counterReel("second");
  await reel.hold(1);
  const { seconds } = await reel.finish(out("second.mp4"), LOOSE);
  const counts = await countersOf(out("second.mp4"));
  assert.equal(seconds, 1);
  assert.equal(counts.length, 30);
  assert.deepEqual(
    counts.map((c) => c - counts[0]),
    [...Array(30).keys()],
  );
});

test("a WebGL canvas is filmed frame by frame too", async () => {
  const reel = await openReel(browser, { name: "gl", ...SMALL });
  await reel.page.goto(`${fixtureUrl("counter.html")}?gl`);
  await reel.frames(10);
  await reel.finish(out("gl.mp4"), LOOSE);
  const counts = await countersOf(out("gl.mp4"));
  assert.deepEqual(
    counts.map((c) => c - counts[0]),
    [...Array(10).keys()],
  );
});

test("the steps are cues in the film's time, and nothing of them is drawn", async () => {
  const reel = await counterReel("cues");
  reel.step();
  // one that no frame is taken of
  reel.step();
  await reel.frames(30);
  reel.step();
  await reel.frames(15);
  const cues = [
    { start: 0, end: 1 },
    { start: 1, end: 1.5 },
  ];
  assert.deepEqual(reel.cues, cues);
  const result = await reel.finish(out("cues.mp4"), LOOSE);
  assert.deepEqual(result.cues, cues);
  assert.equal(result.seconds, 1.5);
  const frames = await framesOf(out("cues.mp4"));
  // a player that goes to a step has its first frame at once
  const keys = execFileSync(FFPROBE, ["-v", "error", "-select_streams", "v", "-skip_frame", "nokey", "-show_entries", "frame=pts_time", "-of", "json", out("cues.mp4")]);
  assert.deepEqual(JSON.parse(keys).frames.map((frame) => Number(frame.pts_time)), [0, 1]);
  // below the counter's blocks the page is as it was, from the first step to the last
  assert.ok(difference(frames[0], frames[40], [0, 60, 320, 200]) < 1);
});

test("the agent's window comes and goes softly, at the bottom right or down the left side, and its lines are kept", async () => {
  const reel = await openReel(browser, { name: "pane", size: { width: 900, height: 500 }, scale: 1, agent: { name: "Claude Code", place: "lantern" } });
  await reel.page.goto(fixtureUrl("counter.html"));
  await reel.frames(1);
  reel.pane(["$ spiffa publish lighthouse --kind model lighthouse.glb", "Published lighthouse v1"]);
  await reel.frames(8);
  reel.pane(["$ spiffa threads lighthouse"]);
  await reel.frames(1);
  reel.pane(null);
  await reel.frames(8);
  reel.pane(["$ spiffa reply 1a2b3c4d"], "left");
  await reel.frames(8);
  const { lines } = await reel.finish(out("pane.mp4"), LOOSE);
  assert.deepEqual(lines, ["$ spiffa publish lighthouse --kind model lighthouse.glb", "Published lighthouse v1", "$ spiffa threads lighthouse", "$ spiffa reply 1a2b3c4d"]);
  const frames = await framesOf(out("pane.mp4"));
  const [plain, one, two, gone, other] = [0, 8, 9, 17, 25].map((i) => frames[i]);
  // the bottom right corner and the top left one, each free of the window when it is at the other place
  const right = [660, 380, 870, 470];
  const left = [30, 70, 240, 130];
  assert.ok(difference(plain, one, right) > 10, `the window is not drawn: ${difference(plain, one, right)}`);
  assert.ok(difference(one, two, right) > 1, "the appended line is not drawn");
  assert.ok(difference(plain, one, left) < 2, "the window reaches the page's left");
  assert.ok(difference(plain, gone, right) < 2, "the window stays after it is taken away");
  assert.ok(difference(plain, other, left) > 10 && difference(plain, other, right) < 2, "the window is not at the left");
  // it comes over some frames, each nearer to the whole window, and goes as it came
  const shown = [1, 3, 5, 8].map((i) => difference(plain, frames[i], right));
  for (let i = 1; i < shown.length; i++) assert.ok(shown[i] > shown[i - 1] + 1, shown.join());
  assert.ok(difference(plain, frames[12], right) > 2 && difference(plain, frames[12], right) < difference(plain, two, right) - 1, "it goes at once");
});

test("the agent's window is a light card over a light page", async () => {
  const shades = [];
  for (const light of [false, true]) {
    const reel = await openReel(browser, { name: "shade", size: { width: 900, height: 500 }, scale: 1, light });
    await reel.page.setContent(`<body style="background: #888">`);
    // given before the first frame, it is there from the start
    reel.pane(["$ spiffa threads"]);
    await reel.frames(1);
    await reel.finish(out("shade.mp4"), LOOSE);
    const { data, info } = (await framesOf(out("shade.mp4"))).at(-1);
    // the card's own ground, at its right end, where no text reaches
    shades.push(data[440 * info.width + 850]);
  }
  assert.ok(shades[0] < 40 && shades[1] > 245, shades.join());
});

test("the pointer moves in recorded frames, rings, then clicks where it points", async () => {
  const reel = await counterReel("pointer");
  await reel.moveTo({ x: 100, y: 120 }, 0.5);
  await reel.click({ x: 200, y: 150 });
  const clicks = await reel.page.evaluate(() => window.clicks);
  const { seconds } = await reel.finish(out("pointer.mp4"), LOOSE);
  assert.deepEqual(clicks, [[200, 150]]);
  // 15 frames to the first point, 18 to the second (0.6 s), 8 of the ring: 41 frames, in whole milliseconds
  assert.equal(seconds, 1.367);
  const frames = await framesOf(out("pointer.mp4"));
  const near = ([x, y]) => [x - 6, y - 4, x + 14, y + 16];
  // the pointer's tip sits on the point it has reached, and has left the point it came from
  assert.ok(difference(frames[14], frames[0], near([100, 120])) > 10, "no pointer at the first point");
  assert.ok(difference(frames[32], frames[14], near([200, 150])) > 10, "no pointer at the second point");
  // the ring grows around the point while the pointer stays
  const ring = [184, 134, 216, 166];
  assert.ok(difference(frames[36], frames[32], ring) > 1, "no ring");
});

test("a phone's clip: a finger's dot, a touch screen, the width asked for", async () => {
  const reel = await openReel(browser, { name: "touch", size: { width: 200, height: 301 }, scale: 1.5, width: 300, touch: true });
  await reel.page.setContent(`<meta name="viewport" content="width=device-width"><body style="background: #223">`);
  assert.ok(await reel.page.evaluate(() => matchMedia("(pointer: coarse)").matches));
  await reel.frames(1);
  await reel.moveTo({ x: 100, y: 200 }, 0.1);
  reel.pointer(false);
  await reel.frames(1);
  // it keeps its place while it is not drawn
  await reel.moveTo({ x: 110, y: 200 }, 0.1);
  await reel.click();
  await reel.frames(1);
  const { width, height } = await reel.finish(out("touch.mp4"), LOOSE);
  // the height, 451.5 px, made even
  assert.deepEqual([width, height], [300, 452]);
  const frames = await framesOf(out("touch.mp4"));
  assert.deepEqual([frames[0].info.width, frames[0].info.height], [300, 452]);
  // the dot is round about its point, where an arrow would hang below and right of it
  const around = [126, 276, 150, 300];
  assert.ok(difference(frames[0], frames[3], around) > 10, "no dot around the point");
  assert.ok(difference(frames[0], frames[4], around) < 2, "the dot stays after it is taken away");
  assert.ok(difference(frames[0], frames[5], around) > 10, "the dot did not start again near where it was");
  assert.ok(difference(frames[0], frames.at(-1), around) < 2, "the finger is not lifted after its tap");
});

test("scroll() scrolls the page and a box in it, in recorded frames", async () => {
  const reel = await openReel(browser, { name: "scroll", ...SMALL });
  await reel.page.setContent(`<style>html { scroll-behavior: smooth }</style><div id="box" style="width: 100px; overflow-x: auto"><p style="width: 900px">wide</p></div><p style="height: 900px">tall</p>`);
  await reel.scroll({ top: 300 }, { seconds: 0.2 });
  await reel.scroll({ left: 250 }, { box: reel.page.locator("#box"), seconds: 0.1 });
  assert.deepEqual(await reel.page.evaluate(() => [scrollY, document.querySelector("#box").scrollLeft]), [300, 250]);
  assert.equal(reel.seconds, 0.3);
  await reel.finish(out("scroll.mp4"), LOOSE);
});

test("type() types at its pace, in recorded frames", async () => {
  const reel = await openReel(browser, { name: "type", ...SMALL });
  await reel.page.setContent("<input style='font-size: 20px'>");
  await reel.type(reel.page.locator("input"), "taller", 40);
  assert.equal(await reel.page.locator("input").inputValue(), "taller");
  const { seconds } = await reel.finish(out("type.mp4"), LOOSE);
  // 6 characters at 40 a second are 0.15 s: 5 frames of 30 a second, the last character in the last of them
  assert.equal(seconds, 0.167);
});

test("until() takes no frames", async () => {
  const reel = await counterReel("until");
  await reel.frames(2);
  let polls = 0;
  await reel.until(() => ++polls >= 3);
  await reel.frames(1);
  const { seconds } = await reel.finish(out("until.mp4"), LOOSE);
  const counts = await countersOf(out("until.mp4"));
  assert.equal(polls, 3);
  assert.equal(seconds, 0.1);
  assert.equal(counts.length, 3);
  assert.equal(counts[1] - counts[0], 1);
  // the clock went on while the reel waited: 2 × 50 ms, then the frame's own
  assert.equal(counts[2] - counts[1], 4);
});

test("until() waits through a click that leads to another page", async () => {
  const reel = await counterReel("goes");
  // what Playwright says of a question whose page went to another address while it was asked
  let polls = 0;
  await reel.until(async () => {
    if (++polls < 3) throw new Error("page.evaluate: Execution context was destroyed, most likely because of a navigation");
    return true;
  });
  assert.equal(polls, 3);
  // any other failure of the question is told
  await assert.rejects(reel.until(() => reel.page.evaluate(() => nothing.there)), /nothing is not defined/);
  await reel.frames(1);
  await reel.finish(out("goes.mp4"), LOOSE);
});

test("until() gives up at its timeout, naming the reel", async () => {
  const reel = await counterReel("waits");
  await assert.rejects(
    reel.until(() => false, { timeout: 300 }),
    /waits: .*0\.3 s/,
  );
  await reel.frames(1);
  await reel.finish(out("waits.mp4"), LOOSE);
});

test("until() moves the page's wall clock up to the real time, never back", async () => {
  const reel = await openReel(browser, { name: "wall", ...SMALL });
  await reel.page.setContent("<p>wall</p>");
  await reel.frames(3);
  const pageNow = () => reel.page.evaluate(() => Date.now());
  // behind: the held clock stood still while the real time went on
  await sleep(1500);
  const behind = await pageNow();
  await reel.catchUp();
  const caughtUp = await pageNow();
  assert.ok(caughtUp > behind + 1000 && caughtUp >= Date.now() - 1000, `behind ${behind}, then ${caughtUp}, the real time ${Date.now()}`);
  // ahead: 200 polls run the clock 50 ms each, faster than the real time; its time at the last poll is kept
  let polls = 0;
  let last;
  await reel.until(async () => {
    last = await pageNow();
    return ++polls >= 200;
  });
  const after = await pageNow();
  assert.ok(after >= last, `the page's Date went back from ${last} to ${after}`);
  assert.ok(after >= Date.now() - 1000, `the page's Date ${after} is behind the real time ${Date.now()}`);
  // ahead by far, whatever the polls' pace: the clock run 10 s on at once
  await reel.page.clock.runFor(10_000);
  const ahead = await pageNow();
  await reel.until(() => true);
  assert.ok((await pageNow()) >= ahead, "the page's Date went back to the real time");
  await reel.frames(1);
  await reel.finish(out("wall.mp4"), LOOSE);
});

test("the budget raises the CRF, then gives up", async () => {
  const noise = out("noise.mkv");
  execFileSync(FFMPEG, [
    "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
    "-f", "lavfi", "-i", "nullsrc=s=320x240:r=30:d=2,geq=lum='random(1)*255':cb=128:cr=128",
    "-c:v", "libx264", "-preset", "ultrafast", "-qp", "0", "-pix_fmt", "yuv444p", noise,
  ]);
  const loose = await encode(noise, out("noise-a.mp4"), 1e9);
  assert.equal(loose.crf, 22);
  assert.equal(loose.bytes, statSync(out("noise-a.mp4")).size);
  // a byte under what CRF 22 makes
  const tight = await encode(noise, out("noise-b.mp4"), loose.bytes - 1);
  assert.ok(tight.crf > 22 && tight.bytes < loose.bytes, JSON.stringify(tight));
  assert.equal(tight.bytes, statSync(out("noise-b.mp4")).size);
  // either it fits at a higher CRF or it says it does not fit; an assertion about the fit is never taken for the latter
  let fit;
  try {
    fit = await encode(noise, out("noise-c.mp4"), 40_000);
  } catch (e) {
    assert.match(e.message, /over 40000 bytes at CRF 30/);
  }
  if (fit) assert.ok(fit.crf > 22 && fit.bytes <= 40_000, JSON.stringify(fit));
  await assert.rejects(encode(noise, out("noise-d.mp4"), 1000), /^Error: noise-d: over 1000 bytes at CRF 30: shorten the clip$/);
  assert.ok(!existsSync(out("noise-d.mp4")), "the clip over its budget is left behind");
});

test("a failed finish leaves no temp folder", async () => {
  const before = reelDirs();
  const reel = await counterReel("fail");
  await reel.frames(2);
  const made = reelDirs().filter((name) => !before.includes(name));
  assert.equal(made.length, 1);
  await assert.rejects(reel.finish(out("fail.mp4"), { maxBytes: 1e9, maxSeconds: 0 }), /^Error: fail: 0\.067 s, over 0$/);
  assert.deepEqual(reelDirs(), before);
  assert.ok(!existsSync(out("fail.mp4")) && !existsSync(out("fail.webp")), "a clip of the failed finish is left behind");
});

// A film run of its own, in a temp folder of its own: a module with a browser from launch(), then `body`, given
// FILMS to open a reel named stops, film two frames and list the temp folder. → {temp, args, env} for a spawn
function filmRun(body) {
  const temp = mkdtempSync(join(dir, "run-"));
  const script = [
    `import { readdirSync } from "node:fs";`,
    `import { launch } from ${JSON.stringify(new URL("../../page/tests/harness.mjs", import.meta.url).href)};`,
    `import { openReel } from ${JSON.stringify(new URL("reel.mjs", import.meta.url).href)};`,
    `const browser = await launch();`,
    ...body,
  ].join("\n");
  return { temp, args: ["--input-type=module", "-e", script], env: { ...process.env, TMPDIR: temp } };
}
const FILMS = [
  `const reel = await openReel(browser, { name: "stops", size: { width: 320, height: 200 }, scale: 1 });`,
  `await reel.frames(2);`,
  `console.log(readdirSync(process.env.TMPDIR).join(","));`,
];
// a run's spawnSync options: it is killed at 30 s, so a run that never ends fails its test rather than hanging it
const RUN = { encoding: "utf8", timeout: 30_000, killSignal: "SIGKILL" };

// the processes left whose command line names a reel folder in `temp` (the reel's ffmpeg names its intermediate), after
// up to 3 s for a killed one to go
async function reelProcesses(temp) {
  const left = () =>
    execFileSync("ps", ["-ww", "-eo", "pid=,args="], { encoding: "utf8" })
      .split("\n")
      .filter((line) => line.includes(join(temp, "spiffa-reel-")));
  for (let i = 0; i < 30 && left().length; i++) await sleep(100);
  return left();
}

// what a run that stopped before finish() must leave: nothing of the reel's, and a sign that it made something
async function assertNothingLeft(run, temp) {
  assert.equal(run.signal, null, `the run did not end by itself: ${run.stderr}`);
  assert.match(run.stdout, /spiffa-reel-stops-/, `the run made no temp folder: ${run.stderr}`);
  assert.deepEqual(reelDirs(temp), [], "a temp folder is left");
  assert.deepEqual(await reelProcesses(temp), [], "an ffmpeg is left");
}

test("a run that stops before finish() leaves no temp folder and no ffmpeg", async () => {
  const { temp, args, env } = filmRun([...FILMS, `throw new Error("the film stops");`]);
  const run = spawnSync(process.execPath, args, { ...RUN, env });
  await assertNothingLeft(run, temp);
  assert.match(run.stderr, /the film stops/);
});

test("a run that catches its error before finish() ends and leaves nothing behind", async () => {
  // the usual main().catch(), with the browser closed in a finally
  const { temp, args, env } = filmRun([
    `async function main() {`,
    `  try {`,
    ...FILMS,
    `    throw new Error("the film stops");`,
    `  } finally {`,
    `    await browser.close();`,
    `  }`,
    `}`,
    `main().catch((e) => { console.error(e.message); process.exitCode = 1; });`,
  ]);
  const run = spawnSync(process.execPath, args, { ...RUN, env });
  await assertNothingLeft(run, temp);
  assert.match(run.stderr, /the film stops/);
  assert.equal(run.status, 1);
});

test("a run sent SIGTERM while it films ends and leaves nothing behind", async () => {
  // Playwright takes SIGTERM: it closes the browser and leaves the process to end, here through main().catch()
  const { temp, args, env } = filmRun([
    `async function main() {`,
    ...FILMS,
    `  for (;;) await reel.frames(1);`,
    `}`,
    `main().catch((e) => { console.error(e.message); process.exitCode = 1; });`,
  ]);
  const child = spawn(process.execPath, args, { env, stdio: ["ignore", "pipe", "pipe"] });
  const run = { stdout: "", stderr: "" };
  child.stderr.on("data", (chunk) => (run.stderr += chunk));
  const listed = new Promise((resolve) => child.stdout.on("data", (chunk) => (run.stdout += chunk).includes("spiffa-reel-stops-") && resolve()));
  const ended = new Promise((resolve) => child.on("exit", (code, signal) => resolve(Object.assign(run, { status: code, signal }))));
  const timer = setTimeout(() => child.kill("SIGKILL"), 30_000);
  try {
    await Promise.race([listed, ended]);
    child.kill("SIGTERM");
    await ended;
  } finally {
    clearTimeout(timer);
  }
  await assertNothingLeft(run, temp);
  assert.equal(run.status, 1, run.stderr);
});

test("finish() after the browser has closed still writes the clip", () => {
  // in a run of its own, where nothing but the reel's ffmpeg keeps the process going once the browser is gone
  const { temp, args, env } = filmRun([
    ...FILMS,
    `await browser.close();`,
    `const { seconds } = await reel.finish(${JSON.stringify(out("closed.mp4"))}, { maxBytes: 1e9, maxSeconds: 10 });`,
    `console.log("seconds", seconds);`,
  ]);
  const run = spawnSync(process.execPath, args, { ...RUN, env });
  assert.equal(run.status, 0, run.stderr);
  assert.match(run.stdout, /^seconds 0\.067$/m);
  assert.ok(existsSync(out("closed.mp4")) && existsSync(out("closed.webp")), "no clip");
  assert.deepEqual(reelDirs(temp), []);
});

test("web-ready output", async () => {
  const reel = await counterReel("web");
  await reel.frames(15);
  const result = await reel.finish(out("web.mp4"), LOOSE);
  const { streams, format } = probe(out("web.mp4"));
  assert.equal(streams.length, 1, "only a video stream");
  assert.equal(streams[0].codec_type, "video");
  assert.equal(streams[0].codec_name, "h264");
  assert.equal(streams[0].pix_fmt, "yuv420p");
  assert.deepEqual(
    [streams[0].color_space, streams[0].color_transfer, streams[0].color_primaries, streams[0].color_range],
    ["bt709", "bt709", "bt709", "tv"],
  );
  assert.equal(streams[0].width, 320);
  assert.equal(streams[0].height, 200);
  assert.equal(format.size, String(result.bytes));
  assert.equal(result.bytes, statSync(out("web.mp4")).size);
  assert.equal(result.crf, 22);
  // +faststart: the index before the media, in the first 64 KB
  const head = Buffer.alloc(65536);
  const fd = openSync(out("web.mp4"), "r");
  const read = readSync(fd, head, 0, head.length, 0);
  closeSync(fd);
  const moov = head.subarray(0, read).indexOf("moov");
  const mdat = head.subarray(0, read).indexOf("mdat");
  assert.ok(moov >= 0 && (mdat < 0 || moov < mdat), `moov at ${moov}, mdat at ${mdat}`);
  // the poster: the last frame, at the clip's size
  const meta = await sharp(out("web.webp")).metadata();
  assert.equal(meta.format, "webp");
  assert.deepEqual([meta.width, meta.height], [320, 200]);
  const [poster] = await framesOf(out("web.webp"));
  const counts = await countersOf(out("web.mp4"));
  assert.equal(counterOf(poster), counts.at(-1));
});

test("a poster at a time is the frame shown then", async () => {
  const reel = await counterReel("poster");
  await reel.frames(15);
  await reel.finish(out("poster.mp4"), { ...LOOSE, poster: 0.2 });
  const [poster] = await framesOf(out("poster.webp"));
  const counts = await countersOf(out("poster.mp4"));
  assert.equal(counterOf(poster), counts[6]);
});

test("a poster at a frame's start is that frame, though the time times fps falls a hair short of it", async () => {
  // 1.16 × 25 is 28.999999999999996 in floating point: frame 29 starts at 1.16 s
  const reel = await openReel(browser, { name: "poster-float", fps: 25, ...SMALL });
  await reel.page.goto(`${fixtureUrl("counter.html")}?fps=25`);
  await reel.frames(32);
  await reel.finish(out("poster-float.mp4"), { ...LOOSE, poster: 1.16 });
  const [poster] = await framesOf(out("poster-float.webp"));
  const counts = await countersOf(out("poster-float.mp4"));
  assert.equal(counterOf(poster), counts[29]);
});

test("colours come through the encode as the page drew them", async () => {
  // at an HD size, where a browser may take an untagged clip's colours for BT.709
  const reel = await openReel(browser, { name: "colours", size: { width: 1280, height: 720 }, scale: 1 });
  const swatches = ["#ff6b4a", "#26326e", "#c9c2ff", "#e6e3ff"];
  await reel.page.setContent(
    `<body style="margin:0;display:grid;grid-template-columns:repeat(4,1fr);height:100vh">${swatches.map((c) => `<div style="background:${c}"></div>`).join("")}</body>`,
  );
  await reel.frames(3);
  await reel.finish(out("colours.mp4"), LOOSE);
  // the clip as a browser plays it and the poster as it shows it, from an origin of their own (a file:// page's canvas
  // could not be read), each read at the swatches' middles
  const page = await browser.newPage();
  try {
    await page.route("http://reel.test/**", (route) => {
      const name = new URL(route.request().url()).pathname.slice(1);
      return name ? route.fulfill({ path: out(name) }) : route.fulfill({ contentType: "text/html", body: "<!doctype html>" });
    });
    await page.goto("http://reel.test/");
    const read = (tag) =>
      page.evaluate(async (tag) => {
        const el = document.createElement(tag);
        if (tag === "video") {
          el.muted = true;
          el.src = "colours.mp4";
          await new Promise((resolve, reject) => ((el.onloadeddata = resolve), (el.onerror = () => reject(new Error("the clip does not play")))));
        } else {
          el.src = "colours.webp";
          await el.decode();
        }
        const canvas = Object.assign(document.createElement("canvas"), { width: 1280, height: 720 });
        const ctx = canvas.getContext("2d", { willReadFrequently: true });
        ctx.drawImage(el, 0, 0);
        return [0, 1, 2, 3].map((i) => [...ctx.getImageData(160 + i * 320, 360, 1, 1).data.slice(0, 3)]);
      }, tag);
    const rgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
    for (const tag of ["video", "img"]) {
      const seen = await read(tag);
      swatches.forEach((hex, i) => {
        const off = Math.max(...rgb(hex).map((v, c) => Math.abs(v - seen[i][c])));
        assert.ok(off <= 3, `${tag}: ${hex} came out as rgb(${seen[i]}), ${off} off`);
      });
    }
  } finally {
    await page.close();
  }
});
