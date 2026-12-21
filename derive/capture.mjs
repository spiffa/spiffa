// node capture.mjs < plan.json
//
// Pictures of a version's view for `spiffa capture`: the plan on stdin is
//   {url, slug, n, shots: [{name, view?, cam?, size?, step?, out}], timeoutMs, cdp?, chromium?, measure?, overlays?}
// url a version's address in capture mode (`?capture=1&size=WxH`, the window's size); each shot, in one page load, is
// spiffaViewer.setView(view), setCamera(cam) and step(step), each when given, then the PNG spiffaViewer.capture() answers at
// size ("WxH", else the address's), with the SVG layers that are on unless overlays is false, written to out; measure
// is a number of frames for spiffaViewer.measure(). The browser is the headless shell at chromium (else
// SPIFFA_CHROMIUM, else playwright's own), or the one at the DevTools address cdp (browser.mjs).
//
// It prints {loads, backend, adapter, shots: [{name, out, width, height, panels}], measure?, console, offOrigin}: each
// shot's panels as spiffaViewer.info() tells of them as it was taken, the page's console errors and warnings and its
// uncaught errors, [{type: 'error' | 'warning' | 'pageerror', text}], in the order they came, and the address of each
// request the page made to another origin than the viewer's (data: and blob: are none). It fails with one line on stderr
// and exit 1, writing no picture, when a panel is in a failing state, the page is not ready within timeoutMs, a panel
// draws another look than it asked for (a build queued, failed or missing: never a Three.js picture in its place), or
// cdp does not answer; a page that was ready and then ran out of time in a shot's call, or the measure, says which.
// It closes what it opened either way; a browser that cannot be closed (gone) adds no line to a failure's, and only a
// warning on stderr to a success.

import { readFileSync } from 'node:fs';
import { writeFile } from 'node:fs/promises';
import { NotReady, openViewer, viewerCall } from './browser.mjs';

const plan = JSON.parse(readFileSync(0, 'utf8'));
const { url, slug, n, shots, timeoutMs, cdp, measure } = plan;
const version = `${slug} v${n}`;

// a size "WxH" as {width, height}
function sizeOf(text, what) {
  const [width, height] = (String(text).match(/^(\d+)x(\d+)$/) ?? []).slice(1).map(Number);
  if (!(width > 0 && height > 0)) throw new Error(`${what}: give the picture's size as WxH, not ${text}`);
  return { width, height };
}

// what the run is doing once the page is ready (a shot's call, the measure), for the words of a late one
let doing = null;

// the words a failure says, as the plan's caller prints them: one line
function words(err) {
  if (err instanceof NotReady) {
    // a view that stopped drawing says why: the frame's error, such as the GPU's
    const state = (err.alert ? `${err.state}: ${err.alert}` : err.state) + (err.reason ? ` (${err.reason.split('\n')[0]})` : '');
    if (err.late && doing) return `${version} ran out of time after ${timeoutMs / 1000} s in ${doing}, after the page was ready: ${state}`;
    return err.late ? `${version} was not ready after ${timeoutMs / 1000} s: ${state}` : `${version} is not ready: ${state}`;
  }
  return err.message.split('\n')[0];
}

// a panel drawing another look than the one asked for
function fellBack(info) {
  const panel = info.panels.find((p) => p.profile !== p.wanted);
  if (!panel) return;
  throw new Error(`${version} asked for ${panel.wanted} but drew ${panel.profile}${panel.alert ? `: ${panel.alert}` : ''}`);
}

// a PNG's width and height, from its IHDR chunk
const pngSize = (png) => ({ width: png.readUInt32BE(16), height: png.readUInt32BE(20) });

let viewer;
try {
  if (!url || !slug || !n || !Array.isArray(shots) || shots.length === 0 || !(timeoutMs > 0)) {
    throw new Error('the plan needs url, slug, n, timeoutMs and one shot or more');
  }
  const page = sizeOf(new URL(url).searchParams.get('size'), url);
  const until = Date.now() + timeoutMs;
  const left = () => Math.max(until - Date.now(), 1);

  // the page's console errors and warnings, its uncaught errors, and its requests to another origin
  const said = [];
  const offOrigin = [];
  const origin = new URL(url).origin;
  const watch = (p) => {
    p.on('console', (m) => ['error', 'warning'].includes(m.type()) && said.push({ type: m.type(), text: m.text() }));
    p.on('pageerror', (e) => said.push({ type: 'pageerror', text: e.message }));
    p.on('request', (r) => {
      const at = new URL(r.url());
      if (!['data:', 'blob:'].includes(at.protocol) && at.origin !== origin) offOrigin.push(r.url());
    });
  };
  viewer = await openViewer({ url, viewport: page, timeoutMs, chromium: plan.chromium || process.env.SPIFFA_CHROMIUM, cdp, watch });
  // openViewer's own load, and any after it
  let loads = 1;
  viewer.page.on('load', () => loads++);
  fellBack(await viewer.info());

  const pictures = [];
  for (const shot of shots) {
    if (!shot.name || !shot.out) throw new Error('each shot needs a name and an out');
    const size = shot.size ? sizeOf(shot.size, `shot ${shot.name}`) : page;
    const call = (method, arg) => {
      doing = `shot ${shot.name}'s ${method}()`;
      return viewerCall(viewer.page, method, arg, left());
    };
    if (shot.view) await call('setView', shot.view);
    if (shot.cam) await call('setCamera', shot.cam);
    if (shot.step != null) await call('step', shot.step);
    fellBack(await viewer.info());
    const picture = await call('capture', { ...size, overlays: plan.overlays !== false });
    const [type, data] = picture.split(',');
    if (type !== 'data:image/png;base64') throw new Error(`the viewer answered ${type}, not a PNG`);
    const png = Buffer.from(data, 'base64');
    const { panels } = await viewer.info();
    pictures.push({ name: shot.name, out: shot.out, png, ...pngSize(png), panels });
  }
  doing = 'measure()';
  const measured = measure ? await viewerCall(viewer.page, 'measure', { frames: measure }, left()) : undefined;
  const { backend, adapter } = await viewer.info();

  // every picture taken before any is written, so a failure writes none
  for (const p of pictures) await writeFile(p.out, p.png);
  const answer = { loads, backend, adapter, shots: pictures.map(({ name, out, width, height, panels }) => ({ name, out, width, height, panels })) };
  if (measured) answer.measure = measured;
  answer.console = said;
  answer.offOrigin = offOrigin;
  console.log(JSON.stringify(answer));
} catch (err) {
  console.error(`capture: ${words(err)}`);
  process.exitCode = 1;
} finally {
  // a browser gone (the GPU Chrome closed) cannot be closed: after a failure its words stand alone, and after the
  // pictures were written and answered it is a warning, the run still a success
  try {
    await viewer?.close();
  } catch (err) {
    if (!process.exitCode) console.error(`capture: warning: the browser did not close: ${err.message.split('\n')[0]}`);
  }
}
