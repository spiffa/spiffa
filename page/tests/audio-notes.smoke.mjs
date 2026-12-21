// Notes on sounds (ui-spec.md section 34, Notes and Conversation for sound threads) in headless Chromium against a
// server of its own, on sound-01 (v1 noise.wav, v2 noise-shift.wav: the same noise 1 s later) and room-01 (the room
// fixture):
//   - Pin mode and a drag on the waveform from 1.0 to 2.5 s: the composer "New note on 00:01.000–00:02.500" and its
//     server draft (a span) before any typing; Send makes a thread on the file role audio, shaded on the waveform, and
//     its draft is gone;
//   - a drag on the spectrogram: low and high within 5 % of the dragged rows' yToHz (an area);
//   - Screenshot: a picture at least 1400 px wide, a pin on its spectrogram carrying {time, hz};
//   - a reload with an unsent composer opens it again; a Send whose answer is lost, then Try again, makes one thread;
//     no draft is left;
//   - Conversation shows the audio-shot picture and Play 1.5 s, which plays for 1.5 ± 0.2 s;
//   - a note at 2–3 s on v1 shows on v2 at 3–4 s with the moved ring;
//   - on room-01, a note made on the a/near cell and sent after the today/near cell is clicked goes on fileRole mix:a
//     with name near.wav, the address naming the file as `file`;
//   - screenshots at 1440 and 390 (the composer in the right column, then in the bottom Drawer); the console stays
//     clean.
//   flock ~/.cache/spiffa-test/locks/audio-notes.smoke.lock node page/tests/audio-notes.smoke.mjs   (in the checkout)
// Screenshots go to page/tests/out/ (audio-notes-*.png).
import { copyFileSync, mkdirSync } from "node:fs";
import { basename, join } from "node:path";
import { scaleOf, yToHz } from "../src/audio/scale.js";
import { draftSaved, dragFrom, launch, mediaFixtures, notOk, ok, run, seedMedia, shot, sleep, startServer } from "./harness.mjs";

const PORTS = { port: 8018, tunnelPort: 8019, metrics: 8020 };
const SOUND = "sound-01";
const ROOM = "room-01";
// noise.wav's length, noise-shift.wav's (1 s later) and their sample rate (derive/testfixtures/media-fixtures.mjs)
const SECONDS = 4;
const SHIFTED = 5;
const SCALE = scaleOf(48000);
const UNANSWERED = "Its Send got no answer: send it again as it is, or cancel it.";

let server;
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
    await sleep(200);
  }
}

async function newPage(of = context) {
  const p = await of.newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && !(m.text().includes("Failed to load resource") && p.aborted) && problems.push(m.text()));
  return p;
}

const owner = (...args) => server.owner(...args);
const threadsOf = (slug, on) => owner("GET", `/api/assets/${slug}/-/threads${on ? `?on=${on}` : ""}`);
const noteDrafts = async (slug) =>
  (await owner("GET", `/api/drafts?asset=${encodeURIComponent(slug)}`)).filter((d) => /^new:.+\/\d+:(pin|span|area|screenshot):[0-9a-f-]+$/.test(d.key));

// ---- the page

const view = (p) => p.locator("[data-audio-view]");
const composer = (p) => p.getByRole("region", { name: /^New note / });
const pinToggle = (p) => p.getByRole("button", { name: "Pin", exact: true });

// `path` on the page's Review tab (the page keeps the tab last shown), once the waveform has drawn
async function review(p, path) {
  await p.goto(server.base + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
  const box = p.locator("[data-waveform]");
  await box.waitFor({ timeout: 60_000 });
  await p.waitForFunction(
    (el) => [...(el.querySelector("div")?.shadowRoot?.querySelectorAll("canvas") ?? [])].some((c) => c.width > 0),
    await box.elementHandle(),
  );
  await sleep(300);
}

// where the view draws the whole sound, fitted, in page pixels: {left, width, wave: [top, bottom], spec: [top, height]}
async function geometry(p, waveHeight = 96) {
  const [wave, spec] = await Promise.all([p.locator("[data-waveform]").boundingBox(), p.locator("[data-spectrogram]").boundingBox()]);
  return {
    left: wave.x,
    width: wave.width,
    wave: [wave.y + wave.height - waveHeight, wave.y + wave.height],
    spec: [spec.y, spec.height],
  };
}
const xAt = (g, t) => g.left + (t / SECONDS) * g.width;

// Pin mode on, unless it is
async function pinOn(p) {
  if ((await pinToggle(p).getAttribute("aria-pressed")) !== "true") await pinToggle(p).click();
}

// writes `text` into the composer and sends it; answers the thread it made, once the composer has closed
async function send(p, slug, text) {
  await composer(p).getByRole("textbox").fill(text);
  await composer(p).getByRole("button", { name: "Send" }).click();
  await composer(p).waitFor({ state: "detached", timeout: 10_000 });
  let made;
  await until(async () => Boolean((made = (await threadsOf(slug)).find((t) => t.comments[0].body === text))), 10_000, `no thread "${text}"`);
  return made;
}

// ---- sound-01

async function rangeNote() {
  await review(page, `/a/${SOUND}/v/1`);
  await pinOn(page);
  const g = await geometry(page);
  const y = (g.wave[0] + g.wave[1]) / 2;
  await dragFrom(page, { x: xAt(g, 1), y }, { x: xAt(g, 2.5), y });
  await composer(page).getByText("New note on 00:01.000–00:02.500").waitFor({ timeout: 5000 });
  let drafts;
  await until(async () => (drafts = await noteDrafts(SOUND)).length === 1 && /:span:/.test(drafts[0].key), 5000, "no span draft before typing");
  const t = await send(page, SOUND, "A click in this range");
  if (t.fileRole !== "audio" || t.anchor.start !== 1 || t.anchor.end !== 2.5 || t.anchor.low !== undefined)
    throw new Error(`the range note: ${t.fileRole} ${JSON.stringify(t.anchor)}`);
  await view(page).locator(`[data-note-region="${t.id}"]`).waitFor({ timeout: 5000 });
  if ((await noteDrafts(SOUND)).length) throw new Error("the range note's draft is left after Send");
  ok(
    'a drag on the waveform from 1.0 to 2.5 s: the composer "New note on 00:01.000–00:02.500" and its span draft; Send makes a note on audio 1–2.5 s, shaded on the waveform, and removes its draft',
  );
  return t;
}

async function bandNote() {
  await pinOn(page);
  const g = await geometry(page);
  const [top, height] = g.spec;
  const rows = [40, 150];
  await dragFrom(page, { x: xAt(g, 0.5), y: top + rows[0] }, { x: xAt(g, 1.5), y: top + rows[1] });
  await composer(page).waitFor({ timeout: 5000 });
  let draft;
  await until(async () => Boolean(([draft] = await noteDrafts(SOUND)).length), 5000, "no draft of the band");
  const { low, high } = draft.anchor;
  const [wantLow, wantHigh] = [yToHz(rows[1], height, SCALE), yToHz(rows[0], height, SCALE)];
  if (!draft.key.includes(":area:") || Math.abs(low - wantLow) > wantLow * 0.05 || Math.abs(high - wantHigh) > wantHigh * 0.05) {
    throw new Error(`the band's draft ${draft.key}: ${low}–${high} Hz, want ${wantLow.toFixed(1)}–${wantHigh.toFixed(1)}`);
  }
  const title = await composer(page).getByRole("heading").first().innerText();
  const t = await send(page, SOUND, "A whistle in this band");
  await view(page).locator(`[data-note-band="${t.id}"]`).waitFor({ timeout: 5000 });
  if ((await noteDrafts(SOUND)).length) throw new Error("the band note's draft is left after Send");
  ok(
    `a drag on the spectrogram: ${low}–${high} Hz, within 5 % of the rows' ${wantLow.toFixed(1)}–${wantHigh.toFixed(1)} Hz ("${title}"); Send removes its draft`,
  );
}

async function screenshotNote() {
  await page.getByRole("button", { name: "Screenshot" }).click();
  const dialog = page.getByRole("dialog");
  const picture = dialog.getByRole("img", { name: "The screenshot" });
  await picture.waitFor({ timeout: 15_000 });
  await until(() => picture.evaluate((img) => img.complete && img.naturalWidth > 0), 15_000, "the screenshot did not load");
  const [width, height] = await picture.evaluate((img) => [img.naturalWidth, img.naturalHeight]);
  if (width < 1400) throw new Error(`the screenshot is ${width} px wide`);
  await dialog.getByRole("radio", { name: "Pin" }).click();
  const b = await picture.boundingBox();
  // three quarters down the picture is on the spectrogram (the waveform above it is a third of the spectrogram's rows)
  await page.mouse.click(b.x + b.width / 2, b.y + b.height * 0.75);
  await dialog.getByRole("textbox").first().fill("Here");
  await sleep(500);
  await dialog.getByRole("button", { name: "Send" }).click();
  await dialog.waitFor({ state: "detached", timeout: 15_000 });
  let t;
  await until(async () => Boolean((t = (await threadsOf(SOUND)).find((x) => x.anchor.screenshot))), 10_000, "no Screenshot thread");
  const [{ pin }] = t.comments[0].data.pins;
  if (!(Math.abs(pin.time - SECONDS / 2) < 0.05) || !(pin.hz > 20 && pin.hz < 20000)) throw new Error(`the Screenshot's pin: ${JSON.stringify(pin)}`);
  if ((await noteDrafts(SOUND)).length) throw new Error("the Screenshot's draft is left after Send");
  ok(`Screenshot: ${width} × ${height} px, a pin on its spectrogram at {time: ${pin.time}, hz: ${pin.hz}}; Send removes its draft`);
}

async function reloadAndRetry() {
  await pinOn(page);
  const g = await geometry(page);
  await page.mouse.click(xAt(g, 3), (g.wave[0] + g.wave[1]) / 2);
  await composer(page).getByText("New note at 00:03.000").waitFor({ timeout: 5000 });
  const saved = draftSaved(page, (d) => d.body === "A thump");
  await composer(page).getByRole("textbox").fill("A thump");
  await saved;
  await page.reload();
  await composer(page).waitFor({ timeout: 15_000 });
  if ((await composer(page).getByRole("textbox").inputValue()) !== "A thump") throw new Error("the restored composer lost its text");
  const THREADS = (url) => url.pathname === `/api/assets/${SOUND}/-/threads`;
  page.aborted = true;
  let sends = 0;
  await page.route(THREADS, async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    await route.fetch();
    sends++;
    return route.abort("failed");
  });
  const unanswered = draftSaved(page, (d) => d.data?.unanswered === true);
  await composer(page).getByRole("button", { name: "Send" }).click();
  await page.getByText("Couldn't send the note").waitFor({ timeout: 10_000 });
  await composer(page).getByText(UNANSWERED).waitFor({ timeout: 5000 });
  if (!(await unanswered).ok()) throw new Error("the page's save of the unanswered mark failed");
  await page.unroute(THREADS);
  page.aborted = false;
  await page.getByRole("button", { name: "Try again" }).click();
  await composer(page).waitFor({ state: "detached", timeout: 10_000 });
  const sent = (await threadsOf(SOUND)).filter((t) => t.comments[0].body === "A thump");
  if (sends !== 1 || sent.length !== 1 || sent[0].fileRole !== "audio" || sent[0].anchor.start !== 3)
    throw new Error(`a lost answer, then Try again: ${sends} sends, ${JSON.stringify(sent)}`);
  if ((await noteDrafts(SOUND)).length) throw new Error("a draft is left after Try again");
  ok("a reload with an unsent composer opens it again; a Send whose answer is lost, then Try again, makes one thread at 3 s, and no draft is left");
}

async function conversation(t) {
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const article = page.locator(`article[data-thread="${t.id}"]`);
  await article.waitFor();
  const picture = article.getByRole("img", { name: "The note's sound" });
  await until(() => picture.evaluate((img) => img.complete && img.naturalWidth > 0).catch(() => false), 60_000, "the audio-shot did not load");
  const play = article.getByRole("button", { name: "Play 1.5 s" });
  await play.waitFor();
  const clip = article.locator("[data-clip-preview] audio");
  if ((await clip.getAttribute("preload")) !== "none") throw new Error("the clip's audio is not preload none");
  // what it played, by the clip's own clock from its first frame played to its pause, and by the wall clock
  await clip.evaluate((a) => {
    window.__clip = {};
    a.addEventListener("playing", () => Object.assign(window.__clip, { wall: performance.now(), from: a.currentTime }), { once: true });
    a.addEventListener("pause", () => Object.assign(window.__clip, { paused: performance.now(), to: a.currentTime }), { once: true });
  });
  await play.click();
  await page.waitForFunction(() => window.__clip.paused, null, { timeout: 10_000 });
  const { wall, paused, from, to } = await page.evaluate(() => window.__clip);
  const seconds = to - from;
  if (!(Math.abs(seconds - 1.5) <= 0.2) || Math.abs(from - 1) > 0.05) throw new Error(`Play 1.5 s played ${from.toFixed(3)}–${to.toFixed(3)} s`);
  await shot(page, "audio-notes-conversation-1440-dark");
  ok(`Conversation: the audio-shot picture and Play 1.5 s, which played ${from.toFixed(3)}–${to.toFixed(3)} s (${seconds.toFixed(3)} s; ${((paused - wall) / 1000).toFixed(3)} s by the wall clock)`);
}

async function moved() {
  const t = await owner("POST", `/api/assets/${SOUND}/-/threads`, {
    version: 1,
    fileRole: "audio",
    anchor: { kind: "audio", start: 2, end: 3 },
    body: "The hiss starts",
  });
  await seedMedia(server, SOUND, "audio", [["audio", join(mediaFixtures(), "noise-shift.wav")]]);
  let placed;
  await until(
    async () => (placed = (await threadsOf(SOUND, 2)).find((x) => x.id === t.id))?.placement === "moved",
    120_000,
    `the note on v2 is ${placed?.placement}`,
  );
  if (placed.placedAnchor.start !== 3 || placed.placedAnchor.end !== 4) throw new Error(`moved to ${JSON.stringify(placed.placedAnchor)}`);
  await review(page, `/a/${SOUND}/v/2`);
  const region = view(page).locator(`[data-note-region="${t.id}"]`);
  await region.waitFor({ timeout: 10_000 });
  const g = await geometry(page);
  const r = await region.boundingBox();
  const [from, to] = [((r.x - g.left) / g.width) * SHIFTED, ((r.x + r.width - g.left) / g.width) * SHIFTED];
  if (Math.abs(from - 3) > 0.02 || Math.abs(to - 4) > 0.02) throw new Error(`the moved note shades ${from.toFixed(3)}–${to.toFixed(3)} s`);
  const pins = view(page).locator("[data-pin][data-moved]");
  if ((await pins.count()) < 1) throw new Error("no pin shows the moved ring on v2");
  ok(`a note at 2–3 s on v1 shows on v2 at ${from.toFixed(3)}–${to.toFixed(3)} s with the moved ring`);
}

async function screenshots() {
  await review(page, `/a/${SOUND}/v/1`);
  await pinOn(page);
  const g = await geometry(page);
  const y = (g.wave[0] + g.wave[1]) / 2;
  await dragFrom(page, { x: xAt(g, 0.25), y }, { x: xAt(g, 0.75), y });
  await composer(page).waitFor();
  await shot(page, "audio-notes-composer-1440-dark");
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(800);
  await shot(page, "audio-notes-composer-390-dark");
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
  await page.setViewportSize({ width: 1440, height: 900 });
  await sleep(300);
  ok("screenshots of the composer at 1440 (right column) and 390 (bottom Drawer)");
}

// ---- room-01

async function roomNote() {
  const fx = join(mediaFixtures(), "room");
  const args = ["publish", ROOM, "--kind", "audio", "--name", ROOM, "--as", "claude-code"];
  for (const [i, [role, path]] of [
    ["mix:today", join(fx, "today", "near.wav")],
    ["mix:today", join(fx, "today", "far.wav")],
    ["mix:a", join(fx, "a", "near.wav")],
    ["mix:a", join(fx, "a", "far.wav")],
    ["situation:near", join(fx, "ref-near.wav")],
  ].entries()) {
    const dir = join(server.files, ROOM, String(i));
    mkdirSync(dir, { recursive: true });
    copyFileSync(path, join(dir, basename(path)));
    args.push("--file", `${role}=${join(dir, basename(path))}`);
  }
  run(server.bin, args, { cwd: server.home, env: server.env });
  let files;
  await until(
    async () => ({ files } = await owner("GET", `/api/assets/${ROOM}/-/versions/1`)).files.every((f) => f.media?.peaks?.state === "done"),
    120_000,
    "the room's peaks",
  );
  const aNear = files.find((f) => f.role === "mix:a" && f.name === "near.wav");
  await review(page, `/a/${ROOM}/v/1`);
  await page.locator(`[data-room-cell="${aNear.id}"]`).click();
  await page.locator(`[data-room-cell="${aNear.id}"][data-playing]`).waitFor();
  await sleep(500);
  await pinOn(page);
  const g = await geometry(page);
  const y = (g.wave[0] + g.wave[1]) / 2;
  await dragFrom(page, { x: g.left + g.width * 0.2, y }, { x: g.left + g.width * 0.4, y });
  await composer(page).waitFor({ timeout: 5000 });
  const address = new URL(page.url()).searchParams;
  // the today/near cell, a file of the same name in the version, is shown before Send: the note stays on mix:a
  const todayNear = files.find((f) => f.role === "mix:today" && f.name === "near.wav");
  await page.locator(`[data-room-cell="${todayNear.id}"]`).click();
  await page.locator(`[data-room-cell="${todayNear.id}"][data-playing]`).waitFor();
  const t = await send(page, ROOM, "The near mic of mix a");
  if (t.fileRole !== "mix:a" || t.anchor.name !== "near.wav" || address.get("file") !== "mix:a:near.wav") {
    throw new Error(`the cell's note: fileRole ${t.fileRole}, ${JSON.stringify(t.anchor)}, the address ${page.url()}`);
  }
  // the note shows on its own cell only
  await sleep(500);
  if (await view(page).locator(`[data-note-region="${t.id}"]`).count()) throw new Error("the a/near note shows on the today/near cell");
  await page.locator(`[data-room-cell="${aNear.id}"]`).click();
  await page.locator(`[data-room-cell="${aNear.id}"][data-playing]`).waitFor();
  await view(page).locator(`[data-note-region="${t.id}"]`).waitFor({ timeout: 5000 });
  ok(
    `a note on the a/near cell, sent once the today/near cell shows, has fileRole mix:a and name near.wav, the address's file=${address.get("file")}, and shows on that cell only`,
  );
}

let failed = false;
try {
  server = await startServer("audio-notes", PORTS);
  browser = await launch();
  context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
  });
  page = await newPage();
  await seedMedia(server, SOUND, "audio", [["audio", join(mediaFixtures(), "noise.wav")]]);
  const range = await rangeNote();
  await bandNote();
  await screenshotNote();
  await reloadAndRetry();
  await conversation(range);
  await moved();
  await screenshots();
  await roomNote();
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
