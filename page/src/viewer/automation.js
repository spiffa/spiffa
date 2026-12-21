// The automation contract (docs/automation.md, its one source): window.spiffaViewer = {ready(), capture(), setCamera(),
// setView(), getView(), info(), measure(), step()}, for agents' capture tools and the server's own pictures, and capture
// mode, `?capture=1&size=WxH` on a version's address: the canvas alone at that size, with no chrome (ui-spec.md section
// 18, "Capture mode"). A capture carries the SVG layers that are on (the Rig X-ray), never pins or marks.
import { composeSvg } from "../notes/compose.js";

// The size capture mode asks for, {width, height} in CSS pixels; null when the address is not in capture mode, and the
// window's size when it gives none (or one it cannot use)
export function captureMode(search) {
  const q = new URLSearchParams(search);
  if (q.get("capture") !== "1") return null;
  const [width, height] = (q.get("size")?.match(/^(\d{1,5})x(\d{1,5})$/) ?? []).slice(1).map(Number);
  return width > 0 && height > 0 ? { width, height } : { width: innerWidth, height: innerHeight };
}

// Capture mode's `hold=1`: the clock held from the page's start, as after spiffaViewer.step(0), so every panel's stage and
// stand start held before their first frame and a playing clip waits for steps; false outside capture mode
export function holdMode(search) {
  return captureMode(search) !== null && new URLSearchParams(search).get("hold") === "1";
}

const dataUrl = (blob) =>
  new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result);
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(blob);
  });

// The browser draws a page in the background no animation frames, which a capture waits for (render/draw.js anew), so
// a capture there answers at once that it cannot, and so does one whose page goes into the background on its way.
const HIDDEN = "The page is hidden, and the browser draws a hidden page no frames: show it, then capture again.";
function whileShown(work) {
  if (document.hidden) return Promise.reject(new Error(HIDDEN));
  let hid;
  const hides = new Promise((_, reject) => {
    hid = () => document.hidden && reject(new Error(HIDDEN));
    document.addEventListener("visibilitychange", hid);
  });
  return Promise.race([work(), hides]).finally(() => document.removeEventListener("visibilitychange", hid));
}

// two display frames, after which a layer measured on the next frame (XrayLayer.jsx) is drawn
const frames = () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));

// the target of a camera at `position` that looks along `quaternion` ([x, y, z, w], turning three's camera, which looks
// along −z), `distance` metres away
export function aimOf({ position, quaternion: [x, y, z, w] }, distance) {
  const forward = [-2 * (x * z + w * y), -2 * (y * z - w * x), -(1 - 2 * (x * x + y * y))];
  return position.map((p, i) => p + forward[i] * distance);
}

const NOT_HERE = "The 3D viewer is not on screen.";
const notHere = () => Promise.reject(new Error(NOT_HERE));

// Puts the viewer on screen at window.spiffaViewer: viewer.ready() resolves once its models are in and drawn (after
// setModels and settle of every panel) and fails when they cannot be; viewer.capture({width, height, type}) answers a
// picture's Blob, with the SVG layers of viewer.layers?() (the captured panel's pin layer, null for none) composed over
// it (notes/compose.js composeSvg) unless `overlays` is false, which spiffaViewer.capture answers as a data URL, while the
// page shows (whileShown). setCamera, setView, getView, info, measure and step are the viewer's as they are (a viewer
// that cannot draw, Model.jsx's Capture, gives none: those that answer promises fail, getView and info answer null).
// Answers the call that takes it away again.
export function automate(viewer) {
  const captured = async (size, type, overlays) => {
    const picture = await viewer.capture({ ...size, type });
    await frames();
    const layers = overlays ? (viewer.layers?.() ?? null) : null;
    return layers ? composeSvg(picture, layers, size) : picture;
  };
  const spiffaViewer = {
    ready: () => viewer.ready(),
    capture: async ({ width, height, type = "image/png", overlays = true }) => dataUrl(await whileShown(() => captured({ width, height }, type, overlays))),
    setCamera: (camera) => (viewer.setCamera ? viewer.setCamera(camera) : notHere()),
    setView: (patch) => (viewer.setView ? viewer.setView(patch) : notHere()),
    getView: () => viewer.getView?.() ?? null,
    info: () => viewer.info?.() ?? null,
    measure: (options) => (viewer.measure ? viewer.measure(options) : notHere()),
    step: (seconds) => (viewer.step ? viewer.step(seconds) : notHere()),
  };
  window.spiffaViewer = spiffaViewer;
  return () => {
    if (window.spiffaViewer === spiffaViewer) delete window.spiffaViewer;
  };
}

// how long ready() waits for a panel on screen to give its host, in ms (waitReady)
export const ON_SCREEN = 10_000;

// a host's `drawing` (a promise of the layers its view still draws, null or undefined for none) settled, and each one
// that took its place while it was awaited; or its panel stopped (a layer that waits on what a stopped panel never
// measures is never drawn), looked at again after each change subscribe(fn) tells
async function drawn(h, subscribe) {
  for (let p; !h.stopped && (p = h.drawing); ) {
    let off;
    const change = new Promise((resolve) => (off = subscribe(() => resolve(false))));
    const settled = await Promise.race([p.then(() => true), change]).finally(() => off());
    if (settled && h.drawing === p) return;
  }
}

// The viewer's ready(): it resolves once every panel on screen has its model in and drawn (each host's `shown`, then
// the layers its view still draws, its `drawing`, then its panel's settle()) or its picture shown (a host with `picture`, `shown` alone), and fails when one cannot be, with that panel's error (stop(h, error) stops the view first) or
// the one a stopped panel stopped with. hosts() are the hosts of the panels on screen by index, undefined for one not
// given yet (a slot gives its host a moment after the viewer is on screen, and not always before the slot after it);
// subscribe(fn) calls fn after each change of them (and each camera drawn) and answers the call that stops it. A host
// whose panel never opened (its slot left before it had one) is a panel gone, as one not given is: ready() waits for
// the hosts to change, for `bound` ms at most from the moment it first saw those hosts with one missing (a clock that
// only goes forward), then fails with "not on screen".
export function waitReady({ hosts, subscribe, stop, bound = ON_SCREEN }) {
  const changed = (now) => hosts().some((h, i) => h !== now[i]);
  // the next change of the hosts (or a camera drawn, after which ready() looks again), or `ms` later
  const nextChange = (ms) =>
    new Promise((resolve) => {
      const done = () => {
        clearTimeout(timer);
        off();
        resolve();
      };
      const timer = setTimeout(done, ms);
      const off = subscribe(done);
    });
  return async () => {
    // the hosts seen with one missing, and when the wait for them to change ends
    let waiting = null;
    for (;;) {
      const now = hosts();
      if (now.every(Boolean)) {
        await Promise.all(now.map((h) => h.shown));
        if (changed(now)) continue;
        if (now.every((h) => h.panel || h.stopped || h.picture)) {
          for (const h of now) {
            if (h.picture) continue;
            // a layer of the view the panel still draws (model-view.jsx: the concept picture), drawn anew while it is
            await drawn(h, subscribe);
            if (h.stopped) continue;
            await h.panel.settle().catch((e) => {
              stop(h, e);
              throw e;
            });
          }
          if (changed(now)) continue;
          // a view that stopped is not ready until Reload view makes it anew
          const halted = now.find((h) => h.stopped);
          if (halted) throw halted.stopped;
          return;
        }
      }
      if (!waiting || now.some((h, i) => h !== waiting.hosts[i])) waiting = { hosts: now, until: performance.now() + bound };
      const left = waiting.until - performance.now();
      if (left <= 0) throw new Error(NOT_HERE);
      await nextChange(left);
    }
  };
}
