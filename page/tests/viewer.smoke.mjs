// The 3D viewer (ui-spec.md section 18) in headless Chromium, drawing WebGL2 on SwiftShader, against a seeded server of
// its own: a figure (v1 parts-v1.glb with box.glb as lod:far, v2 parts-v2.glb reviewed in the fake profile's recorded
// build), a version whose model is corrupt.glb, a model without UVs, and the fake profile (tests/profiles/fake) and
// factory-min registered and recorded by the owner with spiffa profile record; the fake profile's folder registered
// twice with no build (one whose build fails, one whose build sleeps a minute first); then, on the same home restarted
// with the gltf lane off and light copies from 1 KiB, models whose stats and copies wait, seen locally and on a paired device
// paired remotely, until it is restarted with every lane.
//   node page/tests/viewer.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/viewer.smoke.lock node page/tests/viewer.smoke.mjs
// Each feature of the viewer has one named case function below and one call line, in the order of the calls at the end:
// the cases that draw on the server as it started run before statsCases, which restarts it.
// Screenshots go to page/tests/out/.
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import {
  addProfile,
  BLANK,
  buildProfile,
  SPIFFA,
  fakeTunnel,
  fixtures,
  glb,
  launch,
  launchWebGPU,
  notOk,
  ok,
  pairDevice,
  pngInfo,
  run,
  seedModel,
  sharp,
  shot,
  sleep,
  startServer,
  unglb,
} from "./harness.mjs";

// this test's ports, never the real 7531 and 7532, and cloudflared's metrics, which this test fakes
const PORT = 7766;
const TUNNEL_PORT = 7767;
const METRICS = 7768;
const BASE = `http://127.0.0.1:${PORT}`;

// ---- What the cases share

let server;
let metrics;
let browser;
let context;
let page;
// the console's errors, from every page the cases open; while the server restarts, and for a moment after, its pages'
// failed connections to it are not problems
const problems = [];
let restarting = false;
let restartedAt = 0;
const lostServer = (text) => (restarting || Date.now() - restartedAt < 3000) && /ERR_CONNECTION_REFUSED|WebSocket connection to .* failed/.test(text);
// while a case drops requests on purpose, as a dropped tunnel does, their failed loads are not problems
let dropping = false;
const dropped = (text) => dropping && /net::ERR_INTERNET_DISCONNECTED/.test(text);
// the seeded versions' files by role ({hash, name}), and the fake profile's and factory-min's recorded builds as the
// viewer's `profile`
const files = {};
let FAKE;
let FACTORY_MIN;
// the CLI as the owner, with the test server's environment
const owner = (...args) => run(server.bin, args, { cwd: server.home, env: server.env });

async function newPage(options = {}) {
  const p = await (options.context ?? context).newPage();
  p.on("pageerror", (e) => problems.push(e.message));
  p.on("console", (m) => m.type() === "error" && !lostServer(m.text()) && !dropped(m.text()) && problems.push(m.text()));
  return p;
}

// a version's files by role, as the owner reads them locally
const filesOf = async (slug, n) => {
  const { files: list } = await server.owner("GET", `/api/assets/${slug}/-/versions/${n}`);
  return Object.fromEntries(list.map((f) => [f.role, f]));
};

// the viewer's canvas box, the toolbar, and the words under the canvas
const viewerBox = (p) => p.getByRole("application", { name: /^3D view/ });
const toolbar = (p) => p.getByRole("toolbar", { name: "3D viewer" });
const orthoButton = (p) => toolbar(p).getByRole("button", { name: "Ortho" });
// a select's trigger is named by its value, then the select
const viewSelect = (p) => toolbar(p).getByRole("button", { name: /View$/ });
const query = (p) => Object.fromEntries(new URL(p.url()).searchParams);

// goes to a page address (on the local listener, or another `base`) and opens the Review tab (sessionStorage keeps it
// once chosen)
async function review(p, path, base = BASE) {
  await p.goto(base + path);
  const tab = p.getByRole("tab", { name: /^Review/ });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
}

// the view as spiffaViewer captures it, a PNG of width × height
async function capture(p, width = 480, height = 360) {
  const url = await p.evaluate((size) => window.spiffaViewer.capture(size), { width, height });
  if (!url.startsWith("data:image/png;base64,")) throw new Error(`capture() answered ${url.slice(0, 40)}`);
  return Buffer.from(url.slice(url.indexOf(",") + 1), "base64");
}

// waits for everything asked of the viewer to be in and drawn, checks that its canvas box on screen is not blank, and
// answers a capture of the view, which pictures compare (a screenshot has the page's sticky header over it once the
// page scrolls)
async function drawn(p, what = p.url()) {
  await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
  await p.evaluate(() => window.spiffaViewer.ready());
  const { spread } = await pngInfo(await viewerBox(p).screenshot());
  if (!(spread > BLANK)) throw new Error(`${what}: the viewer is blank (grey levels spread ${spread.toFixed(2)})`);
  return capture(p);
}

// the share of two pictures' pixels that differ by more than 8 in some channel (1 for pictures of different sizes)
async function differing(a, b) {
  const [x, y] = await Promise.all([a, b].map((png) => sharp(png).ensureAlpha().raw().toBuffer()));
  if (x.length !== y.length) return 1;
  let n = 0;
  for (let i = 0; i < x.length; i += 4) {
    if (Math.max(Math.abs(x[i] - y[i]), Math.abs(x[i + 1] - y[i + 1]), Math.abs(x[i + 2] - y[i + 2]), Math.abs(x[i + 3] - y[i + 3])) > 8) n++;
  }
  return n / (x.length / 4);
}

// the View select's choice
async function chooseView(p, name) {
  await viewSelect(p).click();
  await p.getByRole("option", { name, exact: true }).click();
}

// the address's cam, which the viewer writes once the camera has come to rest (it eases after a drag)
async function restingCam(p) {
  await p.waitForFunction(() => new URLSearchParams(location.search).has("cam"), null, { timeout: 10_000 });
  return query(p).cam;
}

// a drag across the viewer's middle, which turns the camera
async function drag(p, dx, dy) {
  const b = await viewerBox(p).boundingBox();
  await p.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
  await p.mouse.down();
  await p.mouse.move(b.x + b.width / 2 + dx, b.y + b.height / 2 + dy, { steps: 10 });
  await p.mouse.up();
}

// ---- The viewer: its camera, override views, ortho, the address, load states and spiffaViewer

async function reviewTab() {
  await review(page, "/a/figure/v/1");
  await drawn(page);
  const layout = await page.evaluate(() => {
    const box = (el) => el.getBoundingClientRect();
    const viewer = document.querySelector('[role="application"]');
    const side = document.querySelector('aside[aria-label="Details"]');
    const bar = document.querySelector('[role="toolbar"]');
    // the toolbar's selects in its order: Profile, View, LOD
    const selects = [...bar.querySelectorAll('[data-slot="select-trigger"]')];
    const select = selects[1];
    const ortho = [...bar.querySelectorAll("button")].find((b) => b.textContent.trim() === "Ortho");
    return {
      barBottom: box(bar).bottom,
      viewerTop: box(viewer).top,
      viewerLeft: box(viewer).left,
      sideLeft: box(side).left,
      sideWidth: box(side).width,
      sideTop: box(side).top,
      viewerRight: box(viewer).right,
      panel: { left: box(viewer.closest('[role="tabpanel"]')).left, right: box(viewer.closest('[role="tabpanel"]')).right },
      radius: getComputedStyle(viewer).borderTopLeftRadius,
      selects: selects.map((el) => el.textContent.trim()),
      ortho: ortho && { pressed: ortho.getAttribute("aria-pressed"), left: box(ortho).left, after: box(ortho).left > box(select).left },
    };
  });
  if (
    layout.barBottom > layout.viewerTop ||
    Math.abs(layout.viewerLeft - layout.panel.left) > 1 ||
    Math.abs(layout.sideWidth - 360) > 1 ||
    Math.abs(layout.sideLeft + layout.sideWidth - layout.panel.right) > 1 ||
    !(layout.sideLeft > layout.viewerRight) ||
    Math.abs(layout.sideTop - layout.viewerTop) > 1 ||
    layout.radius !== "24px" ||
    layout.selects.slice(0, 2).join() !== "Three.js,Material" ||
    layout.ortho?.pressed !== "false" ||
    !layout.ortho.after
  ) {
    throw new Error(`the viewer's layout: ${JSON.stringify(layout)}`);
  }
  // the canvas's height leaves room for the toolbar's rows as they are measured: with the page scrolled to the tabs, its
  // foot is in view whether the toolbar takes 2 rows (1440 px, beside the side panel) or 3 (1024 px)
  const feet = [];
  for (const [width, height] of [
    [1440, 900],
    [1024, 768],
  ]) {
    await page.setViewportSize({ width, height });
    await page.waitForFunction(() => document.querySelector('[role="application"]').getBoundingClientRect().height > 0);
    await sleep(300);
    const at = await footAtTabs(page);
    feet.push(`${at.rows} rows at ${width} px, foot ${at.window - at.foot} px above the window's`);
    if (Math.abs(at.tabsTop - at.sticky) > 1 || at.foot > at.window + 0.5 || at.foot < at.window - 24) throw new Error(`the canvas's foot at ${width} × ${height}: ${JSON.stringify(at)}`);
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  ok(
    `the Review tab draws the figure; the toolbar above the canvas with Profile (Three.js), View (Material) then Ortho (off); the canvas box and a 360 px right column beside it span the column, the box rounded; scrolled to the tabs, the canvas's foot is in view (${feet.join("; ")})`,
  );
}

// the page scrolled so the tabs' top is under the sticky header: where the canvas box's foot is then, the window's height,
// and the toolbar's rows (by its controls' tops)
async function footAtTabs(p) {
  return p.evaluate(() => {
    // --spiffa-sticky-h is a calc(): an element that high measures it
    const probe = document.body.appendChild(Object.assign(document.createElement("div"), { style: "height: var(--spiffa-sticky-h)" }));
    const sticky = probe.offsetHeight;
    probe.remove();
    const tabs = document.querySelector('[role="tablist"]');
    scrollTo({ top: scrollY + tabs.getBoundingClientRect().top - sticky, behavior: "instant" });
    // a row starts where a control's top is more than 20 px below the one before
    const tops = [...document.querySelector('[role="toolbar"]').querySelectorAll("button")].map((el) => el.getBoundingClientRect().top).sort((a, b) => a - b);
    const rows = tops.filter((top, i) => i === 0 || top - tops[i - 1] > 20).length;
    return { sticky, tabsTop: tabs.getBoundingClientRect().top, foot: document.querySelector('[role="application"]').getBoundingClientRect().bottom, window: innerHeight, rows };
  });
}

async function overrideView() {
  await review(page, "/a/figure/v/1");
  const material = await drawn(page);
  await review(page, "/a/figure/v/1?o=normals");
  const normals = await drawn(page);
  const share = await differing(material, normals);
  if (!(share > 0.01)) throw new Error(`?o=normals changed ${(share * 100).toFixed(2)} % of the pixels`);
  if ((await viewSelect(page).innerText()).trim() !== "Normals") throw new Error(`the View select reads ${await viewSelect(page).innerText()}`);
  await chooseView(page, "Clay");
  const clay = await drawn(page);
  if (query(page).o !== "clay" || !((await differing(normals, clay)) > 0.01)) throw new Error(`View Clay: ${page.url()}`);
  await chooseView(page, "Material");
  const back = await drawn(page);
  const left = await differing(material, back);
  if ("o" in query(page) || left > 0.001) throw new Error(`View Material: ${page.url()}, ${(left * 100).toFixed(2)} % of the pixels differ from the first picture`);
  ok(`?o=normals draws normals (${(share * 100).toFixed(1)} % of the pixels changed); the View select sets o=clay, and Material drops it and draws the material again`);
}

async function ortho() {
  await review(page, "/a/figure/v/1");
  const perspective = await drawn(page);
  await orthoButton(page).click();
  const orthographic = await drawn(page);
  const share = await differing(perspective, orthographic);
  if (query(page).ortho !== "1" || (await orthoButton(page).getAttribute("aria-pressed")) !== "true" || !(share > 0.001)) {
    throw new Error(`Ortho: ${page.url()}, ${(share * 100).toFixed(2)} % of the pixels changed`);
  }
  await viewerBox(page).focus();
  await page.keyboard.press("o");
  await drawn(page);
  if ("ortho" in query(page) || (await orthoButton(page).getAttribute("aria-pressed")) !== "false") throw new Error(`key O did not turn ortho off: ${page.url()}`);
  await page.keyboard.press("o");
  const again = await drawn(page);
  if (query(page).ortho !== "1" || (await differing(orthographic, again)) > 0.001) throw new Error(`key O did not turn ortho on again: ${page.url()}`);
  ok(`Ortho, the button and key O, sets and drops ortho=1 and draws orthographic (${(share * 100).toFixed(1)} % of the pixels changed)`);
}

async function reload() {
  await review(page, "/a/figure/v/1?role=lod:far");
  await drawn(page);
  await chooseView(page, "Normals");
  await orthoButton(page).click();
  await drag(page, 140, 50);
  const cam = await restingCam(page);
  const before = query(page);
  const picture = await drawn(page);
  if (before.role !== "lod:far" || before.o !== "normals" || before.ortho !== "1" || !/^(-?\d+\.\d{3},){6}\d+\.\d{3}$/.test(cam)) {
    throw new Error(`before the reload: ${page.url()}`);
  }
  await page.reload();
  const after = await drawn(page);
  await sleep(500);
  const kept = query(page);
  const loaded = await page.evaluate(() => performance.getEntriesByType("resource").map((e) => new URL(e.name).pathname));
  const share = await differing(picture, after);
  if (
    JSON.stringify(kept) !== JSON.stringify(before) ||
    (await viewSelect(page).innerText()).trim() !== "Normals" ||
    (await orthoButton(page).getAttribute("aria-pressed")) !== "true" ||
    !loaded.includes(`/api/blobs/${files.v1["lod:far"].hash}`) ||
    loaded.includes(`/api/blobs/${files.v1.model.hash}`) ||
    share > 0.01
  ) {
    throw new Error(`after the reload: ${page.url()} (before ${JSON.stringify(before)}), ${(share * 100).toFixed(2)} % of the pixels changed`);
  }
  ok(`a reload keeps role=lod:far (box.glb loads, parts-v1 does not), o=normals, ortho=1 and cam=${cam}, and draws the same picture`);
}

async function loadingProgress() {
  // a context of its own, so the model is not in the browser's cache yet
  const own = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const p = await newPage({ context: own });
  try {
    const model = `/api/blobs/${files.v2.model.hash}`;
    await p.route(
      (url) => url.pathname === model,
      async (route) => {
        await sleep(2000);
        await route.continue();
      },
    );
    await review(p, "/a/figure/v/2");
    const bar = p.getByRole("progressbar", { name: /Loading model/ });
    await bar.waitFor({ timeout: 10_000 });
    if ((await viewerBox(p).getAttribute("aria-busy")) !== "true") throw new Error("the ProgressBar shows, but the viewer is not busy");
    await shot(p, "viewer-loading-1440-dark");
    await drawn(p);
    if (await bar.count()) throw new Error("the ProgressBar stays after the first frame");
    if ((await viewerBox(p).getAttribute("aria-busy")) !== "false") throw new Error("the viewer stays busy after the first frame");
  } finally {
    await own.close();
  }
  ok('with the GLB held back, the ProgressBar "Loading model" shows on the busy canvas box until the first frame');
}

async function modelFailed() {
  const corrupt = (url) => url.pathname === `/api/blobs/${files.broken.model.hash}`;
  let asked = 0;
  await page.route(
    corrupt,
    async (route) => {
      asked++;
      await sleep(300);
      await route.continue();
    },
  );
  try {
    await review(page, "/a/broken/v/1");
    const card = page.getByRole("heading", { name: "Couldn't load this model" });
    await card.waitFor({ timeout: 30_000 });
    await shot(page, "viewer-failed-1440-dark");
    const first = asked;
    await page.getByRole("button", { name: "Try again" }).click();
    await page.getByRole("progressbar", { name: /Loading model/ }).waitFor({ timeout: 5000 });
    await card.waitFor({ timeout: 30_000 });
    if (!(first >= 1 && asked > first)) throw new Error(`Try again asked for the file ${asked - first} more times`);
  } finally {
    await page.unroute(corrupt);
  }
  ok('corrupt.glb shows "Couldn\'t load this model" with Try again, which loads it again');
}

async function fakeProfile() {
  await review(page, "/a/figure/v/1");
  const three = await drawn(page);
  await review(page, `/a/figure/v/1?profile=${FAKE}`);
  const look = await drawn(page);
  const notes = await page.getByRole("list", { name: "About this view" }).allInnerTexts();
  if (notes.join(" ").trim() || !((await differing(three, look)) > 0.01)) throw new Error(`the fake profile does not draw its look: ${JSON.stringify(notes)}`);
  await orthoButton(page).click();
  await page.getByText("Orthographic: the look's post pass is off").waitFor({ timeout: 5000 });
  await drawn(page);
  await page.evaluate(() => window.__fakeLoseDevice());
  const lost = page.getByRole("alert").filter({ hasText: "The graphics device was lost" });
  await lost.waitFor({ timeout: 5000 });
  await shot(page, "viewer-lost-1440-dark");
  const heard = await page.evaluate(() => window.__fakeLost?.length ?? 0);
  if (!heard) throw new Error("the fake's own device-loss handler did not run first");
  await lost.getByRole("button", { name: "Reload view" }).click();
  await lost.waitFor({ state: "detached", timeout: 10_000 });
  await drawn(page);
  if (query(page).ortho !== "1" || !(await page.getByText("Orthographic: the look's post pass is off").count())) throw new Error(`after Reload view: ${page.url()}`);
  ok(`?profile=${FAKE.slice(0, 17)}…: the fake's look draws; Ortho says "Orthographic: the look's post pass is off"; a lost device shows the warning with Reload view, which draws again`);
}

// an init script that breaks drawing on cue, through the tab's sessionStorage, which a navigation keeps: while
// `noContexts` is set, a hidden canvas (the override view's, which Spiffa shows in the panel's place) gets no graphics
// context, as when the browser has none to spare; while `failDraws` is set, WebGL2's draw calls fail
function breakable() {
  const getContext = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function (kind, ...rest) {
    if (sessionStorage.getItem("noContexts") && this.hidden && kind !== "2d") throw new Error("The browser has no graphics context to spare");
    return getContext.call(this, kind, ...rest);
  };
  for (const name of ["drawElements", "drawArrays", "drawElementsInstanced", "drawArraysInstanced"]) {
    const draw = WebGL2RenderingContext.prototype[name];
    WebGL2RenderingContext.prototype[name] = function (...args) {
      if (sessionStorage.getItem("failDraws")) throw new Error("The draw call failed");
      return draw.apply(this, args);
    };
  }
}

async function viewStopped() {
  const p = await newPage();
  await p.addInitScript(breakable);
  const stopped = p.getByRole("alert").filter({ hasText: "Couldn't draw this view" });
  const cue = (key, on) => p.evaluate(([k, v]) => (v ? sessionStorage.setItem(k, "1") : sessionStorage.removeItem(k)), [key, on]);
  // the View select and the address are back at Material, spiffaViewer.ready() fails, and Reload view draws again
  const stoppedAt = async (what, words) => {
    await stopped.waitFor({ timeout: 30_000 });
    const said = await stopped.innerText();
    const view = (await viewSelect(p).innerText()).trim();
    const refused = await p.evaluate(() => window.spiffaViewer.ready().then(() => null, (e) => e.message));
    const card = await p.getByRole("heading", { name: "Couldn't load this model" }).count();
    if (!words.test(said) || view !== "Material" || "o" in query(p) || !refused || card) {
      const ready = refused ? `failed: ${refused}` : "resolved";
      throw new Error(`${what}: the Alert says ${JSON.stringify(said)}, the View select ${view}, ${p.url()}, ready() ${ready}, ${card} failed cards`);
    }
    return said;
  };
  const reloadView = async (what) => {
    await stopped.getByRole("button", { name: "Reload view" }).click();
    await stopped.waitFor({ state: "detached", timeout: 10_000 });
    await drawn(p, `${what}, after Reload view`);
  };
  try {
    // an override view whose canvas gets no context, chosen from the View select of a look's panel
    await review(p, `/a/figure/v/1?profile=${FAKE}`);
    await drawn(p);
    await cue("noContexts", true);
    await chooseView(p, "Normals");
    const said = await stoppedAt("Normals chosen", /Spiffa couldn't show Normals: The browser has no graphics context to spare\./);
    // a camera move after it fails too, and the Alert keeps its words
    await drag(p, 80, 0);
    await sleep(1000);
    const after = await stopped.allInnerTexts();
    if (after.length !== 1 || after[0] !== said) throw new Error(`after a camera move: ${JSON.stringify(after)}`);
    // the page at its top, given time to paint the toolbar again
    await p.evaluate(() => scrollTo(0, 0));
    await sleep(600);
    await shot(p, "viewer-stopped-1440-dark");
    await cue("noContexts", false);
    await reloadView("Normals chosen");
    await chooseView(p, "Normals");
    await drawn(p);
    if (query(p).o !== "normals") throw new Error(`Normals after Reload view: ${p.url()}`);

    // the same override in the address: the same Alert, not the card of a model that failed to load
    await cue("noContexts", true);
    await review(p, `/a/figure/v/1?profile=${FAKE}&o=normals`);
    await stoppedAt("?o=normals", /Spiffa couldn't show Normals: The browser has no graphics context to spare\./);
    await cue("noContexts", false);
    await reloadView("?o=normals");

    // a frame that fails as the camera moves
    await review(p, "/a/figure/v/1");
    await drawn(p);
    await cue("failDraws", true);
    await drag(p, 80, 0);
    await stoppedAt("a frame that failed", /Spiffa couldn't draw a frame: The draw call failed\./);
    await cue("failDraws", false);
    await reloadView("a frame that failed");
  } finally {
    await p.close();
  }
  ok("an override view Spiffa cannot make (from the View select, or ?o= in the address) and a frame that fails show \"Couldn't draw this view\" with Reload view; the View select and the address go back to Material, spiffaViewer.ready() fails, and Reload view draws again");
}

async function automation() {
  await review(page, "/a/figure/v/1");
  await drawn(page);
  const info = await pngInfo(await capture(page, 512, 512));
  if (info.width !== 512 || info.height !== 512 || !(info.spread > BLANK)) throw new Error(`capture() gave ${JSON.stringify(info)}`);

  await page.goto(`${BASE}/a/figure/v/1?capture=1&size=400x300`);
  await drawn(page);
  const size = await page.locator("canvas:not([hidden])").boundingBox();
  const chrome = await page.locator('header, [role="toolbar"], [role="tablist"], h1').count();
  const { width, height } = await pngInfo(await viewerBox(page).screenshot());
  if (chrome || Math.round(size.width) !== 400 || Math.round(size.height) !== 300 || width !== 400 || height !== 300) {
    throw new Error(`?capture=1&size=400x300: ${chrome} pieces of chrome, the canvas ${size.width}×${size.height}, the box ${width}×${height}`);
  }
  ok("spiffaViewer.ready() then capture({width: 512, height: 512}) gives a 512 × 512 PNG; ?capture=1&size=400x300 shows a 400 × 300 canvas and no chrome");
}

async function screenshots() {
  await review(page, "/a/figure/v/1");
  await drawn(page);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "viewer-1440-dark");
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, "viewer-1440-light");
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(600);
  await drawn(page, "at 390 px");
  const phone = await page.evaluate(() => ({
    sideways: document.documentElement.scrollWidth > innerWidth,
    height: document.querySelector('[role="application"]').getBoundingClientRect().height,
  }));
  await viewerBox(page).scrollIntoViewIfNeeded();
  await shot(page, "viewer-390-dark");
  await page.setViewportSize({ width: 1440, height: 900 });
  if (phone.sideways || Math.abs(phone.height - 844 * 0.6) > 1) throw new Error(`at 390 px: ${JSON.stringify(phone)}`);
  ok("screenshots viewer-1440-dark, viewer-1440-light and viewer-390-dark in page/tests/out/ (and of the loading, failed, lost and stopped states); at 390 px the canvas box is 60dvh high and nothing scrolls sideways");
}

// the viewer's own cases, in order
async function viewerCases() {
  await reviewTab();
  await overrideView();
  await ortho();
  await reload();
  await loadingProgress();
  await modelFailed();
  await fakeProfile();
  await viewStopped();
  await automation();
  await screenshots();
}

// ---- Stats with the change since the version before, the UV layout, and light copies

// the Stats disclosure's content, and what a light copy shows
const statsOf = (p) => p.getByRole("group", { name: "Stats" });
const COPY_CHIP = "Light copy · textures 2048 · every triangle";
// a file's size as Load original gives it
const sizeWords = (n) => (n < 1e6 ? `${(n / 1e3).toFixed(1)} KB` : `${(n / 1e6).toFixed(1)} MB`);

// the hashes of the stored files a page asks for, from now on (a route also keeps the browser's cache out of it)
async function blobsAsked(p) {
  const asked = [];
  await p.route(
    (url) => url.pathname.startsWith("/api/blobs/"),
    (route) => {
      asked.push(new URL(route.request().url()).pathname.split("/")[3]);
      return route.continue();
    },
  );
  return asked;
}

// waits until check() answers true, asking every half second
async function until(what, check, timeout = 60_000) {
  for (const end = Date.now() + timeout; !(await check()); await sleep(500)) {
    if (Date.now() > end) throw new Error(`waited ${timeout / 1000} s for ${what}`);
  }
}

// the server stopped and started again on its home with `env` changed; its pages lose it meanwhile
async function restart(env) {
  restarting = true;
  try {
    await server.restart(env);
  } finally {
    restarting = false;
    restartedAt = Date.now();
  }
}

async function stats() {
  await review(page, "/a/figure/v/1");
  await drawn(page);
  const first = statsOf(page);
  await first.getByText("Triangles").waitFor({ timeout: 30_000 });
  const plain = await first.innerText();
  if (!/Triangles\s+72\n/.test(`${plain}\n`) || /since/.test(plain)) throw new Error(`the stats of v1: ${JSON.stringify(plain)}`);

  await review(page, "/a/figure/v/2");
  await drawn(page);
  const shown = statsOf(page);
  await shown.getByText("Changed meshes: hand_L").waitFor({ timeout: 30_000 });
  const text = await shown.innerText();
  const rows = ["Triangles", "Vertices", "Primitives", "Meshes", "Textures", "GPU size"];
  if (!rows.every((row) => new RegExp(`${row}\\s+[\\d.,]+( [KMG]?B)? \\(no change since v1\\)`).test(text)) || /Added|Removed/.test(text)) {
    throw new Error(`the stats of v2: ${JSON.stringify(text)}`);
  }
  // an unchanged value is muted, against the foreground of the Stats heading
  const color = (locator) => locator.evaluate((el) => getComputedStyle(el).color);
  const [muted, foreground] = [await color(shown.locator("dd").first()), await color(page.getByRole("button", { name: "Stats" }))];
  if (muted === foreground) throw new Error(`an unchanged value is not muted: ${muted}`);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "viewer-stats-1440-dark");
  ok('Stats in the right column: v1 plain ("Triangles 72"), v2 "since v1" on every row, unchanged values muted, and "Changed meshes: hand_L"');
}

async function uvLayout() {
  await review(page, "/a/figure/v/1");
  await drawn(page);
  const layout = page.getByRole("img", { name: /^UV layout of / });
  const triangles = async () => ((await layout.locator("path").last().getAttribute("d")).match(/M/g) ?? []).length;
  // the switch under the View select's list, pressed by its label, as its own control sits over its input
  await viewSelect(page).click();
  await page.getByText("UV layout", { exact: true }).click();
  await page.keyboard.press("Escape");
  await layout.waitFor({ timeout: 5000 });
  if (query(page).uv !== "1" || (await layout.getAttribute("aria-label")) !== "UV layout of body" || (await triangles()) !== 12) {
    throw new Error(`UV layout: ${page.url()}, ${await layout.getAttribute("aria-label")}, ${await triangles()} triangles`);
  }
  await viewerBox(page).locator('[data-slot="select-trigger"]').click();
  await page.getByRole("option", { name: "hand_L", exact: true }).click();
  await page.getByRole("img", { name: "UV layout of hand_L" }).waitFor({ timeout: 5000 });
  await page.reload();
  await drawn(page);
  await layout.waitFor({ timeout: 5000 });
  await page.evaluate(() => scrollTo(0, 0));
  await sleep(300);
  await shot(page, "viewer-uv-1440-dark");

  // a model without UVs: the switch is off and disabled, with the reason, and uv=1 shows nothing
  await review(page, "/a/flat/v/1?uv=1");
  await drawn(page);
  await viewSelect(page).click();
  const uvSwitch = page.getByRole("switch", { name: "UV layout" });
  await page.getByText("This model has no UVs").waitFor({ timeout: 5000 });
  const off = (await uvSwitch.isDisabled()) && !(await uvSwitch.isChecked());
  await page.keyboard.press("Escape");
  if (!off || (await layout.count())) throw new Error(`a model without UVs: the switch ${off ? "off" : "on or enabled"}, ${await layout.count()} layouts`);
  ok("UV layout, the switch in the View select, sets uv=1 and draws the selected mesh's UV0 triangles over the canvas (body's 12, then hand_L), which a reload keeps; a model without UVs has it disabled with \"This model has no UVs\"");
}

async function lightCopies() {
  // the same home with the gltf lane off, so no stats or light copy is made, and light copies from 1 KiB
  await page.goto("about:blank");
  await restart({ SPIFFA_DERIVE_LANES: "image,gzip,browser,build", SPIFFA_VIEWCOPY_MIN: "1024" });
  // parts-v1 and -v2 under another generator, so their bytes are new and nothing is derived from them yet, parts-v1
  // marked as Draco-compressed, which the copy refuses, and flat's one triangle under another generator, a model below
  // the light-copy size: its version has no view, so nothing in it changes when its stats are made
  const made = join(server.files, "made");
  mkdirSync(made, { recursive: true });
  const remade = (name, as, change, dir = fixtures()) => {
    const { json, bin } = unglb(readFileSync(join(dir, name)));
    change(json);
    writeFileSync(join(made, as), glb(json, bin));
    return join(made, as);
  };
  const heavier = (json) => (json.asset.generator = "viewer.smoke heavy");
  seedModel(server, "heavy", { model: remade("parts-v1.glb", "heavy-v1.glb", heavier) }, { name: "Heavy" });
  seedModel(server, "heavy", { model: remade("parts-v2.glb", "heavy-v2.glb", heavier) });
  const dracoMarked = (json) => (json.extensionsUsed = ["KHR_draco_mesh_compression"]);
  seedModel(server, "draco", { model: remade("parts-v1.glb", "draco.glb", dracoMarked) }, { name: "Draco" });
  const smaller = (json) => (json.asset.generator = "viewer.smoke small");
  seedModel(server, "small", { model: remade("flat.glb", "small.glb", smaller, server.files) }, { name: "Small" });
  const heavy = (await filesOf("heavy", 2)).model;
  const loadOriginal = `Load original (${sizeWords(heavy.size)})`;
  if (heavy.view?.state !== "queued") throw new Error(`heavy v2's view: ${JSON.stringify(heavy.view)}`);
  const small = (await filesOf("small", 1)).model;
  if (small.view) throw new Error(`small v1 has a view: ${JSON.stringify(small.view)}`);

  // locally: the stats wait, and the original loads with no chip
  const local = await newPage();
  const localAsked = await blobsAsked(local);
  await review(local, "/a/heavy/v/2");
  await statsOf(local).getByText("Stats are being made").waitFor({ timeout: 10_000 });
  await drawn(local);
  if (!localAsked.includes(heavy.hash) || (await local.getByText(COPY_CHIP).count())) throw new Error(`locally: asked ${localAsked}`);
  ok('with the gltf lane off: "Stats are being made"; locally the original loads, with no chip, while its light copy waits');

  // (a) on the paired device, remotely: the card, nothing loads, and Load original loads the original
  const paired = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const pairing = await newPage({ context: paired });
  await pairDevice(server, pairing, { tunnel: metrics.tunnel });
  await pairing.close();
  const REMOTE = `http://${metrics.tunnel}`;
  const a = await newPage({ context: paired });
  const aAsked = await blobsAsked(a);
  await review(a, "/a/heavy/v/2", REMOTE);
  const making = (p) => p.getByRole("heading", { name: "The light copy is being made" });
  await making(a).waitFor({ timeout: 10_000 });
  await sleep(1500);
  if (aAsked.length) throw new Error(`while its copy is made the paired device asked for ${aAsked}`);
  await a.evaluate(() => scrollTo(0, 0));
  await shot(a, "viewer-copy-pending-390-dark");
  await a.getByRole("button", { name: loadOriginal }).click();
  await drawn(a, "Load original while the copy is made");
  if (!aAsked.includes(heavy.hash) || (await a.getByText(COPY_CHIP).count())) throw new Error(`after Load original: asked ${aAsked}`);
  await a.close();
  ok(`(a) on the paired device, while the copy is made: "The light copy is being made" with "${loadOriginal}", nothing loads, and Load original loads the original and draws it`);

  // locally, the small model's "Stats are being made", with the stats' own 5 s poll held from its next request on
  // (that request never answers), so only the asset's live update can bring them: its version does not change when they
  // are made; and the sockets the page opens, to know when it hears the server again after the restart
  const quiet = await newPage();
  const sockets = [];
  quiet.on("websocket", (ws) => {
    const socket = { at: Date.now(), closed: false };
    ws.on("close", () => (socket.closed = true));
    sockets.push(socket);
  });
  await review(quiet, "/a/small/v/1");
  await statsOf(quiet).getByText("Stats are being made").waitFor({ timeout: 10_000 });
  await drawn(quiet, "the small model");
  let held = null;
  await quiet.route(
    (url) => url.pathname.endsWith("/stats"),
    (route) => {
      if (held) return route.continue();
      held = route;
    },
  );
  await until("the small model's stats to be asked for again", async () => held !== null, 15_000);

  // (b) a paired device's page left on the card loads the copy by itself once every lane runs again
  const b = await newPage({ context: paired });
  const bAsked = await blobsAsked(b);
  await review(b, "/a/heavy/v/2", REMOTE);
  await making(b).waitFor({ timeout: 10_000 });
  await page.goto("about:blank");
  await restart({ SPIFFA_DERIVE_LANES: undefined });
  // when the small model's stats show, watched from now on (the time, or the Error of a wait that ran out)
  const smallShown = statsOf(quiet)
    .getByText("Triangles")
    .waitFor({ timeout: 90_000 })
    .then(
      () => Date.now(),
      (e) => e,
    );
  await b.getByText(COPY_CHIP).waitFor({ timeout: 90_000 });
  await drawn(b, "the light copy");
  const copy = (await filesOf("heavy", 2)).model.view;
  if (copy?.state !== "done" || !bAsked.includes(copy.hash) || bAsked.includes(heavy.hash)) throw new Error(`the light copy ${JSON.stringify(copy)}: asked ${bAsked}`);
  await b.evaluate(() => scrollTo(0, 0));
  await shot(b, "viewer-copy-390-dark");
  await b.getByRole("button", { name: loadOriginal }).click();
  await drawn(b, "Load original from the copy");
  await sleep(300);
  if (!bAsked.includes(heavy.hash) || (await b.getByText(COPY_CHIP).count())) throw new Error(`Load original from the copy: asked ${bAsked}`);
  await b.close();
  ok(`(b) once every lane runs, the paired device's page loads the copy by itself: the copy's file is fetched, the original's not, the chip "${COPY_CHIP}" shows, and ${loadOriginal} loads the original`);

  // the small model's stats came with the live update (derivative.done), well inside the poll's 5 s after they were
  // made or the page heard the server again, whichever was later
  const shownAt = await smallShown;
  if (shownAt instanceof Error) throw new Error(`the small model's stats never showed with its poll held: ${shownAt.message}`);
  const [smallStats] = await server.owner("GET", `/api/derivatives/model-stats/${small.hash}`);
  const heard = sockets.filter((s) => !s.closed).at(-1)?.at ?? 0;
  const late = shownAt - Math.max(Date.parse(smallStats.finished), heard);
  const smallText = await statsOf(quiet).innerText();
  if (late > 3000 || !/Triangles\s+1\n/.test(`${smallText}\n`)) {
    throw new Error(`the small model's stats, ${late} ms after they were made: ${JSON.stringify(smallText)}`);
  }
  await held.continue();
  await quiet.close();
  ok(`locally a model without a light copy fills in "Stats are being made" with the asset's live update, its 5 s poll held: ${late} ms after they were made`);

  // locally the stats fill in by themselves, and the original stays, with no chip
  await statsOf(local).getByText("Changed meshes: hand_L").waitFor({ timeout: 60_000 });
  if (!/since v1/.test(await statsOf(local).innerText()) || (await local.getByText(COPY_CHIP).count())) throw new Error("locally after the copy was made");
  await local.close();
  ok('locally "Stats are being made" fills in by itself ("since v1", "Changed meshes: hand_L"), and the original stays, with no chip');

  // copy=1 loads a done copy locally too
  const pictures = await newPage();
  const picturesAsked = await blobsAsked(pictures);
  await review(pictures, "/a/heavy/v/2?copy=1");
  await drawn(pictures, "copy=1");
  if (!picturesAsked.includes(copy.hash) || picturesAsked.includes(heavy.hash)) throw new Error(`copy=1 locally: asked ${picturesAsked}`);
  await pictures.close();
  ok("copy=1 loads the done copy locally, not the original");

  // (c) a copy that failed: the card with its reason, and nothing loads
  let draco;
  await until("the Draco copy to fail", async () => (draco = (await filesOf("draco", 1)).model).view?.state === "failed");
  const c = await newPage({ context: paired });
  const cAsked = await blobsAsked(c);
  await review(c, "/a/draco/v/1", REMOTE);
  const failed = c.getByRole("heading", { name: "Couldn't make a light copy" });
  await failed.waitFor({ timeout: 10_000 });
  const card = c.locator('[data-slot="card"]', { has: failed });
  await card.getByText(/Draco-compressed GLBs are not supported/).waitFor({ timeout: 5000 });
  await card.getByRole("button", { name: `Load original (${sizeWords(draco.size)})` }).waitFor();
  await sleep(1500);
  if (cAsked.length) throw new Error(`a copy that failed: the paired device asked for ${cAsked}`);
  await c.evaluate(() => scrollTo(0, 0));
  await shot(c, "viewer-copy-failed-390-dark");
  await paired.close();
  ok('(c) a copy that failed shows "Couldn\'t make a light copy" with its reason and Load original, and nothing loads');
}

// ---- LOD and distance, cross-sections, turntable

const lodSelect = (p) => toolbar(p).getByRole("button", { name: /LOD$/ });
const distanceSlider = (p) => toolbar(p).getByRole("slider", { name: "Distance" });
const sectionButton = (p) => toolbar(p).getByRole("button", { name: /^Section/ });
const turntableButton = (p) => toolbar(p).getByRole("button", { name: "Turntable" });
const aboutView = (p) => p.getByRole("list", { name: "About this view" });
const lodFiles = (p) => p.getByRole("listbox", { name: "LOD files" });
// As in the game, the switch under the LOD select's files, pressed by its label, as its own control sits over its input
const gameSwitch = (p) => p.getByRole("dialog", { name: "LOD" }).getByText("As in the game", { exact: true });
// the figure's box (derive/testfixtures/fixtures.mjs parts-v1.glb): x -0.29 to 0.29, y 0 to 1.7, z -0.11 to 0.18,
// and its centre
const FIGURE_CENTRE = [0, 0.85, 0.035];
// kit.js CAP, the caps' flat colour, as sRGB bytes
const CAP = [0xe0, 0x38, 0x9f];

// the LOD select's file
async function chooseLod(p, name) {
  await lodSelect(p).click();
  await lodFiles(p).getByRole("option", { name, exact: true }).click();
}

// the Distance slider moved to `metres` by its keys, from 1 m (Home) in steps of 0.5: up and down, as the toolbar's
// left and right move between its controls
async function setDistance(p, metres) {
  await distanceSlider(p).focus();
  await p.keyboard.press("Home");
  for (let at = 1; at < metres; at += 0.5) await p.keyboard.press("ArrowUp");
}

// waits until the address's camera is `metres` from its target, at the figure's centre, and answers the camera
async function camAt(p, metres) {
  await p
    .waitForFunction(
      ([want, centre]) => {
        const v = (new URLSearchParams(location.search).get("cam") ?? "").split(",").map(Number);
        return v.length === 7 && Math.abs(Math.hypot(v[0] - v[3], v[1] - v[4], v[2] - v[5]) - want) <= 0.05 && centre.every((c, i) => Math.abs(v[3 + i] - c) <= 0.002);
      },
      [metres, FIGURE_CENTRE],
      { timeout: 10_000 },
    )
    .catch(() => {
      throw new Error(`the camera is not ${metres} m from the figure's centre: ${p.url()}`);
    });
  return query(p).cam;
}

// a picture's RGBA bytes, {data, width, height}
async function rgba(png) {
  const { data, info } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  return { data, width: info.width, height: info.height };
}

// the opaque pixels of a picture left of x0 and right of x1
function opaqueBeside({ data, width, height }, x0, x1) {
  const counts = { left: 0, right: 0 };
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      if (data[(y * width + x) * 4 + 3] !== 255) continue;
      if (x < x0) counts.left++;
      if (x > x1) counts.right++;
    }
  }
  return counts;
}

const centrePixel = ({ data, width, height }) => [...data.subarray(((height / 2) * width + width / 2) * 4, ((height / 2) * width + width / 2) * 4 + 4)];

async function lodPicker() {
  const p = await newPage();
  const asked = await blobsAsked(p);
  try {
    await review(p, "/a/figure/v/1");
    await drawn(p);
    // the version's model and far files; As in the game is off and greyed in Three.js, with why
    await lodSelect(p).click();
    const options = await lodFiles(p).getByRole("option").allInnerTexts();
    const game = p.getByRole("switch", { name: "As in the game" });
    await p.getByText("This profile does not choose LODs").waitFor({ timeout: 5000 });
    const greyed = (await game.isDisabled()) && !(await game.isChecked());
    if (options.join() !== "Model,Far" || !greyed) throw new Error(`the LOD select lists ${JSON.stringify(options)}, As in the game ${greyed ? "greyed" : "offered"}`);
    await lodFiles(p).getByRole("option", { name: "Far", exact: true }).click();
    await drawn(p);
    if (query(p).role !== "lod:far" || !asked.includes(files.v1["lod:far"].hash) || (await lodSelect(p).innerText()).trim() !== "Far") {
      throw new Error(`LOD Far: ${p.url()}, asked ${asked}`);
    }
    await chooseLod(p, "Model");
    await drawn(p);
    if ("role" in query(p)) throw new Error(`LOD Model: ${p.url()}`);
  } finally {
    await p.close();
  }
  ok('the LOD select lists Model and Far, with As in the game greyed in Three.js ("This profile does not choose LODs"); Far loads the lod:far file and sets role=lod:far, Model drops it');
}

async function viewingDistance() {
  await review(page, "/a/figure/v/1");
  await drawn(page);
  await setDistance(page, 10);
  const cam = await camAt(page, 10);
  await drawn(page);
  const shown = await distanceSlider(page).inputValue();
  if (query(page).d !== "10" || shown !== "10") throw new Error(`Distance 10: ${page.url()}, the slider at ${shown}`);
  // a reload keeps the distance and the camera
  await page.reload();
  await drawn(page);
  await sleep(500);
  if (query(page).d !== "10" || query(page).cam !== cam || (await distanceSlider(page).inputValue()) !== "10") throw new Error(`after a reload: ${page.url()}`);
  // a camera moved to another distance leaves it
  await viewerBox(page).hover();
  await page.mouse.wheel(0, -400);
  await page.waitForFunction(() => !new URLSearchParams(location.search).has("d"), null, { timeout: 10_000 });
  ok(`Distance 10 dollies the camera 10 m from the figure's centre along the view (cam=${cam}) and sets d=10, which a reload keeps; a dolly by the wheel drops it`);
}

async function asInTheGame() {
  const p = await newPage();
  const asked = await blobsAsked(p);
  try {
    // from the far file: As in the game keeps role in the address, for when it is turned off
    await review(p, `/a/figure/v/1?profile=${FAKE}&role=lod:far`);
    await drawn(p);
    await lodSelect(p).click();
    await gameSwitch(p).click();
    await p.keyboard.press("Escape");
    await drawn(p);
    // the fake's pickLod takes the far file from 10 m; the first view is nearer
    const line = aboutView(p).getByText(/^The game draws/);
    await line.waitFor({ timeout: 10_000 });
    const near = await line.innerText();
    if (query(p).lod !== "game" || query(p).role !== "lod:far" || near !== "The game draws Model at this distance (Far from 10.0 m)") {
      throw new Error(`As in the game: ${p.url()}, ${JSON.stringify(near)}`);
    }
    if (!asked.includes(files.v1.model.hash)) throw new Error(`As in the game did not load the model: asked ${asked}`);
    await p.evaluate(() => scrollTo(0, 0));
    await shot(p, "viewer-game-1440-dark");
    // past 10 m the game draws the far file
    const before = asked.length;
    await setDistance(p, 12);
    await aboutView(p).getByText("The game draws Far at this distance (Far from 10.0 m)").waitFor({ timeout: 10_000 });
    await drawn(p);
    if (query(p).d !== "12" || (await lodSelect(p).innerText()).trim() !== "As in the game" || !asked.slice(before).includes(files.v1["lod:far"].hash)) {
      throw new Error(`As in the game at 12 m: ${p.url()}, asked ${asked.slice(before)}`);
    }
    // turned off, the file in the address shows again
    await lodSelect(p).click();
    await gameSwitch(p).click();
    await p.keyboard.press("Escape");
    await drawn(p);
    if ("lod" in query(p) || query(p).role !== "lod:far" || (await line.count())) throw new Error(`As in the game turned off: ${p.url()}`);
  } finally {
    await p.close();
  }
  ok('As in the game with the fake profile sets lod=game and keeps role; "The game draws Model at this distance (Far from 10.0 m)", at Distance 12 "The game draws Far at this distance (Far from 10.0 m)"; turned off, role=lod:far shows again');
}

async function sections() {
  // from behind the figure (-Z) its left (+X) is the picture's left
  const behind = "0.000,0.850,-5.000,0.000,0.850,0.035,28.000";
  await review(page, `/a/figure/v/1?cam=${behind}`);
  const whole = await rgba(await drawn(page));
  await sectionButton(page).click();
  await page.getByRole("radio", { name: "X" }).click();
  await page.keyboard.press("Escape");
  const cut = await rgba(await drawn(page));
  const middle = cut.width / 2;
  const [before, after] = [whole, cut].map((picture) => opaqueBeside(picture, middle - 3, middle + 3));
  if (query(page).cut !== "x:0.000:caps" || !before.left || after.left || Math.abs(after.right - before.right) > before.right * 0.02) {
    throw new Error(`Section X: ${page.url()}, opaque pixels left and right of the middle ${JSON.stringify({ before, after })}`);
  }
  // from the figure's left, facing the cut: the caps' colour where the cut opens the body, and through it without caps
  const facing = "3.000,1.200,0.600,0.000,1.200,0.035,28.000";
  await review(page, `/a/figure/v/1?cam=${facing}&cut=x:0.000:caps`);
  const capped = centrePixel(await rgba(await drawn(page)));
  await sectionButton(page).click();
  await page.evaluate(() => scrollTo(0, 0));
  await sleep(300);
  await shot(page, "viewer-section-1440-dark");
  await page.getByText("Caps", { exact: true }).click();
  await page.keyboard.press("Escape");
  const opening = centrePixel(await rgba(await drawn(page)));
  const isCap = capped[3] === 255 && capped.slice(0, 3).every((v, i) => Math.abs(v - CAP[i]) <= 2);
  if (!isCap || query(page).cut !== "x:0.000" || opening[3] !== 0) throw new Error(`caps: ${capped} with them, ${opening} without, ${page.url()}`);
  ok(`Section X sets cut=x:0.000:caps: the figure's left half shows the background (${before.left} opaque pixels there before) and its right half as it was; the cut shows the cap colour (${capped.slice(0, 3)}), and without caps the background through it`);
}

async function sectionOnClay() {
  const ps = Buffer.from(JSON.stringify({ ignoreClipping: true })).toString("base64url");
  await review(page, `/a/figure/v/1?profile=${FAKE}&ps=${ps}`);
  const look = await drawn(page);
  const enabled = await sectionButton(page).isEnabled();
  await sectionButton(page).click();
  await page.getByRole("radio", { name: "X" }).click();
  await page.keyboard.press("Escape");
  await aboutView(page).getByText("This look ignores clipping: the section shows clay").waitFor({ timeout: 10_000 });
  const clay = await drawn(page);
  const share = await differing(look, clay);
  if (!enabled || query(page).cut !== "x:0.000:caps" || !(share > 0.01)) throw new Error(`a section on clay: ${page.url()}, ${(share * 100).toFixed(2)} % of the pixels changed`);
  ok('with the fake profile ignoring clipping, Section draws on clay and says "This look ignores clipping: the section shows clay"');
}

async function turntable() {
  // counts the address's writes (url.js writeViewState, history.replaceState) on the page as it is: another address or
  // a reload undoes it
  const counting = () =>
    page.evaluate(() => {
      const replace = history.replaceState;
      window.__writes = 0;
      history.replaceState = function (...args) {
        window.__writes++;
        return replace.apply(this, args);
      };
    });
  const writes = () => page.evaluate(() => window.__writes);
  // turning: two pictures half a second apart differ, and meanwhile nothing is written to the address: a turntable's
  // step is not a camera at rest (browsers throttle, and WebKit refuses, a page that rewrites it every frame)
  const turning = async (what) => {
    const before = await writes();
    const first = await capture(page);
    await sleep(500);
    const share = await differing(first, await capture(page));
    const written = (await writes()) - before;
    if (query(page).turn !== "1" || !(share > 0.005) || written) {
      throw new Error(`${what}: ${page.url()}, ${(share * 100).toFixed(2)} % of the pixels changed in 500 ms, the address written ${written} times`);
    }
    return share;
  };
  // still: turn is gone, and the camera comes to rest (after a drag it eases to a stop): within 10 s, two pictures half
  // a second apart are the same; answers the last
  const still = async (what) => {
    let share = 1;
    let last;
    for (const end = Date.now() + 10_000; share > 0.001 && Date.now() < end; ) {
      const first = await capture(page);
      await sleep(500);
      last = await capture(page);
      share = await differing(first, last);
    }
    if ("turn" in query(page) || share > 0.001) throw new Error(`${what}: ${page.url()}, ${(share * 100).toFixed(2)} % of the pixels changed in 500 ms`);
    return last;
  };
  // the camera the turntable stopped at is the address's: a reload shows `picture` again, but for the address's
  // rounding to the millimetre (up to 0.05 % of the pixels; half a second of turning changes about 2.7 %)
  const kept = async (what, picture) => {
    const cam = query(page).cam;
    await page.reload();
    const share = await differing(picture, await drawn(page));
    if (!cam || query(page).cam !== cam || share > 0.005) throw new Error(`${what}: ${page.url()} (cam=${cam} when it stopped), ${(share * 100).toFixed(2)} % of the pixels differ after a reload`);
    return share;
  };
  await review(page, "/a/figure/v/1");
  await drawn(page);
  await counting();
  await turntableButton(page).click();
  const share = await turning("the Turntable button");
  if ((await turntableButton(page).getAttribute("aria-pressed")) !== "true") throw new Error("the Turntable button is not pressed");
  await turntableButton(page).click();
  const reloaded = await kept("the Turntable button again", await still("the Turntable button again"));
  await counting();
  await viewerBox(page).focus();
  await page.keyboard.press("t");
  await turning("key T");
  await page.keyboard.press("t");
  await still("key T again");
  await page.keyboard.press("t");
  await turning("key T, once more");
  await drag(page, 60, 0);
  await still("a drag");
  // turn=1 in the address turns the camera once the model is in
  await review(page, "/a/figure/v/1?turn=1");
  await drawn(page);
  await counting();
  await turning("turn=1 in the address");
  await turntableButton(page).click();
  await kept("turn=1, then the Turntable button", await still("turn=1, then the Turntable button"));
  ok(
    `Turntable, the button, key T and turn=1, sets turn=1 and turns the camera (${(share * 100).toFixed(1)} % of the pixels changed in 500 ms) without writing the address meanwhile, and turns it off again with the camera where it stopped in the address (a reload differs in ${(reloaded * 100).toFixed(2)} % of the pixels); a drag stops it`,
  );
}

// ---- The Profile select, Settings, the profile popover, the asset's own look, and the build states

const profileSelect = (p) => toolbar(p).getByRole("button", { name: /Profile$/ });
const profileList = (p) => p.getByRole("listbox", { name: "Profiles" });
const settingsButton = (p) => toolbar(p).getByRole("button", { name: "Settings" });
const aboutButton = (p) => toolbar(p).getByRole("button", { name: "About this look" });
// the address's ps, the settings that differ from the look's defaults
const settingsInAddress = (p) => (query(p).ps ? JSON.parse(Buffer.from(query(p).ps, "base64url").toString()) : {});
// the build-state Alert that says `words`
const buildAlert = (p, words) => p.locator('[data-slot="alert-root"]').filter({ hasText: words });

// the looks the Profile select lists, then closes it
async function listedLooks(p) {
  await profileSelect(p).click();
  const listed = (await profileList(p).getByRole("option").allInnerTexts()).map((name) => name.trim());
  await p.keyboard.press("Escape");
  return listed;
}

async function chooseLook(p, name) {
  await profileSelect(p).click();
  await profileList(p).getByRole("option", { name, exact: true }).click();
}

// the screenshots of a state at 1440 and 390 px wide, the page at its top
async function shots(p, name, before = async () => {}) {
  await p.evaluate(() => scrollTo(0, 0));
  await sleep(300);
  await shot(p, `${name}-1440-dark`);
  await p.setViewportSize({ width: 390, height: 844 });
  await before();
  await sleep(600);
  await shot(p, `${name}-390-dark`);
  await p.setViewportSize({ width: 1440, height: 900 });
  await sleep(300);
}

async function profileSwitch() {
  await review(page, "/a/figure/v/1");
  const three = await drawn(page);
  const onV1 = await listedLooks(page);
  // the profiles for models in the order they were registered: the fake, then factory-min (the panels' cases use it)
  if (onV1.join() !== "Three.js,Fake look,Factory min" || (await profileSelect(page).innerText()).trim() !== "Three.js") throw new Error(`the Profile select on v1: ${JSON.stringify(onV1)}`);
  await chooseLook(page, "Fake look");
  const look = await drawn(page);
  const share = await differing(three, look);
  if (query(page).profile !== "fake" || (await profileSelect(page).innerText()).trim() !== "Fake look" || !(share > 0.01)) {
    throw new Error(`Fake look chosen: ${page.url()}, ${(share * 100).toFixed(2)} % of the pixels changed`);
  }
  // v2 recorded the fake's build: As reviewed draws it
  await review(page, "/a/figure/v/2");
  const v2 = await drawn(page);
  const onV2 = await listedLooks(page);
  await chooseLook(page, "As reviewed");
  const reviewed = await drawn(page);
  if (onV2.join() !== "Three.js,Fake look,Factory min,As reviewed" || query(page).profile !== "reviewed" || !((await differing(v2, reviewed)) > 0.01)) {
    throw new Error(`As reviewed on v2: ${JSON.stringify(onV2)}, ${page.url()}`);
  }
  ok(`the Profile select lists Three.js, Fake look and Factory min, in the order registered (As reviewed too on v2, which recorded the fake's build); Fake look sets profile=fake and draws its look (${(share * 100).toFixed(1)} % of the pixels changed), As reviewed profile=reviewed`);
}

async function settingsPopover() {
  // Spiffa's presentation config for the fake: Tint and Vignette in a group, and Vignette only with a tint
  const ui = join(server.files, "fake-ui.json");
  writeFileSync(ui, JSON.stringify({ groups: [{ title: "Look", fields: ["tint", "vignette"] }], visibleWhen: { vignette: { tint: ["red", "green", "blue"] } } }));
  addProfile(server, "fake", { form: "file", path: join(server.files, "fake-profile", "index.js"), entry: "index.js", title: "Fake look", ui: JSON.parse(readFileSync(ui, "utf8")) }, { record: false });
  await review(page, "/a/figure/v/1?profile=fake");
  const plain = await drawn(page);
  await settingsButton(page).click();
  const popover = page.getByRole("dialog", { name: "Settings" });
  await popover.waitFor({ timeout: 5000 });
  const clipping = popover.getByRole("switch", { name: "Ignore clipping" });
  const tint = popover.getByRole("button", { name: /Tint$/ });
  const vignette = popover.getByRole("slider", { name: "Vignette" });
  const group = popover.getByRole("button", { name: "Look", exact: true });
  const drawnFirst = { switch: await clipping.count(), group: await group.count(), select: await tint.count(), slider: await vignette.count() };
  if (JSON.stringify(drawnFirst) !== JSON.stringify({ switch: 1, group: 1, select: 1, slider: 0 })) throw new Error(`the fake's Settings: ${JSON.stringify(drawnFirst)}`);
  await tint.click();
  await page.getByRole("option", { name: "Red", exact: true }).click();
  await vignette.waitFor({ timeout: 5000 });
  await page.getByRole("listbox", { name: "Tint" }).waitFor({ state: "detached", timeout: 5000 });
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "viewer-settings-1440-dark");
  await page.keyboard.press("Escape");
  const red = await drawn(page);
  if (JSON.stringify(settingsInAddress(page)) !== JSON.stringify({ tint: "red" }) || !((await differing(plain, red)) > 0.01)) {
    throw new Error(`Tint Red: ${page.url()}`);
  }
  // a reload keeps it; Reset puts every setting back, and the address keeps none
  await page.reload();
  if (!((await differing(plain, await drawn(page))) > 0.01)) throw new Error("Tint Red after a reload");
  await settingsButton(page).click();
  await popover.getByRole("button", { name: "Reset" }).click();
  await page.keyboard.press("Escape");
  const back = await drawn(page);
  if ("ps" in query(page) || (await differing(plain, back)) > 0.001) throw new Error(`Reset: ${page.url()}`);
  ok('Settings draws the fake\'s schema: the Switch "Ignore clipping", then the group "Look" with the Select "Tint", and the Slider "Vignette" only with a tint (the presentation config set with spiffa profile ui); Tint Red sets ps and tints the look, which a reload keeps, and Reset puts it back');
}

async function profilePopover() {
  await review(page, "/a/figure/v/1?profile=fake");
  await drawn(page);
  const open = async (p) => {
    await aboutButton(p).click();
    const about = p.getByRole("dialog", { name: "About this look" });
    await about.waitFor({ timeout: 5000 });
    return about;
  };
  const about = await open(page);
  const text = await about.innerText();
  const lines = [
    /^fake · recorded \d\d-\d\d \d\d:\d\d · page\/tests\/profiles\/fake$/m,
    /^Backend: WebGL2$/m,
    /^Stage: from the profile$/m,
    /^Materials: from the profile$/m,
    /^As in the game: from the profile$/m,
    /^Sections: in the look$/m,
    /^Capture: Spiffa's readback/m,
  ];
  const missing = lines.filter((line) => !line.test(text));
  if (missing.length || /does not let Spiffa read/.test(text)) throw new Error(`the profile popover misses ${missing.join(", ")}: ${JSON.stringify(text)}`);
  // the page reported the module's meta.source for the build's note, once
  const [recorded] = await server.owner("GET", "/api/profiles/fake/builds?limit=1");
  const build = await server.owner("GET", `/api/profiles/fake/builds/${recorded.build}`);
  if (build.source?.metaSource !== "page/tests/profiles/fake") throw new Error(`the build's source note: ${JSON.stringify(build.source)}`);
  await shots(page, "viewer-profile-popover", async () => {
    await page.keyboard.press("Escape");
    await open(page);
  });
  await page.keyboard.press("Escape");

  // on WebGPU in the headless shell, which reads the look's canvas blank, a muted line says why captures are plain
  const gpu = await launchWebGPU();
  try {
    const p = await newPage({ context: await gpu.newContext({ viewport: { width: 1440, height: 900 } }) });
    await review(p, "/a/figure/v/1?profile=fake");
    await p.waitForFunction(() => window.spiffaViewer, null, { timeout: 30_000 });
    await p.evaluate(() => window.spiffaViewer.ready());
    const onGpu = await open(p);
    const line = onGpu.getByText("This browser does not let Spiffa read the look's canvas: captures use the plain render");
    await line.waitFor({ timeout: 5000 });
    const color = (locator) => locator.evaluate((el) => getComputedStyle(el).color);
    if ((await color(line)) === (await color(onGpu.getByText("Stage: from the profile")))) throw new Error("the line of a canvas Spiffa cannot read is not muted");
    await shot(p, "viewer-profile-popover-webgpu-1440-dark");
  } finally {
    await gpu.close();
  }
  ok("the profile popover lists the build's note (with the module's meta.source, which the page reported), the backend and the fake's detected hooks, \"Capture: Spiffa's readback\"; on the headless shell's WebGPU a muted line says captures use the plain render");
}

async function useAsDefault() {
  await review(page, "/a/figure/v/1");
  await drawn(page);
  await chooseLook(page, "Fake look");
  const look = await drawn(page);
  await profileSelect(page).click();
  await page.getByRole("button", { name: "Use as this asset's default" }).click();
  await until("the figure's own look to be the fake", async () => (await server.owner("GET", "/api/assets/figure")).meta?.profile === "fake", 10_000);
  // the address without profile: the asset's own look
  await review(page, "/a/figure/v/1");
  const again = await drawn(page);
  const share = await differing(look, again);
  if ("profile" in query(page) || (await profileSelect(page).innerText()).trim() !== "Fake look" || share > 0.001) {
    throw new Error(`after Use as this asset's default: ${page.url()}, ${(share * 100).toFixed(2)} % of the pixels differ from the fake's look`);
  }
  // the figure back in Three.js for the cases that follow
  await server.owner("PUT", "/api/assets/figure/-/profile", { profile: null });
  ok("Use as this asset's default makes the fake the figure's own look: without a profile in the address the page draws it");
}

async function unreadProfiles() {
  await review(page, "/a/figure/v/1");
  const three = await drawn(page);
  // the profiles' list unreachable, as when the connection drops: the page draws Three.js and says why, not that
  // there is no such profile, and reads the list again
  const listing = (url) => url.pathname === "/api/profiles";
  let asked = 0;
  dropping = true;
  await page.route(listing, (route) => {
    asked++;
    return route.abort("internetdisconnected");
  });
  try {
    await review(page, "/a/figure/v/1?profile=fake");
    await aboutView(page).getByText("Couldn't read the profiles: The Spiffa server isn't reachable.").waitFor({ timeout: 10_000 });
    const share = await differing(three, await drawn(page));
    const words = await aboutView(page).allInnerTexts();
    if (share > 0.001 || /There is no/.test(words.join(" "))) {
      throw new Error(`with the profiles unread: ${JSON.stringify(words)}, ${(share * 100).toFixed(2)} % of the pixels differ from Three.js`);
    }
    await until("the profiles to be read again", async () => asked >= 2, 15_000);
  } finally {
    await page.unroute(listing);
  }
  // once the list comes, the look the address names draws
  await until("the fake's look to draw", async () => (await differing(three, await drawn(page))) > 0.01, 20_000);
  dropping = false;
  const words = (await aboutView(page).allInnerTexts()).join(" ");
  if (/Couldn't read the profiles/.test(words) || (await profileSelect(page).innerText()).trim() !== "Fake look") {
    throw new Error(`after the profiles came: ${JSON.stringify(words)}`);
  }
  ok(`with the profiles' list unreachable, ?profile=fake draws Three.js with "Couldn't read the profiles: The Spiffa server isn't reachable." under the canvas, reads the list again (${asked} times), and draws the fake's look once it comes`);
}

async function buildStates() {
  // the fake profile's folder (derivetest.WriteFakeProfile), registered twice with no build: one whose build fails
  // as npm does without a network, one whose build sleeps a minute before it builds
  const folder = join(server.files, "fake-folder");
  run("go", ["run", "./internal/derive/derivetest/fakeprofile", folder], { cwd: SPIFFA });
  const register = (id, title, env) =>
    addProfile(server, id, { form: "folder", path: folder, build: ["env", env, "node", "build.mjs", "--copy", "{copy}"], args: { copy: "main" }, out: "out", entry: "entry.js", title });
  register("broken", "Broken look", "FAKE_BUILD_FAIL=1");
  register("slow", "Slow look", `FAKE_BUILD_SLEEP=${join(server.home, "slow-build.pids")}`);
  await review(page, "/a/figure/v/1");
  const three = await drawn(page);
  const inThree = async (what) => {
    const share = await differing(three, await drawn(page));
    if (share > 0.001) throw new Error(`${what}: the canvas does not draw Three.js (${(share * 100).toFixed(2)} % of the pixels differ)`);
  };

  // a failed build: the danger Alert while the canvas draws Three.js, its log, and Use Three.js
  const queued = await server.owner("POST", "/api/profiles/broken/builds", {});
  await until("the broken build to fail", async () => (await server.owner("GET", `/api/profiles/broken/builds/${queued.id}`)).state === "failed", 60_000);
  await review(page, "/a/figure/v/1?profile=broken");
  const failed = buildAlert(page, "Couldn't build the Broken look (copy main)");
  await failed.waitFor({ timeout: 10_000 });
  await inThree("a failed build");
  if (!(await toolbar(page).getByText("Failed", { exact: true }).count())) throw new Error("no Failed chip beside the Profile select");
  await shots(page, "viewer-build-failed");
  await failed.getByRole("button", { name: "Show log" }).click();
  const log = page.getByRole("dialog", { name: "The build's log" });
  await log.getByText(/npm ERR! network/).waitFor({ timeout: 10_000 });
  // the Modal at rest, once it has faded in
  await sleep(500);
  await shot(page, "viewer-build-log-1440-dark");
  await page.keyboard.press("Escape");
  await log.waitFor({ state: "detached", timeout: 5000 });
  await failed.getByRole("button", { name: "Use Three.js" }).click();
  await failed.waitFor({ state: "detached", timeout: 5000 });
  if (query(page).profile !== "three") throw new Error(`Use Three.js: ${page.url()}`);
  ok('a failed build: the danger Alert "Couldn\'t build the Broken look (copy main)" and a Failed chip while the canvas draws Three.js; Show log shows "npm ERR! network"; Use Three.js sets profile=three');

  // no build: the accent Alert with Build, which queues one and shows it building, from the server after a reload too,
  // while the canvas draws Three.js
  await review(page, "/a/figure/v/1?profile=slow");
  const none = buildAlert(page, "The Slow look has no build yet");
  await none.waitFor({ timeout: 10_000 });
  await inThree("no build");
  await shots(page, "viewer-build-none");
  await none.getByRole("button", { name: "Build" }).click();
  const building = buildAlert(page, "Building the Slow look (copy main)");
  await building.waitFor({ timeout: 5000 });
  if (!(await toolbar(page).getByText("Building", { exact: true }).count())) throw new Error("no Building chip beside the Profile select");
  const [slow] = await server.owner("GET", "/api/profiles/slow/builds?limit=1");
  if (!["queued", "running"].includes(slow?.state)) throw new Error(`the build Build asked for: ${JSON.stringify(slow)}`);
  await page.reload();
  await building.waitFor({ timeout: 10_000 });
  await inThree("a build being made");
  await shots(page, "viewer-build-building");
  ok('no build: "The Slow look has no build yet" with Build, which queues one: "Building the Slow look (copy main)" with a Building chip, after a reload too, while the canvas draws Three.js');
}

// with 2 panels that draw one build of a look, Settings are both panels': Tint Red tints panel B (v2) as it does panel
// A, and a reload keeps it in both; choosing another look for panel A puts B back in its look's own settings
async function settingsEveryPanel() {
  // the panels' pictures with the page at its top, where the sticky header covers neither
  const shots = async () => {
    await page.evaluate(() => scrollTo(0, 0));
    return Promise.all(["A", "B"].map((label) => panelShot(page, label)));
  };
  const tinted = async (plain, what) => {
    const now = await shots();
    const shares = await Promise.all(now.map((png, i) => differing(plain[i], png)));
    if (!shares.every((share) => share > 0.02)) throw new Error(`${what}: ${shares.map((s) => `${(s * 100).toFixed(2)} %`).join(" and ")} of A's and B's pixels changed (${page.url()})`);
    return shares;
  };
  // the pointer off the panels, whose headers' buttons it would light
  await page.mouse.move(0, 0);
  await review(page, "/a/figure/v/1?panels=2&profile=fake&p2=figure~2~model~fake");
  await panelsDrawn(page, ["A", "B"], "2 panels of the fake");
  const plain = await shots();
  await settingsButton(page).click();
  const popover = page.getByRole("dialog", { name: "Settings" });
  await popover.waitFor({ timeout: 5000 });
  await popover.getByRole("button", { name: /Tint$/ }).click();
  await page.getByRole("option", { name: "Red", exact: true }).click();
  await page.getByRole("listbox", { name: "Tint" }).waitFor({ state: "detached", timeout: 5000 });
  await page.keyboard.press("Escape");
  await popover.waitFor({ state: "hidden", timeout: 5000 });
  await page.mouse.move(0, 0);
  await drawn(page);
  if (JSON.stringify(settingsInAddress(page)) !== JSON.stringify({ tint: "red" })) throw new Error(`Tint Red with 2 panels: ${page.url()}`);
  const red = await tinted(plain, "Tint Red with 2 panels of the fake");
  await page.reload();
  await panelsDrawn(page, ["A", "B"], "2 panels of the fake in red, after a reload");
  await tinted(plain, "Tint Red with 2 panels of the fake, after a reload");
  // panel A in Three.js: B, still the fake, draws its own settings again
  await chooseLook(page, "Three.js");
  await page.mouse.move(0, 0);
  let back;
  await until(
    "panel B to draw the fake untinted",
    async () => {
      await drawn(page);
      back = await differing(plain[1], (await shots())[1]);
      return back < 0.01;
    },
    20_000,
  ).catch((e) => {
    throw new Error(`${e.message}: ${(back * 100).toFixed(2)} % of B's pixels differ from the fake's own settings`);
  });
  if ("ps" in query(page)) throw new Error(`Three.js for panel A: ${page.url()}`);
  ok(`with 2 panels of the fake's build, Tint Red tints both (${red.map((s) => `${(s * 100).toFixed(1)} %`).join(" and ")} of A's and B's pixels changed), and a reload keeps both red; Three.js for panel A drops ps and puts B back in the fake's own settings`);
}

// on the phone, 2 panels of the figure's own look (the fake, a look with renderFrame) share one canvas with its post
// pass off; Three.js chosen for panel A in Profile parts them: B, still the fake, draws it alone with its post pass, p1
// names panel A's look, and a reload draws them so again
async function phoneLookChange() {
  const own = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const p = await newPage({ context: own });
  await server.owner("PUT", "/api/assets/figure/-/profile", { profile: "fake" });
  try {
    await review(p, "/a/figure/v/1");
    await drawn(p, "the figure in its own look, the fake, at 390 px");
    await panelsGroup(p).getByRole("radio", { name: "2 panels" }).or(panelsGroup(p).getByRole("button", { name: "2 panels" })).click();
    await p.waitForFunction(() => document.querySelector('[role="application"]')?.dataset.panels === "2");
    await panelsDrawn(p, ["A", "B"], "2 panels of the figure's own look at 390 px");
    const two = await phoneLook(p);
    if (two.renderers !== 1 || two.shared !== 1 || !two.words.includes(`A: ${POST_OFF}`) || !two.words.includes(`B: ${POST_OFF}`)) {
      throw new Error(`2 panels of the figure's own look at 390 px: ${JSON.stringify(two)}`);
    }
    // A in Three.js, B in the fake alone: two renderers, no shared canvas, no words of the post pass off
    const apart = (look) => look.renderers === 2 && look.panels === 2 && look.shared === 0 && !look.words.includes(POST_OFF);
    let last;
    await chooseLook(p, "Three.js");
    await until("panel B to draw the fake alone", async () => apart((last = await phoneLook(p))), 20_000).catch((e) => {
      throw new Error(`${e.message}: ${JSON.stringify(last)}`);
    });
    const { profile, p1, p2 } = query(p);
    if (profile !== "three" || p1 !== "figure~1~model~three" || p2 !== "figure~1~model~fake") throw new Error(`Three.js for panel A at 390 px: ${p.url()}`);
    await p.reload();
    await panelsDrawn(p, ["A", "B"], "Three.js beside the fake at 390 px, after a reload");
    await until("panel B to draw the fake alone after a reload", async () => apart((last = await phoneLook(p))), 20_000).catch((e) => {
      throw new Error(`${e.message}: ${JSON.stringify(last)}`);
    });
    // an address whose p1 names another look than its profile: panel A draws the profile's, and pairs by it
    await review(p, "/a/figure/v/1?panels=2&profile=three&p1=figure~1~model~fake&p2=figure~1~model~fake");
    await panelsDrawn(p, ["A", "B"], "p1 in the fake beside profile=three at 390 px");
    await until("panel B to draw the fake alone beside profile=three", async () => apart((last = await phoneLook(p))), 20_000).catch((e) => {
      throw new Error(`${e.message}: ${JSON.stringify(last)}`);
    });
  } finally {
    await server.owner("PUT", "/api/assets/figure/-/profile", { profile: null });
    await own.close();
  }
  ok("at 390 px, 2 panels of the figure's own look share one canvas with the post pass off; Three.js for panel A parts them (2 renderers, no shared canvas, no words), p1 names Three.js, and a reload draws them apart again, as does an address whose p1 names the fake beside profile=three");
}

// the Profile select's cases, in order (buildStates registers profiles the Profile select then lists)
async function profileCases() {
  await profileSwitch();
  await settingsPopover();
  await profilePopover();
  await useAsDefault();
  await unreadProfiles();
  await buildStates();
  await settingsEveryPanel();
  await phoneLookChange();
}

// with more than one panel, the toolbar's LOD, As in the game, Section and Turntable reach every panel (through the one
// camera rig for the turntable); the game's line is panel A's
async function everyPanel() {
  const shots = () => Promise.all(["A", "B"].map((label) => panelShot(page, label)));
  const changed = async (before, what, check) => {
    const after = await shots();
    for (const [i, label] of ["A", "B"].entries()) {
      const result = await check(before[i], after[i]);
      if (!result.ok) throw new Error(`${what}, panel ${label}: ${JSON.stringify(result)} (${page.url()})`);
    }
    return after;
  };
  const differs = async (a, b) => {
    const share = await differing(a, b);
    return { ok: share > 0.005, share };
  };

  // LOD Far sets both panels' file
  await review(page, "/a/figure/v/1?panels=2&p2=figure~1~model~three");
  await panelsDrawn(page, ["A", "B"], "2 panels of figure v1");
  let before = await shots();
  await chooseLod(page, "Far");
  await panelsDrawn(page, ["A", "B"], "2 panels, LOD Far");
  const { role, p1, p2 } = query(page);
  if (role !== "lod:far" || p1 !== "figure~1~lod:far~three" || p2 !== "figure~1~lod:far~three") throw new Error(`LOD Far with 2 panels: ${page.url()}`);
  await panelBox(page, "B").getByRole("button", { name: "Panel B LOD and look: lod:far · Three.js" }).waitFor({ timeout: 5000 });
  await changed(before, "LOD Far", differs);
  await chooseLod(page, "Model");
  await panelsDrawn(page, ["A", "B"], "2 panels, LOD Model");

  // Section X from behind the figure cuts its left half (+X) away in both panels, and leaves the right half
  const behind = "0.000,0.850,-5.000,0.000,0.850,0.035,28.000";
  await review(page, `/a/figure/v/1?panels=2&p2=figure~1~model~three&cam=${behind}`);
  await panelsDrawn(page, ["A", "B"], "2 panels from behind");
  before = await shots();
  await sectionButton(page).click();
  await page.getByRole("radio", { name: "X" }).click();
  await page.keyboard.press("Escape");
  await drawn(page);
  await changed(before, "Section X", async (a, b) => {
    const share = await sides(a, b, 0.5);
    return { ok: share.left > 0.02 && share.right < 0.01, share };
  });

  // the turntable turns both
  await review(page, "/a/figure/v/1?panels=2&p2=figure~1~model~three");
  await panelsDrawn(page, ["A", "B"], "2 panels");
  await turntableButton(page).click();
  before = await shots();
  await sleep(500);
  await changed(before, "Turntable", differs);
  await turntableButton(page).click();

  // As in the game with the fake profile in both: at 12 m both draw the far file, and the line is panel A's
  await review(page, `/a/figure/v/1?panels=2&profile=${FAKE}&d=12`);
  await panelsDrawn(page, ["A", "B"], "2 panels of the fake look at 12 m");
  before = await shots();
  await lodSelect(page).click();
  await gameSwitch(page).click();
  await page.keyboard.press("Escape");
  await aboutView(page).getByText("A: The game draws Far at this distance (Far from 10.0 m)").waitFor({ timeout: 10_000 });
  await panelsDrawn(page, ["A", "B"], "2 panels as in the game");
  const words = await aboutView(page).innerText();
  if (query(page).lod !== "game" || /B: The game draws/.test(words)) throw new Error(`As in the game with 2 panels: ${page.url()}, the words ${JSON.stringify(words)}`);
  await changed(before, "As in the game at 12 m", differs);
  ok("with 2 panels the toolbar's LOD sets both panels' file (role, p1 and p2), Section cuts both, the Turntable turns both, and As in the game draws the far file in both at 12 m, with panel A's line");
}

// below 640 px Section and the Turntable leave the toolbar for its More menu, which holds them in ui-spec's order with
// Notes; LOD and Profile stay in the toolbar
async function narrowMore() {
  const own = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const p = await newPage({ context: own });
  try {
    await review(p, "/a/figure/v/1");
    await drawn(p, "the figure at 390 px");
    const more = toolbar(p).getByRole("button", { name: "More" });
    const inBar = { section: await sectionButton(p).count(), turntable: await turntableButton(p).count(), lod: await lodSelect(p).count() };
    if (inBar.section || inBar.turntable || !inBar.lod || !(await p.getByRole("button", { name: /Profile$/ }).count())) {
      throw new Error(`the toolbar at 390 px: ${JSON.stringify(inBar)}`);
    }
    const menu = p.getByRole("menu", { name: "More" });
    await more.click();
    const items = (await menu.getByRole("menuitem").or(menu.getByRole("menuitemcheckbox")).allInnerTexts()).map((t) => t.trim());
    if (items.join() !== "Section,Show,Lineup,Stand,Turntable,Notes") throw new Error(`the More menu at 390 px: ${JSON.stringify(items)}`);
    await menu.getByRole("menuitemcheckbox", { name: "Turntable" }).click();
    await p.waitForFunction(() => new URLSearchParams(location.search).get("turn") === "1", null, { timeout: 5000 });
    await menu.getByRole("menuitemcheckbox", { name: "Turntable", checked: true }).click();
    await p.waitForFunction(() => !new URLSearchParams(location.search).has("turn"), null, { timeout: 5000 });
    await p.keyboard.press("Escape");
    await more.click();
    await menu.getByRole("menuitem", { name: "Section" }).click();
    const dialog = p.getByRole("dialog", { name: "Section" });
    await dialog.getByRole("radio", { name: "X" }).click();
    await p.waitForFunction(() => new URLSearchParams(location.search).get("cut") === "x:0.000:caps", null, { timeout: 5000 });
    await p.evaluate(() => scrollTo(0, 0));
    await sleep(300);
    await shot(p, "viewer-more-section-390-dark");
    await p.keyboard.press("Escape");
    await dialog.waitFor({ state: "hidden", timeout: 5000 });
    await more.click();
    await menu.getByRole("menuitem", { name: "Section X" }).waitFor({ timeout: 5000 });
    await p.keyboard.press("Escape");
  } finally {
    await own.close();
  }
  ok("at 390 px Section, Show and the Turntable are in the toolbar's More menu (Section, Show, Turntable, Notes), LOD and Profile stay in the toolbar; Turntable there sets and drops turn=1, and Section opens its popover, whose X sets cut=x:0.000:caps");
}

// the cases of LOD, distance, sections and turntable, in order
async function lodCases() {
  await lodPicker();
  await viewingDistance();
  await asInTheGame();
  await sections();
  await sectionOnClay();
  await turntable();
  await everyPanel();
  await narrowMore();
}

// the cases of stats, the UV layout and light copies, in order (lightCopies restarts the server, so it comes last)
async function statsCases() {
  await stats();
  await uvLayout();
  await lightCopies();
}

// ---- 1-4 panels on one camera, renderers shared or per panel, wipe, A/B flip and ghost

// a panel's box (A-D), the toolbar's Panels and Compare groups, the stage's renderer count, and a picture of a panel
const panelBox = (p, label) => viewerBox(p).locator(`[data-panel="${label}"]`);
const panelsGroup = (p) => toolbar(p).getByRole("radiogroup", { name: "Panels" }).or(toolbar(p).getByRole("group", { name: "Panels" }));
const compareGroup = (p) => toolbar(p).getByRole("radiogroup", { name: "Compare" }).or(toolbar(p).getByRole("group", { name: "Compare" }));
const renderersOf = async (p) => Number(await viewerBox(p).getAttribute("data-renderers"));
const panelShot = (p, label) => panelBox(p, label).screenshot();

// where the model shows in a panel's picture: the box of the pixels well off the background (the colour at the middle
// of its left edge), below the panel's header and inside its rounded corners
async function modelBox(png) {
  const { data, info } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  const { width, height } = info;
  const at = (x, y) => (y * width + x) * 4;
  const ground = at(16, Math.round(height / 2));
  const box = { left: width, right: -1, top: height, bottom: -1 };
  for (let y = 64; y < height - 24; y++) {
    for (let x = 16; x < width - 16; x++) {
      const i = at(x, y);
      if (Math.abs(data[i] - data[ground]) + Math.abs(data[i + 1] - data[ground + 1]) + Math.abs(data[i + 2] - data[ground + 2]) < 48) continue;
      Object.assign(box, { left: Math.min(box.left, x), right: Math.max(box.right, x), top: Math.min(box.top, y), bottom: Math.max(box.bottom, y) });
    }
  }
  return box;
}
// how far two boxes' sides are apart at most, in pixels
const boxApart = (a, b) => Math.max(...["left", "right", "top", "bottom"].map((side) => Math.abs(a[side] - b[side])));

// each panel draws its own view: the model shows in the middle of its picture (side by side, not stacked by a compare
// mode)
async function panelsDrawn(p, labels, what) {
  await drawn(p, what);
  for (const label of labels) {
    const png = await panelShot(p, label);
    const [{ width }, box] = [await sharp(png).metadata(), await modelBox(png)];
    const middle = (box.left + box.right) / 2;
    if (box.right < box.left || Math.abs(middle - width / 2) > width * 0.2) throw new Error(`${what}: panel ${label} shows its model at ${JSON.stringify(box)}, ${width} px wide`);
  }
}

// how far apart the columns of two same-size pictures are, left and right of column `at` (a fraction of the width),
// leaving out `margin` pixels on each side of it and the bands at the top and bottom where the panels' headers and the
// A/B flip's Chip show: the share of differing pixels on each side
async function sides(a, b, at, margin = 6, band = 60) {
  const [x, y] = await Promise.all([a, b].map((png) => sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true })));
  const { width, height } = x.info;
  const line = Math.round(at * width);
  const counts = { left: [0, 0], right: [0, 0] };
  for (let row = band; row < height - band; row++) {
    for (let col = 0; col < width; col++) {
      if (Math.abs(col - line) <= margin) continue;
      const i = (row * width + col) * 4;
      let d = 0;
      for (let c = 0; c < 4; c++) d = Math.max(d, Math.abs(x.data[i + c] - y.data[i + c]));
      const side = counts[col < line ? "left" : "right"];
      side[1]++;
      if (d > 8) side[0]++;
    }
  }
  return { left: counts.left[0] / counts.left[1], right: counts.right[0] / counts.right[1] };
}

async function twoPanels() {
  await review(page, "/a/figure/v/1?panels=2&p2=figure~2~model~three");
  const asked = await page.evaluate(() => performance.getEntriesByType("resource").map((e) => new URL(e.name).pathname));
  await panelsDrawn(page, ["A", "B"], "2 panels");
  const loaded = await page.evaluate(() => performance.getEntriesByType("resource").map((e) => new URL(e.name).pathname));
  const sourceOf = (label) => panelBox(page, label).locator('[data-slot="select-trigger"]').innerText();
  const sources = [await sourceOf("A"), await sourceOf("B")];
  const [a, b] = await Promise.all([panelBox(page, "A").boundingBox(), panelBox(page, "B").boundingBox()]);
  if (
    !loaded.includes(`/api/blobs/${files.v1.model.hash}`) ||
    !loaded.includes(`/api/blobs/${files.v2.model.hash}`) ||
    !/v1/.test(sources[0]) ||
    !/v2/.test(sources[1]) ||
    !(Math.abs(a.y - b.y) < 1 && b.x > a.x + a.width - 1)
  ) {
    throw new Error(`2 panels: sources ${JSON.stringify(sources)}, boxes ${JSON.stringify([a, b])}, ${asked.length} → ${loaded.length} requests`);
  }
  ok("?panels=2&p2=figure~2~model~three: A shows v1 and B v2, side by side, each with its source");
}

async function oneCamera() {
  // two panels of one version: with one camera, the model sits in the same place in both
  await review(page, "/a/figure/v/1?panels=2");
  await panelsDrawn(page, ["A", "B"], "2 panels of v1");
  const before = await Promise.all(["A", "B"].map(async (label) => modelBox(await panelShot(page, label))));
  const b = await panelBox(page, "B").boundingBox();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2 + 120, b.y + b.height / 2 + 30, { steps: 10 });
  await page.mouse.up();
  await restingCam(page);
  await drawn(page);
  const after = await Promise.all(["A", "B"].map(async (label) => modelBox(await panelShot(page, label))));
  // B's box may start between two pixels, so its picture may land a pixel off A's
  const moved = [0, 1].map((i) => boxApart(before[i], after[i]));
  const apart = [boxApart(...before), boxApart(...after)];
  if (!(moved[0] > 4 && moved[1] > 4) || apart.some((px) => px > 1)) {
    throw new Error(`one camera: the drag moved A's model by ${moved[0]} px and B's by ${moved[1]} px; they sit ${apart.join(" and ")} px apart before and after: ${JSON.stringify({ before, after })}`);
  }
  ok(`orbiting panel B turns both (their models moved ${moved[0]} and ${moved[1]} px) and the models sit in the same place in both, before and after: one camera`);
}

async function fourPanels() {
  await review(page, "/a/figure/v/1?panels=4");
  await panelsDrawn(page, ["A", "B", "C", "D"], "4 panels");
  const boxes = await Promise.all(["A", "B", "C", "D"].map((label) => panelBox(page, label).boundingBox()));
  const grid = Math.abs(boxes[0].y - boxes[1].y) < 1 && Math.abs(boxes[2].y - boxes[3].y) < 1 && boxes[2].y > boxes[0].y + boxes[0].height - 1 && Math.abs(boxes[0].x - boxes[2].x) < 1;
  const side = await page.locator('aside[aria-label="Details"]').boundingBox();
  const viewer = await viewerBox(page).boundingBox();
  const pressed = await panelsGroup(page).locator('[aria-checked="true"], [aria-pressed="true"]').innerText();
  if (!grid || (side && side.x > viewer.x + viewer.width - 1) || pressed.trim() !== "4") {
    throw new Error(`4 panels: ${JSON.stringify(boxes)}, Details ${JSON.stringify(side)}, Panels shows ${pressed}`);
  }
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "viewer-panels-4-1440-dark");
  ok("?panels=4 at 1440: four panels in 2 × 2, each drawn, with no right column beside them; Panels shows 4");
}

// the words of the post pass turned off on the phone (viewer/renderers.js POST_OFF)
const POST_OFF = "On the phone the panels share one canvas: the look's post pass is off";

// how a phone page draws the fake profile now: the renderers and panels, the scissored canvases over the panels
// (renderers.js), the words under the view, and how many times a capture called the look's renderFrame
async function phoneLook(p) {
  await p.evaluate(() => (window.__fakeFrames = 0));
  await capture(p);
  return {
    renderers: await renderersOf(p),
    panels: Number(await viewerBox(p).getAttribute("data-panels")),
    shared: await viewerBox(p).locator(':scope > canvas[aria-hidden="true"]').count(),
    words: (await p.getByRole("list", { name: "About this view" }).count()) ? await p.getByRole("list", { name: "About this view" }).innerText() : "",
    frames: await p.evaluate(() => window.__fakeFrames),
  };
}

async function phonePanels() {
  const own = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const p = await newPage({ context: own });
  try {
    await review(p, "/a/figure/v/1?panels=4");
    await panelsDrawn(p, ["A", "B"], "at 390 px");
    const offered = (await panelsGroup(p).getByRole("radio").or(panelsGroup(p).getByRole("button")).allInnerTexts()).map((t) => t.trim());
    const shown = await viewerBox(p).locator("[data-panel]").count();
    if (offered.join(",") !== "1,2" || shown !== 2) throw new Error(`at 390 px Panels offers ${offered}, ${shown} panels show`);
    await viewerBox(p).scrollIntoViewIfNeeded();
    await shot(p, "viewer-panels-390-dark");
    // one panel of a game look on the phone shares nothing: the whole look, its post pass through renderFrame; a second
    // panel of it reopens A, and both share one canvas with the post pass off; back to one panel, A has it again
    const panelsButton = (n) => panelsGroup(p).getByRole("radio", { name: n }).or(panelsGroup(p).getByRole("button", { name: n }));
    const phases = [];
    await review(p, `/a/figure/v/1?profile=${FAKE}`);
    await drawn(p, "the fake profile alone at 390 px");
    phases.push(["alone", await phoneLook(p)]);
    await panelsButton("2 panels").click();
    await p.waitForFunction(() => document.querySelector('[role="application"]')?.dataset.panels === "2");
    await panelsDrawn(p, ["A", "B"], "the fake profile's second panel at 390 px");
    phases.push(["two", await phoneLook(p)]);
    await panelsButton("1 panel").click();
    await p.waitForFunction(() => document.querySelector('[role="application"]')?.dataset.panels === "1");
    await drawn(p, "the fake profile back to one panel at 390 px");
    phases.push(["back", await phoneLook(p)]);
    const [alone, two, back] = phases.map(([, look]) => look);
    const whole = (look) => look.renderers === 1 && look.panels === 1 && look.shared === 0 && !look.words.includes(POST_OFF) && look.frames > 0;
    const sharing = two.renderers === 1 && two.panels === 2 && two.shared === 1 && two.words.includes(`A: ${POST_OFF}`) && two.words.includes(`B: ${POST_OFF}`) && two.frames === 0;
    if (!whole(alone) || !sharing || !whole(back)) throw new Error(`the fake profile at 390 px: ${JSON.stringify(Object.fromEntries(phases))}`);
    // on the phone a game look's panels share one canvas with its post pass off, so it holds the look's paint once
    await review(p, `/a/figure/v/1?panels=2&profile=${FAKE}`);
    await panelsDrawn(p, ["A", "B"], "the fake profile at 390 px");
    const notes = await p.getByRole("list", { name: "About this view" }).innerText();
    const renderers = await renderersOf(p);
    if (renderers !== 1 || !notes.includes(`A: ${POST_OFF}`)) {
      throw new Error(`the fake profile at 390 px: ${renderers} renderers, the words ${JSON.stringify(notes)}`);
    }
  } finally {
    await own.close();
  }
  ok(
    "at 390 px Panels offers 1-2, and ?panels=4 shows 2 panels; the fake profile alone draws its whole look (renderFrame, no shared canvas, no words); its 2 panels share one renderer, its post pass off, and say so; back to 1 panel, the whole look again",
  );
}

// a game look that animates (its stage ticks) in 2 panels on one scissored canvas at 390 px: the group's one
// requestAnimationFrame draws each panel once a display frame, so no stage ticks twice in one. The display frames are
// the test's own from the moment it starts them, every 100 ms, as on a device whose frames take far less than a display
// frame: each runs the callbacks asked for before it, one after another with what they started let run in between, as
// a browser does
async function phoneTicks() {
  const own = await browser.newContext({ viewport: { width: 390, height: 844 } });
  await own.addInitScript(() => {
    globalThis.__fakeAnimate = true;
    const [raf, caf] = [window.requestAnimationFrame.bind(window), window.cancelAnimationFrame.bind(window)];
    // the frames' start times, the callbacks asked for, and their ids, above the browser's own
    window.__frameStarts = [];
    let asked = [];
    let next = 1e9;
    window.__driveFrames = () => {
      setInterval(async function frame() {
        if (frame.busy) return;
        frame.busy = true;
        const now = asked;
        asked = [];
        const t = performance.now();
        window.__frameStarts.push(t);
        for (const [, callback] of now) {
          callback(t);
          await new Promise((resolve) => setTimeout(resolve));
        }
        frame.busy = false;
      }, 100);
    };
    window.requestAnimationFrame = (callback) => {
      if (!window.__frameStarts.length) return raf(callback);
      asked.push([++next, callback]);
      return next;
    };
    window.cancelAnimationFrame = (id) => (id > 1e9 ? (asked = asked.filter(([x]) => x !== id)) : caf(id));
  });
  const p = await newPage({ context: own });
  try {
    await review(p, `/a/figure/v/1?panels=2&profile=${FAKE}`);
    await panelsDrawn(p, ["A", "B"], "a ticking look's 2 panels at 390 px");
    if ((await renderersOf(p)) !== 1) throw new Error(`a ticking look's 2 panels at 390 px draw with ${await renderersOf(p)} renderers`);
    const { ticks, starts } = await p.evaluate(async () => {
      window.__driveFrames();
      // a frame for every loop to move over to the test's frames
      await new Promise((resolve) => setTimeout(resolve, 500));
      window.__fakeTicks = [];
      const from = window.__frameStarts.length;
      await new Promise((resolve) => setTimeout(resolve, 2000));
      return { ticks: window.__fakeTicks, starts: window.__frameStarts.slice(from) };
    });
    // each tick's display frame: the last that started before it
    const frameOf = (at) => starts.filter((start) => start <= at).length;
    const byStage = new Map();
    for (const [stage, at] of ticks) byStage.set(stage, [...(byStage.get(stage) ?? []), frameOf(at)]);
    const counts = [...byStage].map(([stage, frames]) => ({ stage, ticks: frames.length, twice: frames.length - new Set(frames).size }));
    if (counts.length !== 2 || counts.some((c) => c.ticks < 5 || c.twice > 0)) throw new Error(`a ticking look's 2 panels at 390 px, ${starts.length} frames in 2 s: ${JSON.stringify(counts)}`);
    ok(`a ticking look's 2 panels on one canvas at 390 px draw once a display frame each: ${counts.map((c) => c.ticks).join(" and ")} ticks in ${starts.length} frames, none twice in one`);
  } finally {
    await own.close();
  }
}

async function rendererCounts() {
  const counts = {};
  for (const [name, profile, expected] of [
    ["Three.js", null, 3],
    ["the fake profile", FAKE, 3],
    ["factory-min", FACTORY_MIN, 1],
  ]) {
    const p = await newPage();
    try {
      await review(p, `/a/figure/v/1?panels=3${profile ? `&profile=${profile}` : ""}`);
      await panelsDrawn(p, ["A", "B", "C"], `3 panels, ${name}`);
      counts[name] = await renderersOf(p);
      if (counts[name] !== expected) throw new Error(`3 panels, ${name}: ${counts[name]} renderers, not ${expected}`);
    } finally {
      await p.close();
    }
  }
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok(`3 panels on WebGL2 all draw with no console error: ${Object.entries(counts).map(([name, n]) => `${name} ${n} renderer${n === 1 ? "" : "s"}`).join(", ")}`);
}

// figure v1 in A and its lod:far (box.glb) in B, which look nothing alike
const BOX_IN_B = "/a/figure/v/1?panels=2&p2=figure~1~lod:far~three";

// Wipe at 25 %, in Three.js (a canvas per panel, B's clipped over A's) and in factory-min (one scissored canvas, the
// clips the panels' scissor rectangles), against each panel shown alone by A/B flip
async function wipe() {
  const looks = [];
  for (const [name, profile] of [
    ["Three.js", null],
    ["factory-min", FACTORY_MIN],
  ]) {
    const address = profile ? `/a/figure/v/1?panels=2&profile=${profile}&p2=figure~1~lod:far~${profile}` : BOX_IN_B;
    await review(page, `${address}&cmp=flip`);
    await drawn(page);
    const a = await viewerBox(page).screenshot();
    await viewerBox(page).focus();
    await page.keyboard.press("Space");
    await viewerBox(page).locator("[data-flip]", { hasText: "B" }).waitFor();
    await drawn(page);
    const b = await viewerBox(page).screenshot();
    await compareGroup(page).getByText("Wipe", { exact: true }).click();
    await drawn(page);
    const handle = viewerBox(page).getByRole("slider", { name: "Wipe" });
    await handle.focus();
    for (let i = 0; i < 5; i++) await page.keyboard.press("ArrowLeft");
    await page.waitForFunction(() => document.querySelector('[role="slider"][aria-label="Wipe"]')?.getAttribute("aria-valuenow") === "25");
    await drawn(page);
    const wiped = await viewerBox(page).screenshot();
    const fromA = await sides(wiped, a, 0.25);
    const fromB = await sides(wiped, b, 0.25);
    const renderers = await renderersOf(page);
    if (query(page).cmp !== "wipe" || fromA.left > 0.01 || fromB.right > 0.01 || !(fromA.right > 0.01) || !(fromB.left > 0.01) || renderers !== (profile ? 1 : 2)) {
      throw new Error(`${name}, Wipe at 25 %: ${page.url()}, ${renderers} renderers, against A ${JSON.stringify(fromA)}, against B ${JSON.stringify(fromB)}`);
    }
    if (!profile) {
      await page.evaluate(() => scrollTo(0, 0));
      await shot(page, "viewer-wipe-1440-dark");
    }
    looks.push(`${name} (${renderers} renderer${renderers === 1 ? "" : "s"})`);
  }
  ok(`Wipe at 25 % (← from the divider's 50 %): A left of the divider, B right of it (B's canvas clipped by inset(0 0 0 25%)), in ${looks.join(" and ")}`);
}

async function flip() {
  await review(page, `${BOX_IN_B}&cmp=flip`);
  await drawn(page);
  const which = () => viewerBox(page).locator("[data-flip]").innerText();
  const a = await viewerBox(page).screenshot();
  if ((await which()).trim() !== "A") throw new Error(`A/B flip starts on ${await which()}`);
  await viewerBox(page).focus();
  await page.keyboard.press("Space");
  await drawn(page);
  const b = await viewerBox(page).screenshot();
  const shownB = (await which()).trim();
  await page.keyboard.press("Space");
  await drawn(page);
  const back = await viewerBox(page).screenshot();
  if (shownB !== "B" || (await which()).trim() !== "A" || !((await differing(a, b)) > 0.01) || (await differing(a, back)) > 0.002) {
    throw new Error(`A/B flip: Space showed ${shownB}, then ${await which()}`);
  }
  ok('A/B flip shows one panel at a time with an accent Chip "A" or "B", and Space switches between them');
}

// pixels of the kit's ghost colour, an accent blue (render/kit.js GHOST, 0x4f8cff at 0.6): blue well over red and green
async function ghostPixels(png) {
  const { data } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  let n = 0;
  for (let i = 0; i < data.length; i += 4) if (data[i + 2] > 120 && data[i + 2] > data[i] + 60 && data[i + 2] > data[i + 1] + 25) n++;
  return n;
}

async function ghost() {
  await review(page, `${BOX_IN_B}&cmp=flip`);
  await drawn(page);
  const a = await viewerBox(page).screenshot();
  await compareGroup(page).getByText("Ghost", { exact: true }).click();
  await drawn(page);
  const ghosted = await viewerBox(page).screenshot();
  const [before, after] = [await ghostPixels(a), await ghostPixels(ghosted)];
  if (query(page).cmp !== "ghost" || !(after > before + 200)) throw new Error(`Ghost: ${page.url()}, ${before} → ${after} accent pixels`);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "viewer-ghost-1440-dark");
  ok(`Ghost draws B (box.glb) as an accent wireframe in A's look: ${before} → ${after} accent-blue pixels`);
}

async function comparePopover() {
  await review(page, "/a/figure/v/2");
  await drawn(page);
  await page.getByRole("button", { name: "Compare" }).click();
  await page.getByRole("option", { name: /^v1/ }).click();
  await page.getByText("Comparing with v1").waitFor();
  await panelsDrawn(page, ["A", "B"], "Compare with v1");
  const q = query(page);
  if (q.p2 !== "figure~1~model~three" || q.panels !== "2" || "vs" in q) throw new Error(`Compare with v1: ${page.url()}`);
  await page.getByRole("button", { name: "Stop comparing" }).click();
  await drawn(page);
  if ("p2" in query(page) || "panels" in query(page) || (await viewerBox(page).locator("[data-panel]").count()) !== 1) throw new Error(`Stop comparing: ${page.url()}`);
  ok('the Compare popover\'s v1 opens it as panel B (p2=figure~1~model~three, panels=2) with "Comparing with v1"; Stop comparing drops p2 and leaves one panel');
}

async function oldVs() {
  await review(page, "/a/figure/v/2?vs=1");
  await panelsDrawn(page, ["A", "B"], "?vs=1");
  const q = query(page);
  if (q.p2 !== "figure~1~model~three" || q.panels !== "2" || "vs" in q || !(await page.getByText("Comparing with v1").count())) throw new Error(`?vs=1: ${page.url()}`);
  ok("an old ?vs=1 address opens 2 panels and is written p2=figure~1~model~three, panels=2, without vs");
}

async function panelsReload() {
  await review(page, `${BOX_IN_B}&cmp=wipe`);
  await drawn(page);
  const before = query(page);
  await page.reload();
  await drawn(page, "after a reload");
  const after = query(page);
  const loaded = await page.evaluate(() => performance.getEntriesByType("resource").map((e) => new URL(e.name).pathname));
  const keys = ["panels", "cmp", "p1", "p2"];
  if (keys.some((k) => !before[k] || before[k] !== after[k]) || after.p2 !== "figure~1~lod:far~three" || !loaded.includes(`/api/blobs/${files.v1["lod:far"].hash}`)) {
    throw new Error(`a reload: ${JSON.stringify(before)} → ${JSON.stringify(after)}`);
  }
  ok(`a reload keeps panels, cmp, p1 and p2; p2=figure~1~lod:far~three round-trips and loads box.glb`);
}

// spiffaViewer.ready() asked the moment the viewer puts spiffaViewer on the page in capture mode, before its panel is on
// screen (a server picture's page may ask that early, derive/shot.mjs): it waits for the panel, and answers once its
// model is in and drawn
// with 1 panel, and with 2, whose slots give their hosts a moment after the viewer is on screen, in either order
async function readyAtOnce() {
  for (const [what, query] of [
    ["1 panel", "size=256x256&role=model&profile=three"],
    ["2 panels", "size=512x256&panels=2&p2=figure~2~model~three"],
  ]) {
    const p = await newPage();
    try {
      await p.addInitScript(() => {
        let viewer;
        Object.defineProperty(window, "spiffaViewer", {
          configurable: true,
          get: () => viewer,
          set(v) {
            viewer = v;
            window.readyAtOnce ??= v.ready().then(
              () => "ready",
              (e) => `failed: ${e.message}`,
            );
          },
        });
      });
      await p.goto(`${BASE}/a/figure/v/1?capture=1&${query}`);
      await p.waitForFunction(() => window.readyAtOnce, null, { timeout: 30_000 });
      const answer = await p.evaluate(() => window.readyAtOnce);
      if (answer !== "ready") throw new Error(`spiffaViewer.ready() asked at once on page load with ${what}: ${answer}`);
      const info = await pngInfo(await capture(p, 256, 256));
      if (info.width !== 256 || info.height !== 256 || !(info.spread > BLANK))
        throw new Error(`spiffaViewer.ready() asked at once with ${what}, then capture(): ${JSON.stringify(info)}`);
    } finally {
      await p.close();
    }
  }
  ok(
    "spiffaViewer.ready() asked at once on page load in capture mode, with 1 panel and with 2, waits for every panel, then capture() gives a 256 × 256 picture of the model",
  );
}

// the panels' cases, in order
async function panelCases() {
  await twoPanels();
  await oneCamera();
  await fourPanels();
  await phonePanels();
  await phoneTicks();
  await rendererCounts();
  await wipe();
  await flip();
  await ghost();
  await comparePopover();
  await oldVs();
  await panelsReload();
  await readyAtOnce();
}

// ---- A round's candidates and Pick, image panels, panels on different profiles and builds

// a panel's header (Panels.jsx PanelHeader): its source Select and its LOD and look Dropdown
const sourceTrigger = (p, label) => panelBox(p, label).locator('[data-slot="select-trigger"]');
const sourceList = (p, label) => p.getByRole("listbox", { name: `Panel ${label} sources` });
const lookButton = (p, label) => panelBox(p, label).getByRole("button", { name: new RegExp(`^Panel ${label} LOD and look`) });
const lookMenu = (p, label) => p.getByRole("menu", { name: `Panel ${label} LOD and look` });
const pickButton = (p, label) => panelBox(p, label).getByRole("button", { name: "Pick", exact: true });

// the sources panel `label`'s Select lists, each by its first line, then closes it
async function listedSources(p, label) {
  await sourceTrigger(p, label).click();
  const listed = (await sourceList(p, label).getByRole("option").allInnerTexts()).map((t) => t.trim().split("\n")[0]);
  await p.keyboard.press("Escape");
  return listed;
}

async function chooseSource(p, label, name) {
  await sourceTrigger(p, label).click();
  await sourceList(p, label).getByRole("option", { name }).click();
}

// the looks panel `label`'s Dropdown lists in its section `section` (Profile, or a profile's builds), each by its first
// line, then closes it
async function listedLooksIn(p, label, section) {
  await lookButton(p, label).click();
  const items = lookMenu(p, label).getByRole("group", { name: section }).getByRole("menuitemradio");
  const listed = (await items.allInnerTexts()).map((t) => t.trim().split("\n")[0]);
  await p.keyboard.press("Escape");
  return listed;
}

async function chooseLookIn(p, label, name) {
  await lookButton(p, label).click();
  await lookMenu(p, label).getByRole("menuitemradio", { name }).click();
}

// two pictures of panels as far apart as their looks are: the share of differing pixels left and right of the middle,
// out of the header's band, at least
const apartBy = async (a, b) => Math.min(...Object.values(await sides(a, b, 0.5)));

// a version with variant:a…variant:d opens a panel for each candidate, A to D, each header with Pick; Pick on B with a
// comment records the pick and B shows "Picked"
async function candidates() {
  const dir = fixtures();
  const round = { "variant:a": "parts-v1.glb", "variant:b": "parts-v2.glb", "variant:c": "box.glb", "variant:d": "skinned.glb" };
  seedModel(server, "round", Object.fromEntries(Object.entries(round).map(([role, name]) => [role, join(dir, name)])), { name: "Round" });
  await review(page, "/a/round");
  await panelsDrawn(page, ["A", "B", "C", "D"], "the round's 4 candidates");
  const q = query(page);
  const roles = [1, 2, 3, 4].map((i) => q[`p${i}`]?.split("~")[2]);
  const picks = await Promise.all(["A", "B", "C", "D"].map((label) => pickButton(page, label).count()));
  if (q.panels !== "4" || roles.join() !== Object.keys(round).join() || picks.join() !== "1,1,1,1") {
    throw new Error(`a round's candidates: ${page.url()}, Pick buttons ${picks}`);
  }
  await pickButton(page, "B").click();
  const dialog = page.getByRole("dialog", { name: "Pick B" });
  await dialog.getByRole("textbox", { name: "Comment (optional)" }).fill("B: the hand sits right.");
  await dialog.getByRole("button", { name: "Pick", exact: true }).click();
  await panelBox(page, "B").getByText("Picked", { exact: true }).waitFor({ timeout: 10_000 });
  const v1 = await server.owner("GET", "/api/assets/round/-/versions/1");
  const last = v1.picks.at(-1);
  const others = await Promise.all(["A", "C", "D"].map((label) => panelBox(page, label).getByText("Picked", { exact: true }).count()));
  if (last?.file !== v1.files.find((f) => f.role === "variant:b").id || last.body !== "B: the hand sits right." || others.some(Boolean)) {
    throw new Error(`Pick on B: ${JSON.stringify(v1.picks)}, "Picked" on A, C, D: ${others}`);
  }
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "viewer-candidates-1440-dark");
  // on the phone, 2 of them, the source Select switching between the candidates
  const own = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const p = await newPage({ context: own });
  try {
    await review(p, "/a/round");
    await panelsDrawn(p, ["A", "B"], "the round at 390 px");
    const listed = await listedSources(p, "B");
    if ((await viewerBox(p).locator("[data-panel]").count()) !== 2 || !["A", "B", "C", "D"].every((name) => listed.includes(name))) {
      throw new Error(`the round at 390 px: B's sources ${JSON.stringify(listed)}`);
    }
    await chooseSource(p, "B", /^D/);
    await p.waitForURL((url) => url.searchParams.get("p2")?.split("~")[2] === "variant:d");
    await panelsDrawn(p, ["A", "B"], "the round at 390 px, D in B");
    await viewerBox(p).scrollIntoViewIfNeeded();
    await shot(p, "viewer-candidates-390-dark");
  } finally {
    await own.close();
  }
  ok("a round's variant:a…variant:d open as panels A-D, each with Pick; Pick on B with a comment records it (the API's last pick) and B alone shows \"Picked\"; at 390 px 2 panels, B's source Select switching to D");
}

// a version with a model and variant:nohat opens one panel; variant:nohat is a source in the Select, without Pick there
// or in the side panel
async function otherVariant() {
  const dir = fixtures();
  seedModel(server, "hat", { model: join(dir, "parts-v1.glb"), "variant:nohat": join(dir, "box.glb") }, { name: "Hat" });
  await review(page, "/a/hat");
  await drawn(page, "the hat");
  const panels = await viewerBox(page).locator("[data-panel]").count();
  const sidePick = await page.getByRole("radiogroup", { name: "Pick" }).count();
  if (panels !== 1 || "panels" in query(page) || sidePick) throw new Error(`model + variant:nohat: ${panels} panels, ${page.url()}, the side panel's Pick ${sidePick}`);
  await panelsGroup(page).getByRole("radio", { name: "2 panels" }).or(panelsGroup(page).getByRole("button", { name: "2 panels" })).click();
  await panelsDrawn(page, ["A", "B"], "the hat on 2 panels");
  const listed = await listedSources(page, "B");
  if (!listed.includes("variant:nohat")) throw new Error(`B's sources on the hat: ${JSON.stringify(listed)}`);
  await chooseSource(page, "B", /^variant:nohat/);
  await page.waitForURL((url) => url.searchParams.get("p2")?.split("~")[2] === "variant:nohat");
  await panelsDrawn(page, ["A", "B"], "variant:nohat in B");
  const loaded = await page.evaluate(() => performance.getEntriesByType("resource").map((e) => new URL(e.name).pathname));
  const { "variant:nohat": nohat } = await filesOf("hat", 1);
  const picks = await viewerBox(page).getByRole("button", { name: "Pick", exact: true }).count();
  if (!loaded.includes(`/api/blobs/${nohat.hash}`) || picks) throw new Error(`variant:nohat in B: ${picks} Pick buttons, ${page.url()}`);
  ok("a version with a model and variant:nohat opens one panel and no Pick in the side panel; B's source Select lists variant:nohat, which draws in B with no Pick");
}

// a round opens on its candidates, not on candidates the viewer gives unnamed panels: B's source changed while panel A's
// look is still read (the profiles held back, so nothing is in the address yet) leaves A, C and D on theirs, with Pick
async function candidatesOpened() {
  const dir = fixtures();
  const round = { "variant:a": "parts-v1.glb", "variant:b": "parts-v2.glb", "variant:c": "box.glb", "variant:d": "skinned.glb" };
  seedModel(server, "round-held", Object.fromEntries(Object.entries(round).map(([role, name]) => [role, join(dir, name)])), { name: "Round held" });
  const p = await newPage();
  let release;
  const held = new Promise((resolve) => (release = resolve));
  await p.route(
    (url) => url.pathname === "/api/profiles",
    async (route) => {
      await held;
      await route.continue().catch(() => {});
    },
  );
  try {
    await review(p, "/a/round-held");
    // from the keyboard, as the panels' load states cover their headers until their looks are read
    await sourceTrigger(p, "B").focus();
    await p.keyboard.press("Enter");
    await sourceList(p, "B").getByRole("option", { name: /^D/ }).click();
    const early = query(p);
    release();
    await p.waitForURL((url) => url.searchParams.get("p2")?.split("~")[2] === "variant:d");
    await panelsDrawn(p, ["A", "B", "C", "D"], "the held round, D in B");
    const q = query(p);
    const roles = [1, 2, 3, 4].map((i) => q[`p${i}`]?.split("~")[2]);
    const picks = await Promise.all(["A", "B", "C", "D"].map((label) => pickButton(p, label).count()));
    if ("p1" in early || roles.join() !== "variant:a,variant:d,variant:c,variant:d" || picks.join() !== "1,1,1,1") {
      throw new Error(`B's source changed before the look was read: ${JSON.stringify(early)} then ${p.url()}, Pick buttons ${picks}`);
    }
  } finally {
    release();
    await p.close();
  }
  ok("a round's panels open on its candidates: B's source changed to D while the look is still read keeps A, C and D on candidates A, C and D, each with Pick");
}

// a version with a model and one candidate (variant:a) opens one panel, which draws the file the view names: its model,
// the LOD select's Far, the address's role=lod:far, and in capture mode the role its address names; never variant:a
async function modelBesideCandidate() {
  const dir = fixtures();
  seedModel(server, "beside", { model: join(dir, "parts-v1.glb"), "variant:a": join(dir, "box.glb"), "lod:far": join(dir, "skinned.glb") }, { name: "Beside" });
  const { model, "variant:a": candidate, "lod:far": far } = await filesOf("beside", 1);
  const p = await newPage();
  const asked = await blobsAsked(p);
  // what panel A drew: the model's file, and whether it loaded the candidate's
  const drew = (what, file) => {
    if (!asked.includes(file.hash) || asked.includes(candidate.hash)) throw new Error(`${what}: ${p.url()}, asked ${asked}, ${file.role} ${file.hash}`);
  };
  try {
    await review(p, "/a/beside");
    await drawn(p, "the model beside a candidate");
    const panels = await viewerBox(p).locator("[data-panel]").count();
    if (panels !== 1 || "panels" in query(p) || (await lodSelect(p).innerText()).trim() !== "Model") throw new Error(`the model beside a candidate: ${panels} panels, ${p.url()}`);
    drew("the model beside a candidate", model);
    asked.length = 0;
    await chooseLod(p, "Far");
    await drawn(p, "Far beside a candidate");
    if (query(p).role !== "lod:far") throw new Error(`Far beside a candidate: ${p.url()}`);
    drew("Far beside a candidate", far);
    asked.length = 0;
    await review(p, "/a/beside?role=lod:far");
    await drawn(p, "role=lod:far beside a candidate");
    drew("role=lod:far beside a candidate", far);
    asked.length = 0;
    await p.goto(`${BASE}/a/beside/v/1?capture=1&size=400x300&role=lod:far`);
    await drawn(p, "capture mode's role=lod:far beside a candidate");
    drew("capture mode's role=lod:far beside a candidate", far);
  } finally {
    await p.close();
  }
  ok("a version with a model and variant:a opens one panel on its model; the LOD select's Far, role=lod:far in the address and in capture mode draw lod:far, and none loads variant:a");
}

// a concept picture linked to the figure shows in panel B, fitted, chosen from B's source Select or by Compare; Ghost is
// off beside it, saying why in its tooltip
async function imagePanel() {
  const png = await sharp({ create: { width: 480, height: 320, channels: 3, background: { r: 230, g: 60, b: 40 } } })
    .png()
    .toBuffer();
  const path = join(server.files, "concept.png");
  writeFileSync(path, png);
  owner("publish", "figure-concept", "--kind", "image", "--name", "Figure concept", "--file", `image=${path}`, "--link", "related=figure", "--as", "claude-code");
  const picture = async () => {
    // drawn as a 2D panel draws it (image/Panels.jsx FittedPicture)
    await panelBox(page, "B").locator('[data-picture="image: concept.png"] [data-phase="ready"]').waitFor({ timeout: 30_000 });
    await sleep(500);
    const { data, info } = await sharp(await panelShot(page, "B")).raw().toBuffer({ resolveWithObject: true });
    const i = (Math.round(info.height / 2) * info.width + Math.round(info.width / 2)) * info.channels;
    return [data[i], data[i + 1], data[i + 2]];
  };
  const red = ([r, g, b]) => Math.abs(r - 230) < 12 && Math.abs(g - 60) < 12 && Math.abs(b - 40) < 12;
  await review(page, "/a/figure/v/1?panels=2");
  await panelsDrawn(page, ["A", "B"], "2 panels of the figure");
  await chooseSource(page, "B", /^figure-concept v1/);
  await page.waitForURL((url) => url.searchParams.get("p2") === "figure-concept~1~image~three");
  const fromSelect = await picture();
  await drawn(page, "the figure beside its concept");
  const controls = await lookButton(page, "B").count();
  if (!red(fromSelect) || controls) throw new Error(`the concept in B: its middle ${fromSelect}, ${controls} LOD and look Dropdowns`);
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, "viewer-image-panel-1440-dark");
  // Ghost draws a model: off beside a picture, its reason in a tooltip on hover
  const ghost = compareGroup(page).getByText("Ghost", { exact: true });
  await page.getByRole("heading", { name: "Figure", level: 1 }).click();
  const g = await ghost.boundingBox();
  await page.mouse.move(g.x + g.width / 2, g.y + g.height / 2);
  await page.getByRole("tooltip").filter({ hasText: GHOST_PICTURE }).waitFor({ timeout: 5000 });
  // Compare with the concept opens it in panel B too
  await review(page, "/a/figure/v/1");
  await drawn(page);
  await page.getByRole("button", { name: "Compare", exact: true }).click();
  await page.getByRole("option", { name: /^figure-concept/ }).click();
  await page.waitForURL((url) => url.searchParams.get("p2") === "figure-concept~1~image~~concept.png" && url.searchParams.get("panels") === "2" && !url.searchParams.has("vs"));
  await page.getByText("Comparing with figure-concept v1").waitFor();
  if (!red(await picture())) throw new Error("Compare with the concept: panel B does not show it");
  ok(`a linked image as panel B shows its picture fitted, with no LOD and look Dropdown, from B's source Select (p2=figure-concept~1~image~three) or Compare (p2=figure-concept~1~image~~concept.png, the picture by its name); Ghost is off beside it ("${GHOST_PICTURE}")`);
}
const GHOST_PICTURE = "Panel B shows a picture: Ghost draws a model";

// two panels of figure v1, Three.js in A and the fake look in B (B's Dropdown), draw differently, and a reload keeps them
async function panelLooks() {
  await page.mouse.move(0, 0);
  await review(page, "/a/figure/v/1?panels=2&profile=three");
  await panelsDrawn(page, ["A", "B"], "2 panels of figure v1 in Three.js");
  const before = await Promise.all(["A", "B"].map((label) => panelShot(page, label)));
  await chooseLookIn(page, "B", "Fake look");
  await page.waitForURL((url) => url.searchParams.get("p2") === "figure~1~model~fake");
  await page.mouse.move(0, 0);
  const looks = async (what) => {
    await panelsDrawn(page, ["A", "B"], what);
    await page.evaluate(() => scrollTo(0, 0));
    const [a, b] = await Promise.all(["A", "B"].map((label) => panelShot(page, label)));
    const shares = { aStays: await apartBy(before[0], a), bMoved: await apartBy(before[1], b), apart: await apartBy(a, b) };
    const { p1, p2, profile } = query(page);
    if (shares.aStays > 0.005 || !(shares.bMoved > 0.02) || !(shares.apart > 0.02) || p1 !== "figure~1~model~three" || p2 !== "figure~1~model~fake" || profile !== "three") {
      throw new Error(`${what}: ${JSON.stringify(shares)}, ${page.url()}`);
    }
    return shares;
  };
  await page.evaluate(() => scrollTo(0, 0));
  const shares = await looks("Three.js in A, the fake in B");
  await page.reload();
  await looks("Three.js in A, the fake in B, after a reload");
  ok(`B's Dropdown puts the fake look in panel B beside Three.js in A (p1 …~three, p2 …~fake): the panels draw apart (${(shares.apart * 100).toFixed(1)} % of their pixels), and a reload keeps both`);
}

// a second recording of the fake, with other bytes: panel A's Dropdown lists the fake's builds by their notes, and the
// two builds side by side are written <id>:<output hash>, two modules on two renderers
async function twoBuilds() {
  const again = join(server.files, "fake-again");
  mkdirSync(again);
  const bytes = readFileSync(join(server.files, "fake-profile", "index.js"), "utf8");
  if (!bytes.includes('"page/tests/profiles/fake"')) throw new Error("the fake's build has no meta.source to change");
  writeFileSync(join(again, "index.js"), bytes.replace('"page/tests/profiles/fake"', '"page/tests/profiles/fake, again"'));
  owner("profile", "record", "fake", "--dir", again, "--entry", "index.js", "--source", '{"note":"the fake again"}', "--owner");
  const [second, first] = await server.owner("GET", "/api/profiles/fake/builds?limit=2");
  if (`fake:${first.build}` !== FAKE || second.build === first.build) throw new Error(`the fake's builds: ${first.build}, ${second.build}`);
  await page.mouse.move(0, 0);
  await review(page, "/a/figure/v/1?panels=2&profile=three");
  await panelsDrawn(page, ["A", "B"], "2 panels in Three.js");
  const notes = await listedLooksIn(page, "A", "Fake look builds");
  const note = (text) => notes.find((n) => n.endsWith(text));
  const NOTE = /^recorded \d\d-\d\d \d\d:\d\d · \S/;
  if (notes.length !== 2 || !note("the fake again") || !notes.every((n) => NOTE.test(n))) throw new Error(`the fake's builds in A's Dropdown: ${JSON.stringify(notes)}`);
  const firstNote = notes.find((n) => !n.endsWith("the fake again"));
  await chooseLookIn(page, "A", firstNote);
  await page.waitForURL((url) => url.searchParams.get("profile") === `fake:${first.build}`);
  await chooseLookIn(page, "B", note("the fake again"));
  await page.waitForURL((url) => url.searchParams.get("p2") === `figure~1~model~fake:${second.build}`);
  await panelsDrawn(page, ["A", "B"], "the fake's two builds side by side");
  const { p1 } = query(page);
  const loaded = await page.evaluate(() => performance.getEntriesByType("resource").map((e) => new URL(e.name).pathname));
  const renderers = await renderersOf(page);
  if (p1 !== `figure~1~model~fake:${first.build}` || renderers !== 2 || ![first, second].every((b) => loaded.includes(b.entryUrl))) {
    throw new Error(`two builds side by side: ${page.url()}, ${renderers} renderers, the modules loaded: ${loaded.filter((u) => u.includes("/builds/"))}`);
  }
  ok(`panel A's Dropdown lists the fake's two recordings by their notes (${notes.map((n) => JSON.stringify(n)).join(", ")}); each chosen in a panel, written fake:<output hash> in p1 and p2, they draw side by side from two modules on 2 renderers`);
}

// at 390 px, a second game look for panel B beside panel A's asks first in an AlertDialog; Cancel keeps B as it was,
// Load both draws both
async function phoneTwoLooks() {
  const own = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const p = await newPage({ context: own });
  try {
    await review(p, "/a/figure/v/1?panels=2&profile=fake");
    await panelsDrawn(p, ["A", "B"], "2 panels of the fake at 390 px");
    const before = { p2: query(p).p2, renderers: await renderersOf(p) };
    await chooseLookIn(p, "B", "Factory min");
    const dialog = p.getByRole("alertdialog", { name: "Two looks on a phone" });
    await dialog.getByText("Two renderers, and the paint loads twice.").waitFor({ timeout: 5000 });
    // the menu gone and the dialog in, as they animate
    await sleep(600);
    await shot(p, "viewer-two-looks-390-dark");
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await dialog.waitFor({ state: "detached", timeout: 5000 });
    await drawn(p, "B kept at 390 px");
    const kept = { p2: query(p).p2, renderers: await renderersOf(p) };
    if (JSON.stringify(kept) !== JSON.stringify(before) || before.p2 !== "figure~1~model~fake" || before.renderers !== 1) {
      throw new Error(`Cancel at 390 px: ${JSON.stringify(before)} → ${JSON.stringify(kept)}`);
    }
    await chooseLookIn(p, "B", "Factory min");
    await dialog.getByRole("button", { name: "Load both" }).click();
    await p.waitForURL((url) => url.searchParams.get("p2") === "figure~1~model~factory-min");
    await panelsDrawn(p, ["A", "B"], "the fake beside factory-min at 390 px");
    if ((await renderersOf(p)) !== 2) throw new Error(`the fake beside factory-min at 390 px: ${await renderersOf(p)} renderers`);
  } finally {
    await own.close();
  }
  ok('at 390 px, Factory min for panel B beside the fake in A asks "Two looks on a phone" in an AlertDialog: Cancel keeps B in the fake (1 renderer, p2 unchanged), Load both draws them on 2 renderers');
}

// the candidates' cases, in order (twoBuilds records the fake's second build, its current one from then on)
async function candidateCases() {
  await candidates();
  await otherVariant();
  await candidatesOpened();
  await modelBesideCandidate();
  await imagePanel();
  await panelLooks();
  await twoBuilds();
  await phoneTwoLooks();
}

// ---- The panels' looks while the look is read, the address's settings while a look has no build, a
// panel's LOD on another version, and the header of a panel that failed

// ?panels=2 on an asset whose own look is the fake: no source is written while the look is read, and once it is, p1 and
// p2 name the fake and both panels draw it; a Compare from Conversation, whose Review tab opens with p2 alone, keeps
// panel A in the asset's look beside panel B in Three.js
async function ownLookPanels() {
  seedModel(server, "own", { model: join(fixtures(), "box.glb") }, { name: "Own" });
  seedModel(server, "own", { model: join(fixtures(), "box.glb") });
  await server.owner("PUT", "/api/assets/own/-/profile", { profile: "fake" });
  const looks = () => Promise.all(["A", "B"].map((label) => lookButton(page, label).getAttribute("aria-label")));
  await review(page, "/a/own/v/1?panels=2");
  await page.waitForURL((url) => url.searchParams.get("p2") === "own~1~model~fake", { timeout: 20_000 });
  await panelsDrawn(page, ["A", "B"], "?panels=2 in the asset's own look");
  const [a, b] = await looks();
  if (query(page).p1 !== "own~1~model~fake" || !a.endsWith("model · Fake look") || !b.endsWith("model · Fake look"))
    throw new Error(`?panels=2 in the asset's own look: ${page.url()}, ${a} | ${b}`);
  await page.goto(`${BASE}/a/own/v/2`);
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await page.getByRole("button", { name: "Compare", exact: true }).click();
  await page.getByRole("option", { name: /^v1/ }).click();
  await page.waitForURL((url) => url.searchParams.get("p1") === "own~2~model~fake", { timeout: 20_000 });
  await panelsDrawn(page, ["A", "B"], "Compare from Conversation");
  const [c, d] = await looks();
  if (query(page).p2 !== "own~1~model~three" || !c.endsWith("model · Fake look") || !d.endsWith("model · Three.js"))
    throw new Error(`Compare from Conversation on an asset in its own look: ${page.url()}, ${c} | ${d}`);
  ok("?panels=2 on an asset whose own look is the fake writes p1 and p2 in the fake once the look is read, both panels drawing it; a Compare from Conversation keeps panel A in the fake beside v1 in Three.js");
}

// while the look chosen has no build to draw (a failed build), Three.js draws and the address keeps its settings
async function settingsWhileNoBuild() {
  const ps = Buffer.from(JSON.stringify({ tint: "red" })).toString("base64url");
  await review(page, `/a/figure/v/1?profile=broken&ps=${ps}`);
  await buildAlert(page, "Couldn't build the Broken look (copy main)").waitFor({ timeout: 10_000 });
  await drawn(page, "Three.js in the Broken look's place");
  await sleep(500);
  if (query(page).ps !== ps) throw new Error(`the address's settings while the Broken look has no build: ${page.url()}`);
  ok(`the address keeps ps=${ps} while Three.js draws in place of the Broken look, which failed to build`);
}

// panel B on another version offers that version's model and LOD files, and one chosen there is panel B's
async function otherVersionLod() {
  await review(page, "/a/figure/v/2?panels=2&p2=figure~1~model~three");
  await panelsDrawn(page, ["A", "B"], "v2 beside v1");
  await lookButton(page, "B").click();
  const lods = (await lookMenu(page, "B").getByRole("group", { name: "LOD" }).getByRole("menuitemradio").allInnerTexts()).map((t) => t.trim());
  if (lods.join(" ") !== "model lod:far") throw new Error(`panel B's LOD Dropdown on v1 lists ${JSON.stringify(lods)}`);
  await lookMenu(page, "B").getByRole("menuitemradio", { name: "lod:far" }).click();
  await page.waitForURL((url) => url.searchParams.get("p2") === "figure~1~lod:far~three");
  await drawn(page, "panel B on v1's far file");
  const label = await panelBox(page, "B").locator("canvas").first().getAttribute("aria-label");
  if (!label.startsWith("lod:far: ")) throw new Error(`panel B draws "${label}"`);
  ok(`beside v2 in panel A, panel B on v1 lists v1's model and lod:far in its Dropdown, and draws "${label}" once lod:far is chosen`);
}

// a panel that failed to load keeps its header over its card: its source Select opens to a press, and another source
// loads there
async function failedPanelHeader() {
  await review(page, "/a/figure/v/1?panels=2&p2=broken~1~model~three");
  await panelBox(page, "B").getByRole("heading", { name: "Couldn't load this model" }).waitFor({ timeout: 30_000 });
  await sourceTrigger(page, "B").click({ timeout: 5000 });
  await sourceList(page, "B").getByRole("option", { name: /^v1/ }).click();
  await page.waitForURL((url) => url.searchParams.get("p2") === "figure~1~model~three");
  await panelsDrawn(page, ["A", "B"], "panel B back on figure v1");
  ok("a panel that failed to load (corrupt.glb) keeps its source Select in reach over its card: pressed, it puts panel B on figure v1, which draws");
}

async function panelLookCases() {
  await ownLookPanels();
  await settingsWhileNoBuild();
  await otherVersionLod();
  await failedPanelHeader();
}

// ---- A purged version

// the owner purges a version's files (spiffa purge): its Review tab shows the StateCard that says so, and no viewer,
// while its threads stay; nothing asks for the files
async function purgedVersion() {
  seedModel(server, "purged", { model: join(fixtures(), "box.glb") }, { name: "Purged" });
  run(server.bin, ["purge", "purged", "1", "--owner"], { cwd: server.home, env: server.env });
  await server.owner("POST", "/api/assets/purged/-/threads", { version: 1, body: "the lid was better" });
  const p = await newPage();
  const asked = await blobsAsked(p);
  await review(p, "/a/purged/v/1");
  await p.getByRole("heading", { name: "This version's files were removed" }).waitFor({ timeout: 10_000 });
  await p.getByText("Its threads stay.").waitFor({ timeout: 5000 });
  if ((await viewerBox(p).count()) || asked.length) throw new Error(`a purged version: ${await viewerBox(p).count()} viewers, files asked ${asked}`);
  await shot(p, "viewer-purged-1440-dark");
  await p.getByRole("tab", { name: /^Conversation/ }).click();
  await p.getByText("the lid was better").waitFor({ timeout: 5000 });
  await p.close();
  ok('a purged version\'s Review tab shows "This version\'s files were removed" and no viewer, asks for no file, and its threads stay');
}

try {
  metrics = await fakeTunnel({ tunnelPort: TUNNEL_PORT, metrics: METRICS });
  server = await startServer("viewer-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const dir = fixtures();

  // the fake profile as its build leaves it, registered and its build recorded by the owner (the CLI as the owner)
  const fake = join(server.files, "fake-profile");
  mkdirSync(fake);
  copyFileSync(await buildProfile("fake"), join(fake, "index.js"));
  addProfile(server, "fake", { form: "file", path: join(fake, "index.js"), entry: "index.js", title: "Fake look" });
  owner("profile", "record", "fake", "--dir", fake, "--entry", "index.js", "--source", '{"note":"the fake profile"}', "--owner");
  const [recorded] = await server.owner("GET", "/api/profiles/fake/builds?limit=1");
  FAKE = `fake:${recorded.build}`;

  seedModel(server, "figure", { model: join(dir, "parts-v1.glb"), "lod:far": join(dir, "box.glb") }, { name: "Figure" });
  // v2 reviewed in the fake's recorded build
  const v2 = join(server.files, "figure", "parts-v2.glb");
  copyFileSync(join(dir, "parts-v2.glb"), v2);
  await server.owner("POST", "/api/assets/figure/-/versions", { files: [{ path: v2, role: "model" }], profile: { id: "fake", build: recorded.build } });
  seedModel(server, "broken", { model: join(dir, "corrupt.glb") }, { name: "Broken" });
  // one triangle with positions alone: no UVs
  const flat = join(server.files, "flat.glb");
  writeFileSync(
    flat,
    glb(
      {
        asset: { version: "2.0" },
        scene: 0,
        scenes: [{ nodes: [0] }],
        nodes: [{ name: "flat", mesh: 0 }],
        meshes: [{ name: "flat", primitives: [{ attributes: { POSITION: 0 } }] }],
        accessors: [{ bufferView: 0, componentType: 5126, count: 3, type: "VEC3", min: [0, 0, 0], max: [1, 1, 0] }],
        bufferViews: [{ buffer: 0, byteLength: 36 }],
        buffers: [{ byteLength: 36 }],
      },
      new Float32Array([0, 0, 0, 1, 0, 0, 0, 1, 0]).buffer,
    ),
  );
  seedModel(server, "flat", { model: flat }, { name: "Flat" });
  Object.assign(files, { v1: await filesOf("figure", 1), v2: await filesOf("figure", 2), broken: await filesOf("broken", 1) });

  // factory-min, a factory without renderFrame: its panels share one scissored canvas
  const min = join(server.files, "factory-min-profile");
  mkdirSync(min);
  copyFileSync(await buildProfile("factory-min"), join(min, "index.js"));
  addProfile(server, "factory-min", { form: "file", path: join(min, "index.js"), entry: "index.js", title: "Factory min" });
  owner("profile", "record", "factory-min", "--dir", min, "--entry", "index.js", "--source", '{"note":"factory-min"}', "--owner");
  const [minBuild] = await server.owner("GET", "/api/profiles/factory-min/builds?limit=1");
  FACTORY_MIN = `factory-min:${minBuild.build}`;

  browser = await launch();
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  page = await newPage();

  await viewerCases();
  await lodCases();
  await profileCases();
  await panelCases();
  await candidateCases();
  await panelLookCases();
  await statsCases();
  await purgedVersion();

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
  metrics?.close();
}
