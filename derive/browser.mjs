// The browser Spiffa's pictures are taken in: a version's address in Spiffa's viewer, opened in the headless shell
// SPIFFA_CHROMIUM names, else the one playwright-core installed for its own version (WebGL2 on SwiftShader), or in a
// browser of the caller's over CDP, and driven through window.spiffaViewer (page/docs/automation.md). shot.mjs and
// capture.mjs share it.

import { rmSync } from 'node:fs';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium as playwright } from 'playwright-core';

// WebGL through ANGLE on SwiftShader, which needs no GPU
const SWIFTSHADER = ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader'];

// How playwright launches the headless shell at the path `chromium`; without one, its own, which it finds itself.
const shell = (chromium) => ({ headless: true, args: SWIFTSHADER, ...(chromium ? { executablePath: chromium } : {}) });

// Whatever keeps the shell from launching, it is the tool that could not start (tool.mjs, run): no page is open yet.
// A launch that failed for want of playwright's own shell says what to do, and is `missing`; one on a Linux that lacks a
// library of the shell's says which one, its `why`, and playwright's command that installs them all, its `fix`; any other
// failure is as it is.
function launchFailure(err, chromium) {
  const library = err.message.match(/error while loading shared libraries: ([^\s:]+)/)?.[1];
  let failure = err;
  if (library) {
    const cli = fileURLToPath(new URL('node_modules/playwright-core/cli.js', import.meta.url));
    const why = `the headless Chromium needs system libraries that are not installed, such as ${library}`;
    const fix = `run sudo "${process.execPath}" "${cli}" install-deps chromium (with apt; elsewhere install the packages that have them)`;
    failure = Object.assign(new Error(`${why}: ${fix}`), { why, fix });
  } else if (!chromium && /Executable doesn't exist/.test(err.message)) {
    failure = Object.assign(new Error('the headless Chromium is not installed: run spiffa setup, or set SPIFFA_CHROMIUM'), { missing: true });
  }
  return Object.assign(failure, { cannotStart: true });
}

// launchShell(chromium, options) launches the headless shell (shell) as a browser.
export const launchShell = (chromium, options = {}) =>
  playwright.launch({ ...shell(chromium), ...options }).catch((err) => {
    throw launchFailure(err, chromium);
  });

// startShell(chromium, options) is launchShell for a caller that asks which program that is: {browser, path, close()}.
export async function startShell(chromium, options = {}) {
  const server = await playwright.launchServer({ ...shell(chromium), ...options }).catch((err) => {
    throw launchFailure(err, chromium);
  });
  try {
    const browser = await playwright.connect(server.wsEndpoint());
    return { browser, path: server.process().spawnfile, close: () => browser.close().finally(() => server.close()) };
  } catch (err) {
    await server.close();
    throw err;
  }
}

// the panel states in which the viewer will never be ready (automation.md, "Panel states")
const FAILING = ['model-failed', 'purged', 'device-lost'];

// A viewer that was not ready: `state` and `alert` are the page's (the first panel not ready, else panel A), `late`
// whether the time ran out before it was or failed.
export class NotReady extends Error {
  constructor({ state, alert, reason = null, late }) {
    super((alert ? `${state}: ${alert}` : state) + (reason ? ` (${reason})` : ''));
    Object.assign(this, { state, alert, reason, late });
  }
}

// A cdp address that does not answer.
export class NoBrowser extends Error {
  constructor(cdp, err) {
    super(`no browser at ${cdp}: ${err.message.split('\n')[0]}`);
  }
}

// A browser that did not start or answer in time: no page yet, so the state is loading.
const noBrowserYet = (words) => new NotReady({ state: 'loading', alert: words, late: true });

// The page's state when it is not ready, as NotReady takes it; read within 2 s (a page still navigating may not answer).
async function stateOf(page) {
  let timer;
  const asked = page.evaluate(() => window.spiffaViewer?.info() ?? null).catch(() => null);
  const late = new Promise((resolve) => (timer = setTimeout(() => resolve(null), 2000)));
  const info = await Promise.race([asked, late]).finally(() => clearTimeout(timer));
  const panel = info?.panels.find((p) => p.state !== 'ready') ?? info?.panels[0];
  return panel ? { state: panel.state, alert: panel.alert, reason: panel.reason ?? null } : { state: 'loading', alert: 'The 3D viewer is not on screen.' };
}

// spiffaViewer[method](arg) on page, within ms: its answer, or NotReady once a panel is in a failing state (looked at
// every 100 ms, as a lost device may leave the call waiting), once ready() fails, or once the time runs out; another
// call that fails with no panel failing fails with its own words.
export async function viewerCall(page, method, arg, ms) {
  const called = page.evaluate(
    ([method, arg, failing]) =>
      new Promise((resolve) => {
        const viewer = window.spiffaViewer;
        const stopped = () => viewer.info()?.panels.find((p) => failing.includes(p.state));
        let timer;
        const look = () => {
          const p = stopped();
          if (p) resolve({ failed: { state: p.state, alert: p.alert, reason: p.reason ?? null } });
          else timer = setTimeout(look, 100);
        };
        viewer[method](arg).then(
          (value) => {
            clearTimeout(timer);
            resolve({ value });
          },
          (err) => {
            clearTimeout(timer);
            const p = stopped();
            resolve({ failed: p ? { state: p.state, alert: p.alert, reason: p.reason ?? null } : null, error: err.message });
          },
        );
        look();
      }),
    [method, arg, FAILING],
  );
  // a call still running as the browser closes fails, and no one is left to hear it
  called.catch(() => {});
  let timer;
  const late = new Promise((resolve) => (timer = setTimeout(() => resolve({ late: true }), ms)));
  const answer = await Promise.race([called, late]).finally(() => clearTimeout(timer));
  if (answer.late) throw new NotReady({ ...(await stateOf(page)), late: true });
  if (answer.failed) throw new NotReady({ ...answer.failed, late: false });
  if ('error' in answer) {
    // a panel that failed with the call may show its state a moment after: its words, else the call's
    const now = await stateOf(page);
    if (FAILING.includes(now.state)) throw new NotReady({ ...now, late: false });
    if (method === 'ready') throw new NotReady({ ...now, alert: answer.error, late: false });
    throw new Error(`spiffaViewer.${method}() failed: ${answer.error}`);
  }
  return answer.value;
}

// openViewer({url, viewport, timeoutMs, chromium, cdp, watch}) opens url at viewport ({width, height}, CSS pixels at 1:1)
// and answers {page, info(), close()} once spiffaViewer.ready() resolves, within timeoutMs; watch(page), when given, is
// called with the page before it loads (to listen to its console). Without cdp it launches the
// headless shell at the path `chromium`, else playwright's own, with the SwiftShader flags and a temporary profile, which close() removes with
// the browser; with cdp (a DevTools ws address) it connects to that browser and opens a context of its own, the only
// thing close() closes. A viewer that fails or is not ready in time (the page's load, or the browser's start or
// answer, too) is closed and thrown as NotReady; a cdp address that refuses as NoBrowser.
export async function openViewer({ url, viewport, timeoutMs, chromium, cdp, watch }) {
  const until = Date.now() + timeoutMs;
  const left = () => Math.max(until - Date.now(), 1);
  const { context, close } = cdp ? await connect(cdp, viewport, left) : await launch(chromium, viewport, left);
  try {
    const page = context.pages()[0] ?? (await context.newPage());
    watch?.(page);
    await page.goto(url, { timeout: left() }).catch(async (err) => {
      if (err.name !== 'TimeoutError') throw err;
      throw new NotReady({ ...(await stateOf(page)), late: true });
    });
    await page.waitForFunction(() => window.spiffaViewer, null, { timeout: left() }).catch(async (err) => {
      if (err.name !== 'TimeoutError') throw err;
      throw new NotReady({ ...(await stateOf(page)), late: true });
    });
    await viewerCall(page, 'ready', undefined, left());
    return { page, info: () => page.evaluate(() => window.spiffaViewer.info()), close };
  } catch (err) {
    await close().catch(() => {}); // what failed is told, not what its end then failed at
    throw err;
  }
}

async function launch(chromium, viewport, left) {
  const profile = await mkdtemp(join(tmpdir(), 'spiffa-browser-'));
  let context;
  // a run that ends on a signal (playwright closes the browser it launched) leaves no profile either
  const removeProfile = () => {
    try {
      rmSync(profile, { recursive: true, force: true });
    } catch {
      // it stays in the temp folder
    }
  };
  process.once('exit', removeProfile);
  const close = async () => {
    await context?.close();
    // Windows lets go of a browser's files a moment after it has ended
    await rm(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
    process.off('exit', removeProfile);
  };
  try {
    context = await playwright.launchPersistentContext(profile, {
      ...shell(chromium),
      viewport,
      deviceScaleFactor: 1,
      timeout: left(),
    });
  } catch (err) {
    await close().catch(() => {});
    throw launchFailure(err.name === 'TimeoutError' ? noBrowserYet('The browser did not start.') : err, chromium);
  }
  return { context, close };
}

async function connect(cdp, viewport, left) {
  const browser = await playwright.connectOverCDP(cdp, { timeout: left() }).catch((err) => {
    if (err.name === 'TimeoutError') throw noBrowserYet(`The browser at ${cdp} did not answer.`);
    throw new NoBrowser(cdp, err);
  });
  try {
    const context = await browser.newContext({ viewport, deviceScaleFactor: 1 });
    // closing a browser connected over CDP only lets go of it
    return { context, close: () => context.close().finally(() => browser.close()) };
  } catch (err) {
    await browser.close();
    throw err;
  }
}
