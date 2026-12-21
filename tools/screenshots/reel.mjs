// The reel: a clip filmed from a browser page frame by frame, for the website's demo clips (film.mjs). The page's clock
// is held (Playwright's clock, installed and paused), and each frame of film moves it by exactly one frame, 1/fps s,
// before a screenshot is taken. So the page's animations, its 3D drawing and its timers play at the film's pace however
// slowly the frames are taken, and no frame repeats or is dropped. The PNGs are piped to ffmpeg, never written to disk,
// into a lossless intermediate in a temporary folder. finish() then encodes it to H.264 for the web, at CRF 22 and
// higher until the clip fits its byte budget, and takes a WebP poster from it.
//
// The reel draws into the page what a visitor needs to follow a muted clip: a pointer that moves in recorded frames and
// rings where it clicks, and an agent's window, a card in the review page's own style, that comes and goes softly. They
// sit in one closed shadow root above the page and take no clicks, so the page's own code and locators never meet them.
// What is told is not drawn: step() marks where each step of the clip starts, its cues, and the website has their words
// beside the clip. The window's lines are kept as lines, for who cannot see it.
//
// A maintainer's tool for Linux or WSL, with the browser of the smoke tests (page/tests/harness.mjs) and ffmpeg with
// libx264 and libwebp on the PATH, or SPIFFA_FFMPEG.
//
//   const reel = await openReel(browser, { name: "hero" });
//   await reel.page.goto(url);
//   reel.step();
//   await reel.moveTo(reel.page.getByRole("button", { name: "Pin" }));
//   await reel.click();
//   await reel.until(() => reel.page.getByText("v2").isVisible());
//   await reel.hold(1.5);
//   const { bytes, seconds, crf, cues, lines } = await reel.finish("hero.mp4", { maxBytes: 3e6, maxSeconds: 25 });
import { execFile, spawn } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const FFMPEG = process.env.SPIFFA_FFMPEG || "ffmpeg";
// the web encode's first CRF, its step, and the last it tries
const CRF = { first: 22, step: 2, last: 30 };
// how long a click's ring plays, in frames
const RING = 8;
// how long the agent's window takes to come or go, in frames
const FADE = 7;
// the mark an agent has in the review page (Thread.jsx's FaceRobot)
const ROBOT = fileURLToPath(new URL("../../page/node_modules/@gravity-ui/icons/svgs/face-robot.svg", import.meta.url));
// the page's global through which the reel draws its overlays
const KEY = "__reel";

// The clips' colours: BT.709, as browsers take an HD clip's to be, converted so from the screenshots' RGB and tagged
// so on the frames, from which ffmpeg's encoder takes its tags. Converted with BT.601 and left untagged, ffmpeg's
// default, the page's colours would shift in the browser (#ff6b4a would play as #ff7848).
const BT709 = "setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv";

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// runs ffmpeg with args, quietly; a failure says what ffmpeg printed
function ffmpeg(args) {
  return new Promise((resolve, reject) => {
    execFile(FFMPEG, ["-nostdin", "-hide_banner", "-loglevel", "error", "-y", ...args], { maxBuffer: 16 << 20 }, (error, _stdout, stderr) =>
      error ? reject(new Error(`ffmpeg ${args.join(" ")}: ${error.message}\n${stderr}`)) : resolve(),
    );
  });
}

// Encodes the video `input`, BT.709 as the reel's intermediate is, into the MP4 `out` for the web: H.264 in yuv420p,
// tagged BT.709, its index at the front (+faststart), no sound. It starts at CRF 22 and raises the CRF by 2 while the
// file is over maxBytes; over it at CRF 30, it removes the file and throws. With `starts`, seconds of the clip, each of
// these frames is drawn by itself, a keyframe, so a player that goes there shows it at once. → {crf, bytes}
export async function encode(input, out, maxBytes, starts = []) {
  // a hair early: the first frame at or after a time is the one
  const keys = starts.length ? ["-force_key_frames", starts.map((t) => Math.max(0, t - 0.005).toFixed(3)).join()] : [];
  try {
    for (let crf = CRF.first; crf <= CRF.last; crf += CRF.step) {
      await ffmpeg(["-i", input, "-vf", `format=yuv420p,${BT709}`, "-c:v", "libx264", "-preset", "slow", "-crf", String(crf), ...keys,
        "-movflags", "+faststart", "-an", out]);
      const bytes = statSync(out).size;
      if (bytes <= maxBytes) return { crf, bytes };
    }
  } catch (e) {
    rmSync(out, { force: true });
    throw e;
  }
  rmSync(out, { force: true });
  throw new Error(`${basename(out).replace(/\.mp4$/, "")}: over ${maxBytes} bytes at CRF ${CRF.last}: shorten the clip`);
}

// The overlays, run in the page: they install window[key](state), which draws state into one closed shadow root made
// on its first call, then draw `state` when one is given. It is the context's init script, so each document has them
// from its start, and every frame runs it with the frame's state, which also covers a document that began before the
// script was added (the first about:blank, setContent's). state is {pane, agent, pointer, ring, light}: the agent's
// window, {lines, at, shown} (at "right" or "left", shown from 0 to 1) or null, whose window it is ({name, place, mark},
// the mark an SVG), the pointer's {x, y} in CSS px, with `touch` for a finger's dot in place of the arrow, or null, the
// ring's progress from 0 to 1 or null, and `light` over a light page.
function overlays({ key, state }) {
  if (window[key]) return state && window[key](state);
  const ARROW = "M3 2 L3 19.5 L7.6 15.4 L10.6 22 L13.6 20.7 L10.7 14.2 L17 14.2 Z";
  const STYLE = `
    :host { all: initial; position: fixed; inset: 0; z-index: 2147483647; pointer-events: none; display: block; }
    [hidden] { display: none !important; }
    /* the review page's card and its greys (HeroUI's surface, foreground, muted and accent, their oklch in sRGB) */
    .all { --surface: #18181b; --fg: #fcfcfc; --muted: #9f9fa9; --mark: #61acfa; --mark-soft: rgba(4, 133, 247, 0.15);
      --shadow: inset 0 0 1px 0 rgba(255, 255, 255, 0.3), 0 14px 28px rgba(0, 0, 0, 0.5); }
    .all.light { --surface: #fff; --fg: #18181b; --muted: #66666f; --mark: #0a5fb0;
      --shadow: 0 2px 8px rgba(0, 0, 0, 0.06), 0 -6px 12px rgba(0, 0, 0, 0.03), 0 14px 28px rgba(0, 0, 0, 0.08); }
    .pane { position: fixed; bottom: 24px; right: 24px; width: 640px; max-height: calc(100% - 180px); box-sizing: border-box;
      display: flex; flex-direction: column; gap: 12px; padding: 16px; border-radius: 24px; overflow: hidden;
      background: var(--surface); color: var(--fg); box-shadow: var(--shadow); }
    /* over the page's own side panel, so what the work is about stays in view */
    .pane.left { right: auto; left: 12px; bottom: auto; top: 68px; width: 296px; max-height: calc(100% - 92px); }
    .who { flex: none; display: flex; align-items: center; gap: 10px;
      font: 500 14px/18px "Inter Variable", Inter, ui-sans-serif, system-ui, sans-serif; }
    .mark { width: 32px; height: 32px; border-radius: 16px; display: flex; align-items: center; justify-content: center;
      background: var(--mark-soft); color: var(--mark); }
    .place { display: block; font-size: 12px; font-weight: 400; line-height: 16px; color: var(--muted); }
    .lines { flex: 1 1 auto; min-height: 0; overflow: hidden; display: flex; flex-direction: column; justify-content: flex-end;
      font: 13px/20px "Geist Mono Variable", "Geist Mono", ui-monospace, SFMono-Regular, Menlo, monospace;
      color: var(--muted); white-space: pre-wrap; overflow-wrap: anywhere; }
    .lines .command { color: var(--fg); }
    .lines .command:not(:first-child) { margin-top: 8px; }
    .pointer { position: fixed; left: 0; top: 0; width: 24px; height: 24px; filter: drop-shadow(0 1px 2px rgba(0, 0, 0, 0.5)); }
    .finger { position: fixed; left: 0; top: 0; width: 36px; height: 36px; box-sizing: border-box; border-radius: 50%;
      background: rgba(255, 255, 255, 0.35); border: 2px solid rgba(255, 255, 255, 0.9); box-shadow: 0 1px 6px rgba(0, 0, 0, 0.5); }
    .light .finger { background: rgba(21, 24, 46, 0.25); border-color: rgba(21, 24, 46, 0.8); }
    .ring { position: fixed; left: 0; top: 0; border-radius: 50%; border: 3px solid #0485f7; box-sizing: border-box; }
    @media (max-width: 640px) {
      /* low enough to leave the work in view: its first lines scroll out, as in a terminal */
      .pane, .pane.left { left: 8px; right: 8px; top: auto; bottom: 8px; width: auto; max-height: 236px; gap: 8px; padding: 12px 14px; }
      .mark { width: 24px; height: 24px; border-radius: 12px; }
      .who { gap: 8px; }
      .place { display: inline; margin-left: 6px; }
      .lines { font-size: 12px; line-height: 17px; }
    }`;
  let els;
  let drawn = {};
  function build() {
    const host = document.createElement("reel-overlay");
    host.setAttribute("aria-hidden", "true");
    const root = host.attachShadow({ mode: "closed" });
    root.innerHTML = `<style>${STYLE}</style><div class="all">
      <div class="pane" hidden><div class="who"><span class="mark"></span><span class="name"></span></div><div class="lines"></div></div>
      <div class="ring" hidden></div>
      <div class="finger" hidden></div>
      <div class="pointer" hidden><svg width="24" height="24" viewBox="0 0 24 24">
        <path d="${ARROW}" fill="#fff" stroke="#111" stroke-width="1.4" stroke-linejoin="round"/></svg></div></div>`;
    const el = (selector) => root.querySelector(selector);
    els = { host, all: el(".all"), pane: el(".pane"), mark: el(".mark"), name: el(".name"), lines: el(".lines"), ring: el(".ring"), finger: el(".finger"), pointer: el(".pointer") };
    drawn = {};
  }
  Object.defineProperty(window, key, {
    value: async (state) => {
      if (!els) build();
      if (!els.host.isConnected) document.documentElement.append(els.host);
      els.all.classList.toggle("light", Boolean(state.light));
      // the window's own time is the film's: its opacity is set frame by frame
      els.pane.hidden = state.pane == null;
      els.pane.style.opacity = String(state.pane?.shown ?? 0);
      els.pane.style.transform = `translateY(${8 * (1 - (state.pane?.shown ?? 0))}px)`;
      const pane = JSON.stringify(state.pane && [state.pane.lines, state.pane.at]);
      const text = drawn.pane !== pane && state.pane != null;
      if (text) {
        els.mark.innerHTML = state.agent.mark;
        const place = Object.assign(document.createElement("span"), { className: "place", textContent: state.agent.place });
        els.name.replaceChildren(state.agent.name, place);
        els.pane.classList.toggle("left", state.pane.at === "left");
        els.lines.replaceChildren(
          ...state.pane.lines.map((line) => {
            const div = document.createElement("div");
            div.textContent = line;
            if (line.startsWith("$ ")) div.className = "command";
            return div;
          }),
        );
      }
      const { pointer, ring } = state;
      els.pointer.hidden = pointer == null || pointer.touch;
      els.finger.hidden = !pointer?.touch;
      if (pointer) {
        els.pointer.style.transform = `translate(${pointer.x - 3}px, ${pointer.y - 2}px)`;
        els.finger.style.transform = `translate(${pointer.x - 18}px, ${pointer.y - 18}px)`;
      }
      els.ring.hidden = pointer == null || ring == null;
      if (pointer && ring != null) {
        const r = 6 + 22 * ring;
        Object.assign(els.ring.style, {
          width: `${2 * r}px`,
          height: `${2 * r}px`,
          opacity: String(0.95 * (1 - ring)),
          transform: `translate(${pointer.x - r}px, ${pointer.y - r}px)`,
        });
      }
      drawn = { pane };
      // new text is drawn in the page's own fonts, never in a fallback while they load
      if (text) {
        els.host.getBoundingClientRect();
        await document.fonts.ready;
      }
    },
  });
  return state && window[key](state);
}

const ease = (p) => (p < 0.5 ? 4 * p * p * p : 1 - (-2 * p + 2) ** 3 / 2);

// Opens a reel named `name` in a new context of `browser`: a page of size CSS px at deviceScaleFactor `scale`, its
// clock held, its motion reduced (prefers-reduced-motion), the overlays in each of its documents, and ffmpeg taking
// its frames at fps. The clip comes out `width` px wide (by default size's) and the frames are scaled to that, so a
// `scale` of width over size's draws the page's text at the clip's own pixels, and a greater one softens its edges.
// With `light` the agent's window and the finger are those of a light page, whose theme is the caller's to set. `agent`
// is whose window it is, {name, place}.
// With `touch` the page is on a phone (a touch screen, and the viewport the page asks for there) and the pointer is a
// finger's dot.
//
// The Reel:
//   page                       the page to film
//   frames(n), hold(seconds)   n frames of film, or seconds of them; each moves the page's clock by 1/fps s
//   step()                     the next step of the clip starts with the next frame, which is a keyframe of the clip
//   pane(lines | null, at)     lines appended to the agent's window, which comes with the next frames at the bottom
//                              "right" (by default), or at the "left" over the page's side panel, and is there from the
//                              start when it is given before the first frame; null empties it, and it goes
//   type(locator, text, cps)   types text into locator at cps characters a second, in frames
//   moveTo(target, seconds)    the pointer to a Locator's middle or to {x, y}, eased over seconds of frames; the
//                              page's mouse follows it
//   click(target)              moveTo(target) unless the pointer is there, the ring's 8 frames, then a click there; a
//                              finger's dot then goes until it moves again
//   pointer(shown)             the pointer drawn, or not, from the next frame on; it keeps its place, and moving it draws
//                              it again
//   scroll({left, top}, {box, seconds})
//                              the page, or the scrolling element `box` (a Locator or a handle), scrolled there, eased
//                              over seconds of frames
//   until(predicate, {timeout}) off camera: runs the clock in 50 ms steps until predicate() holds, taking no frame;
//                              then catchUp()
//   catchUp()                  sets the page's wall clock to the real time when it is behind it (never back): a film
//                              takes longer than it lasts, and what a server makes now would be in the page's future
//   seconds                    the film's length so far
//   cues, lines                the steps' [{start, end}] in seconds of film, and every line given to pane()
//   finish(out, {maxBytes, maxSeconds, poster})
//                              ends the film, closes the context, and writes out (an MP4) and the poster beside it
//                              (out with .webp): the last frame, or the one at `poster` seconds. It throws when the
//                              film is over maxSeconds, or over maxBytes at CRF 30; the temporary folder is removed
//                              in every case, and nothing is written to out when it throws.
//                              → {bytes, seconds, width, height, crf, cues, lines}
export async function openReel(browser, { name, fps = 30, size = { width: 1440, height: 900 }, scale = 2, width = size.width, touch = false, light = false, agent = { name: "Agent", place: "" } }) {
  // the clip's size in pixels, even as its 4:2:0 asks
  const even = (n) => 2 * Math.round(n / 2);
  const film = { width: even(width), height: even((width * size.height) / size.width) };
  const context = await browser.newContext({ viewport: size, deviceScaleFactor: scale, reducedMotion: "reduce", ...(touch && { hasTouch: true, isMobile: true }) });
  let tmp;
  let proc;
  const cleanup = () => {
    proc?.kill("SIGKILL");
    if (tmp) rmSync(tmp, { recursive: true, force: true });
  };
  let page;
  try {
    page = await context.newPage();
    // Installed a minute back and paused now: an installed clock runs with the real time until it is paused.
    const now = Date.now();
    await page.clock.install({ time: now - 60_000 });
    await page.clock.pauseAt(now);
    await context.addInitScript(overlays, { key: KEY });
    tmp = mkdtempSync(join(tmpdir(), `spiffa-reel-${name}-`));
    // A run that stops before finish() leaves no ffmpeg and no temporary folder behind: they go when the process exits.
    // While the reel films, ffmpeg and its pipes do not keep the process going (they are unreferenced, and finish()
    // references them again), so a run that catches its error, or that Playwright closes on SIGTERM, still exits.
    process.on("exit", cleanup);
    const mkv = join(tmp, `${name}.mkv`);
    proc = spawn(
      FFMPEG,
      ["-hide_banner", "-loglevel", "error", "-y", "-f", "image2pipe", "-framerate", String(fps), "-c:v", "png", "-i", "-",
        "-vf", `scale=${film.width}:${film.height}:flags=lanczos:out_color_matrix=bt709:out_range=tv,${BT709}`,
        "-c:v", "libx264", "-preset", "ultrafast", "-qp", "0", "-pix_fmt", "yuv444p", mkv],
      { stdio: ["pipe", "ignore", "pipe"] },
    );
    for (const handle of [proc, proc.stdin, proc.stderr]) handle.unref();
    return reel({ name, fps, size, film, touch, light, agent, context, page, proc, tmp, mkv, cleanup });
  } catch (e) {
    process.off("exit", cleanup);
    cleanup();
    await context.close().catch(() => {});
    throw e;
  }
}

function reel({ name, fps, size, film, touch, light, agent, context, page, proc, tmp, mkv, cleanup }) {
  let stderr = "";
  proc.stderr.on("data", (chunk) => (stderr = (stderr + chunk).slice(-8000)));
  let failure;
  proc.stdin.on("error", (e) => (failure ??= e));
  const exited = new Promise((resolve) => {
    proc.on("error", (error) => resolve({ error }));
    proc.on("close", (code, signal) => resolve({ code, signal }));
  });
  exited.then(({ error, code, signal }) => (failure ??= error ?? new Error(`ffmpeg exited (${code ?? signal})`)));

  // the film's frames so far, and its time at a count of frames, in whole milliseconds
  let count = 0;
  const at = (n) => Math.round((n * 1000) / fps) / 1000;
  const state = { agent: { ...agent, mark: readFileSync(ROBOT, "utf8") }, pane: null, pointer: null, ring: null, light };
  // whether the agent's window is there to stay, or on its way out
  let paneStays = false;
  // where the pointer is, drawn or not
  let spot = null;
  let cues = [];
  let open = null;
  const lines = [];

  // the steps so far: those that ended, and the one that is open, when it has a frame
  const cuesSoFar = () => [...cues, ...(open != null && at(count) > open ? [{ start: open, end: at(count) }] : [])];
  const write = (png) =>
    new Promise((resolve, reject) => {
      if (failure) return reject(failure);
      proc.stdin.write(png, (e) => (e ? reject(e) : resolve()));
    });

  async function frame() {
    if (state.pane) {
      state.pane.shown = Math.min(1, Math.max(0, state.pane.shown + (paneStays ? 1 : -1) / FADE));
      if (!paneStays && state.pane.shown === 0) state.pane = null;
    }
    // the clock's whole milliseconds up to the next frame, so it keeps to the film's time over any number of frames
    await page.clock.runFor(Math.round(((count + 1) * 1000) / fps) - Math.round((count * 1000) / fps));
    await page.evaluate(overlays, { key: KEY, state });
    const png = await page.screenshot({ type: "png" });
    try {
      await write(png);
    } catch (e) {
      throw new Error(`${name}: ffmpeg took no more frames (${e.message}): ${stderr.trim()}`);
    }
    count++;
  }

  async function frames(n) {
    for (let i = 0; i < n; i++) await frame();
  }

  async function pointOf(target) {
    if (typeof target?.boundingBox !== "function") return { x: target.x, y: target.y };
    await target.scrollIntoViewIfNeeded();
    const box = await target.boundingBox();
    if (!box) throw new Error(`${name}: ${target} is not on the page`);
    return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  }

  // seconds of film in which fn is told, before each frame, how far it is: 0 to 1, eased
  async function eased(seconds, fn) {
    const steps = Math.max(1, Math.round(seconds * fps));
    for (let i = 1; i <= steps; i++) {
      await fn(ease(i / steps));
      await frame();
    }
  }

  async function moveTo(target, seconds = 0.6) {
    const to = await pointOf(target);
    const from = spot ?? { x: size.width / 2, y: size.height / 2 };
    await eased(seconds, (p) => {
      spot = { x: from.x + (to.x - from.x) * p, y: from.y + (to.y - from.y) * p };
      state.pointer = { ...spot, touch };
      return page.mouse.move(spot.x, spot.y);
    });
  }

  // only ever forward: until()'s polls run the clock faster than the real time, and a Date that went back would break the
  // page's "ago" times and anything it measures with Date
  async function catchUp() {
    const shown = await page.evaluate(() => Date.now());
    const now = Date.now();
    if (now > shown) await page.clock.setSystemTime(now);
  }

  return {
    page,
    get seconds() {
      return at(count);
    },
    get cues() {
      return cuesSoFar();
    },
    lines,
    frames,
    hold: (seconds) => frames(Math.round(seconds * fps)),
    step() {
      cues = cuesSoFar();
      open = at(count);
    },
    pane(given, at = "right") {
      if (given == null) {
        paneStays = false;
        return;
      }
      const added = given.map(String);
      lines.push(...added);
      const before = paneStays ? state.pane : null;
      state.pane = { lines: [...(before?.lines ?? []), ...added], at: before?.at ?? at, shown: before?.shown ?? (count ? 0 : 1) };
      paneStays = true;
    },
    async type(locator, text, cps = 40) {
      await locator.focus();
      // frames owed for the characters typed so far; the last character is always shown
      let owed = 0;
      for (const ch of text) {
        await page.keyboard.type(ch);
        owed += fps / cps;
        const n = Math.floor(owed);
        await frames(n);
        owed -= n;
      }
      await frames(Math.ceil(owed - 1e-9));
    },
    moveTo,
    async click(target) {
      if (target !== undefined) {
        const to = await pointOf(target);
        if (!state.pointer || Math.hypot(spot.x - to.x, spot.y - to.y) > 0.5) await moveTo(to);
      }
      if (!state.pointer) throw new Error(`${name}: click() with no target and no pointer on the page`);
      for (let i = 0; i < RING; i++) {
        state.ring = i / RING;
        await frame();
      }
      state.ring = null;
      await page.mouse.click(spot.x, spot.y);
      // a finger is lifted again
      if (touch) state.pointer = null;
    },
    pointer(shown) {
      state.pointer = shown && spot ? { ...spot, touch } : null;
    },
    async scroll(to, { box, seconds = 0.5 } = {}) {
      const el = box ? ((await box.elementHandle?.()) ?? box) : await page.evaluateHandle(() => document.scrollingElement);
      const from = await el.evaluate((e) => ({ left: e.scrollLeft, top: e.scrollTop }));
      const end = { ...from, ...to };
      await eased(seconds, (p) =>
        el.evaluate((e, [left, top]) => e.scrollTo({ left, top, behavior: "instant" }), ["left", "top"].map((side) => from[side] + (end[side] - from[side]) * p)),
      );
    },
    async until(predicate, { timeout = 60_000 } = {}) {
      const end = Date.now() + timeout;
      // a page that goes to another address meanwhile has no answer yet
      const going = (e) => {
        if (!/Execution context was destroyed|because of a navigation/.test(e.message)) throw e;
      };
      while (!(await (async () => predicate())().catch(going))) {
        if (Date.now() > end) throw new Error(`${name}: what until() waited for did not come in ${timeout / 1000} s`);
        await page.clock.runFor(50).catch(going);
        await sleep(20);
      }
      await catchUp();
    },
    catchUp,
    async finish(out, { maxBytes, maxSeconds, poster = "end" }) {
      try {
        const told = cuesSoFar();
        // ffmpeg keeps the process going again, so it finishes the intermediate also when the browser is gone
        for (const handle of [proc, proc.stdin, proc.stderr]) handle.ref();
        proc.stdin.end();
        await context.close().catch(() => {});
        const { error, code, signal } = await exited;
        if (error || code !== 0) throw new Error(`${name}: ffmpeg could not take the frames (${error?.message ?? code ?? signal}): ${stderr.trim()}`);
        if (!count) throw new Error(`${name}: no frames`);
        const seconds = at(count);
        if (seconds > maxSeconds) throw new Error(`${name}: ${seconds} s, over ${maxSeconds}`);
        const mp4 = join(tmp, `${name}.mp4`);
        const { crf, bytes } = await encode(mkv, mp4, maxBytes, told.map((cue) => cue.start));
        // the poster's frame, sought half a frame before it, so the first frame ffmpeg keeps is that one; given to
        // libwebp as RGB, which it turns into WebP's own BT.601. A hair is added to the time times fps, which can fall
        // short of a whole frame in floating point (4.1 × 30 is 122.99999999999999).
        const k = poster === "end" ? count - 1 : Math.min(count - 1, Math.max(0, Math.floor(poster * fps + 1e-6)));
        const webp = join(tmp, `${name}.webp`);
        await ffmpeg(["-ss", String(Math.max(0, (k - 0.5) / fps)), "-i", mkv, "-frames:v", "1",
          "-vf", "scale=in_color_matrix=bt709:in_range=tv,format=bgra", "-c:v", "libwebp", "-quality", "80", webp]);
        mkdirSync(dirname(out), { recursive: true });
        copyFileSync(mp4, out);
        copyFileSync(webp, `${out.replace(/\.mp4$/, "")}.webp`);
        return { bytes, seconds, ...film, crf, cues: told, lines: [...lines] };
      } finally {
        process.off("exit", cleanup);
        cleanup();
      }
    },
  };
}
