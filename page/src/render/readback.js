// Readback (kit.js, D) and the behaviour probes that read the look back: RGBA bytes, top row first, straight alpha, of
// a panel's view at a size (the look with the kit's layers, or an override view), and the probes run once a model with
// something to draw is placed. Everything they touch on a borrowed renderer and its scene goes through withState, and
// each draw of the look comes in a frame of that renderer in which the panel has not drawn it yet (draw.js anew), but
// for the frame probe's draws into its output targets, which share the frame of its draw on the canvas (frameReadings).
// `s` is a panel's state (panel.js start).
import { RenderTarget, Vector3 } from "three/webgpu";
import { applyThreeSettings } from "./defaults.js";
import { PROBE_SIZE, blank, clippingProbe, runProbes } from "./detect.js";
import { aim, anew, drawInto, drawPixels, drawPlain, firstView, frameContext, lookSection, partsOf } from "./draw.js";
import { drawOverride, putLayers, putSection } from "./kit.js";
import { exclusive, withState } from "./with-state.js";

// the phone, where no capture target is kept between captures
const PHONE = "(max-width: 767px)";

// frees a picture once Spiffa has drawn it: an ImageBitmap a hook handed over, or one Spiffa made, is closed
export function drawn(picture) {
  if (picture instanceof ImageBitmap) picture.close();
}

// RGBA bytes, top row first, from whatever a picture came as: ImageData, a Blob, a canvas or bitmap, or bytes
export async function rgbaOf(picture, width, height) {
  if (picture instanceof ImageData) return { data: picture.data, width: picture.width, height: picture.height };
  if (ArrayBuffer.isView(picture) || picture instanceof ArrayBuffer) {
    const data = new Uint8ClampedArray(picture.buffer ?? picture, picture.byteOffset ?? 0, width * height * 4);
    return { data, width, height };
  }
  const bitmap = picture instanceof Blob ? await createImageBitmap(picture) : picture;
  const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
  const context = canvas.getContext("2d");
  context.drawImage(bitmap, 0, 0);
  const { width: w, height: h } = bitmap;
  drawn(bitmap);
  return { data: context.getImageData(0, 0, w, h).data, width: w, height: h };
}

// a canvas's pixels, read in the task that drew it
export function readCanvas(canvas, width = canvas.width, height = canvas.height) {
  const copy = new OffscreenCanvas(width, height);
  const context = copy.getContext("2d", { willReadFrequently: true });
  context.drawImage(canvas, 0, 0, width, height);
  return context.getImageData(0, 0, width, height).data;
}

// the pixels draw() (a frame, sync or async) leaves on canvas, read in the task that drew them: the browser may show and
// clear a canvas once that task ends. null when draw() waited for a later task (a timer, the GPU, an event) before it
// settled, so the canvas can no longer be trusted: a message posted before draw() arrives in a later task.
async function drawnOnCanvas(draw, canvas) {
  const channel = new MessageChannel();
  let later = false;
  channel.port1.onmessage = () => (later = true);
  channel.port2.postMessage(null);
  try {
    const done = draw();
    if (done?.then) await done;
    return later ? null : readCanvas(canvas);
  } finally {
    channel.port1.close();
  }
}

// RGBA bytes with their colours multiplied by their alpha: a 2D context reads a canvas back unmultiplied, while a render
// target holds what blending and multisampling left, its colours already multiplied (an antialiased edge on a
// transparent background)
function premultiplied(data) {
  const out = new Uint8ClampedArray(data.length);
  for (let i = 0; i < data.length; i += 4) {
    const alpha = data[i + 3];
    for (let c = 0; c < 3; c++) out[i + c] = Math.round((data[i + c] * alpha) / 255);
    out[i + 3] = alpha;
  }
  return out;
}

// readTarget(renderer, target, width, height, {straight}): an output target's RGBA bytes, top row first (a WebGL2
// backend reads its rows bottom first). A target holds what blending and multisampling left, its colours multiplied by
// alpha; straight (the default) divides them out again, as a PNG and a profile's capture hold them, so an antialiased
// edge on a transparent background keeps its colour; the frame probe compares them multiplied.
async function readTarget(renderer, target, width, height, { straight = true } = {}) {
  const read = await renderer.readRenderTargetPixelsAsync(target, 0, 0, width, height);
  const row = width * 4;
  const flip = renderer.backend.isWebGLBackend;
  const out = new Uint8ClampedArray(row * height);
  for (let y = 0; y < height; y++) out.set(read.subarray(y * row, (y + 1) * row), (flip ? height - 1 - y : y) * row);
  if (!straight) return out;
  for (let i = 0; i < out.length; i += 4) {
    const alpha = out[i + 3];
    if (alpha === 0 || alpha === 255) continue;
    for (let c = 0; c < 3; c++) out[i + c] = Math.round((out[i + c] * 255) / alpha);
  }
  return out;
}

// the capture target of a size from targets, made once per size, and what lets it go after the capture: on the phone
// it is freed
function targetFor(targets, Target, width, height) {
  const key = `${width}x${height}`;
  if (!targets.has(key)) targets.set(key, new Target(width, height));
  const target = targets.get(key);
  const release = () => {
    if (!window.matchMedia(PHONE).matches) return;
    target.dispose();
    targets.delete(key);
  };
  return { target, release };
}

// readback(s, {width, height}, options): RGBA bytes, top row first, straight alpha, at width × height, and the size the
// look gave: {data, got, via}, the kit's layers and section in the picture as in the look (a pixels-only
// module has none). graded: whether renderFrame fills an output target (the frame probe's answer once it has run; the
// probes pass their own). asShown: when it does not, the frame is renderFrame on the canvas, as the panel shows it (the
// draw probe), not the plain render (captures). layers: false for the probes, which look at the look alone. section:
// the section that cuts it ({planes, caps}, or null), the panel's in the look by default (the clipping probe passes its
// own).
export async function readback(
  s,
  { width, height },
  { viaCapture = true, graded: frameGraded = s.probes?.frame.ok !== false, asShown = false, layers = true, section = lookSection(s) } = {},
) {
  const aspect = s.size.width / s.size.height;
  try {
    aim(s, width / height);
    if (s.kind === "pixels") {
      const picture = await drawPixels(s, { width, height, pixelRatio: 1 });
      const got = { width: picture.width, height: picture.height };
      const data = readCanvas(picture, width, height);
      drawn(picture);
      return { data, got, via: "pixels" };
    }
    // Spiffa's shared renderer keeps a size, pixel ratio, viewport and scissor per canvas: withState makes its canvas this
    // panel's before it reads them, or it would put another panel's on this one
    return await withState(
      s.renderer,
      s.scene,
      async () => {
        if (layers) putLayers(s);
        const uncut = section && putSection(s, section);
        try {
          return await drawAndRead(s, { width, height }, { viaCapture, frameGraded, asShown });
        } finally {
          uncut?.();
        }
      },
      partsOf(s),
    );
  } finally {
    aim(s, aspect);
  }
}

// the look at width × height, read back inside withState: the profile's capture, or a frame of the panel's renderer
async function drawAndRead(s, { width, height }, { viaCapture, frameGraded, asShown }) {
  const asked = { width, height, pixelRatio: 1 };
  if (viaCapture && s.found?.capture && s.camera.isPerspectiveCamera && s.probes?.capture.ok !== false) {
    const { data, ...got } = await rgbaOf(await anew(s, () => s.found.capture(frameContext(s), asked)), width, height);
    if (got.width === width && got.height === height) return { data, got, via: "capture" };
    const scaled = new OffscreenCanvas(got.width, got.height);
    scaled.getContext("2d").putImageData(new ImageData(new Uint8ClampedArray(data), got.width, got.height), 0, 0);
    return { data: readCanvas(scaled, width, height), got, via: "capture" };
  }
  if (s.plan.drawsIn === "three") applyThreeSettings(s.renderer, s.settings);
  const framed = s.found?.frame && s.camera.isPerspectiveCamera;
  const graded = framed && frameGraded;
  if (s.renderer.isWebGPURenderer) {
    // a renderFrame that cannot fill an output target, read as shown: on the canvas at the size asked, read in the
    // task that drew it (a frame that throws fails the read), where Spiffa can read the canvas at all; else, and
    // for a frame that waits for a later task, the plain render into a target
    if (framed && !graded && asShown) {
      s.renderer.setPixelRatio(1);
      s.renderer.setSize(width, height, false);
      const shown = await anew(s, () => drawnOnCanvas(() => s.found.frame(frameContext(s), null), s.renderer.domElement));
      if (shown && s.canvasShows !== false) return { data: shown, got: { width, height }, via: "frame" };
    }
    const { target, release } = targetFor(s.targets, s.T.RenderTarget, width, height);
    await anew(s, () => (graded ? s.found.frame(frameContext(s), target) : drawInto(s, target)));
    const data = await readTarget(s.renderer, target, width, height);
    release();
    return { data, got: { width, height }, via: graded ? "frame" : "plain" };
  }
  // a classic WebGLRenderer: the frame into its canvas at the size asked, read in the task that drew it; a look
  // that waits for a later task before its frame settles is captured with the plain render
  s.renderer.setPixelRatio(1);
  s.renderer.setSize(width, height, false);
  const shown = graded ? await drawnOnCanvas(() => s.found.frame(frameContext(s), null), s.renderer.domElement) : null;
  if (shown) return { data: shown, got: { width, height }, via: "frame" };
  drawPlain(s);
  return { data: readCanvas(s.renderer.domElement), got: { width, height }, via: "plain" };
}

// readOverride(s, view, roots, kind, {width, height}): the picture of the override view kind, with the
// panel's section, read back from a target of Spiffa's own on Spiffa's own renderer; the borrowed renderer is not touched
export async function readOverride(s, view, roots, kind, { width, height }) {
  const aspect = s.size.width / s.size.height;
  try {
    aim(s, width / height);
    return await exclusive(view.renderer, async () => {
      view.use?.();
      const { target, release } = targetFor(view.targets, RenderTarget, width, height);
      drawOverride(view, roots, kind, s.camera, target, s.section);
      const data = await readTarget(view.renderer, target, width, height);
      release();
      return { data, got: { width, height }, via: "override" };
    });
  } finally {
    aim(s, aspect);
  }
}

// waiting(s): the panel has a model with something to draw and has not probed it: it waits for its canvas to have a
// size (a hidden container, the hidden panel of an A/B flip), and its ResizeObserver probes once one comes (panel.js)
export const waiting = (s) => !s.probes && s.plan.drawsIn === "profile" && s.placed.some((p) => p.info.bounds);

// a clipping probe that could not tell (no model pixel to measure): the panel probes again on its next model placed or
// its first section
const clippingUntold = (s) => s.probes?.draw.ok === true && s.probes.clipping.ok === null && !!s.cuts;

// probe(s) runs the behaviour probes once a model with something to draw is placed and the panel's canvas has a size,
// into s.probes; false when the look cannot draw Spiffa's model, with s.fallback saying why (the panel then redoes itself
// in Three.js). Every probe draws through the panel's perspective camera, the only kind renderFrame and capture are
// ever called with (an orthographic panel gets its camera back after them), and goes through withState. The probes
// judge the look at the framing they are made for (probeFraming), whatever the panel's camera: at a close-up camera (a
// hand, a neck, a shot after one) the model fills the picture, and the draw probe cannot tell a model filling it from
// a change of the whole picture under a look's grain. The panel's camera is put back as it was.
export async function probe(s) {
  if (!s.size || !s.placed.some((p) => p.info.bounds)) return true;
  if (!waiting(s) && !clippingUntold(s)) return true;
  const camera = s.camera;
  const { perspective: p, target } = s;
  const was = { position: p.position.clone(), quaternion: p.quaternion.clone(), up: p.up.clone(), fov: p.fov, near: p.near, far: p.far, aspect: p.aspect, target: target.clone() };
  s.camera = s.perspective;
  try {
    probeFraming(s);
    if (s.probes) s.probes = { ...s.probes, clipping: await clippingProbe(probeContext(s), s.probes.frame) };
    else s.probes = await runProbes(s.found, probeContext(s));
  } finally {
    s.camera = camera;
    p.position.copy(was.position);
    p.quaternion.copy(was.quaternion);
    p.up.copy(was.up);
    Object.assign(p, { fov: was.fov, near: was.near, far: was.far });
    target.copy(was.target);
    p.updateMatrixWorld();
    aim(s, was.aspect);
  }
  if (s.probes.renderer.ok === false || s.probes.draw.ok === false) {
    s.fallback = s.probes.renderer.words ?? s.probes.draw.words;
    return false;
  }
  return true;
}

// the probes' framing: the panel's first view of the bounds (draw.js firstView, the framing the probes are made for),
// its distance and field of view, at the probes' square picture, from the way the camera looks now, its depth range
// round it
function probeFraming(s) {
  const p = s.perspective;
  const aspect = PROBE_SIZE.width / PROBE_SIZE.height;
  const first = firstView(s.bounds, aspect);
  const center = new s.T.Vector3(...first.target);
  const distance = center.distanceTo(new s.T.Vector3(...first.position));
  const way = p.position.clone().sub(s.target);
  if (way.lengthSq() === 0) way.set(0, 0, 1);
  p.fov = first.fov;
  p.position.copy(center).addScaledVector(way.normalize(), distance);
  s.target.copy(center);
  p.lookAt(center);
  p.near = distance / 100;
  p.far = distance + Math.max(s.bounds.radius, 1) * 10;
  p.updateMatrixWorld();
  aim(s, aspect);
}

// what the probes are offered (detect.js runProbes)
function probeContext(s) {
  // the look as the panel draws it, without the kit: renderFrame into an output target, or on the canvas when it
  // cannot fill one
  const look = async (frame, section = null) =>
    (await readback(s, PROBE_SIZE, { viaCapture: false, graded: frame.ok !== false, asShown: true, layers: false, section })).data;
  return {
    renderer: s.renderer,
    look: async (withModels, frame) => {
      s.models.visible = withModels;
      try {
        return await look(frame);
      } finally {
        s.models.visible = true;
      }
    },
    cut: s.cuts && cutLine(s, (side, frame) => look(frame, { planes: [cutPlane(s, side)], caps: false })),
    // the profile's capture, the camera aimed at the size asked for as readback aims it
    capture: (size) =>
      withState(
        s.renderer,
        s.scene,
        async () => {
          aim(s, size.width / size.height);
          try {
            return await rgbaOf(await anew(s, () => s.found.capture(frameContext(s), { ...size, pixelRatio: 1 })), size.width, size.height);
          } finally {
            aim(s, s.size.width / s.size.height);
          }
        },
        partsOf(s),
      ),
    frameReadings: () => withState(s.renderer, s.scene, () => frameReadings(s), partsOf(s)),
  };
}

// The clipping probe's plane (detect.js runProbes) at PROBE_SIZE: through the camera (in an orthographic view, the
// direction it looks in) and the middle of what is placed, holding the camera's up, so it meets the picture in the
// upright line through the middle's pixel and every point on the ray of a pixel on one side of that line lies on one
// side of it. side -1 cuts away what shows left of the line, 1 what shows right of it.
function cutPlane(s, side) {
  const middle = new Vector3(...s.bounds.center);
  s.camera.updateMatrixWorld();
  const along = s.camera.isOrthographicCamera ? new Vector3(0, 0, -1).transformDirection(s.camera.matrixWorld) : middle.clone().sub(new Vector3().setFromMatrixPosition(s.camera.matrixWorld));
  const up = new Vector3().setFromMatrixColumn(s.camera.matrixWorld, 1);
  // along × up points right in the picture
  const normal = along.cross(up).normalize().multiplyScalar(-side);
  return [...normal.toArray(), -normal.dot(middle)];
}

// cutLine(s, read): the clipping probe's cut, {column, read}: where the plane meets the picture at PROBE_SIZE, its x in
// pixels from the left
function cutLine(s, read) {
  const aspect = s.size.width / s.size.height;
  aim(s, PROBE_SIZE.width / PROBE_SIZE.height);
  s.camera.updateMatrixWorld();
  const { x } = new Vector3(...s.bounds.center).project(s.camera);
  aim(s, aspect);
  return { column: ((x + 1) / 2) * PROBE_SIZE.width, read };
}

// the frame probe's readings (detect.js runProbes): one frame of the look on the canvas, read in the task that drew it,
// and the same frame into two output targets, inside withState, the second for the look's noise floor; all at
// PROBE_SIZE (the canvas is set to that size, and withState sets it back), so the probe holds two small targets, not
// two of the canvas's size. All come in one frame of the renderer's own loop: the targets' draws follow the canvas's
// without waiting (draw.js anew), and both are drawn before either is read, so a look that changes with three's `time`
// (film grain, say) shows one moment in all three, and a pass drawn once per frame shows the same scene in all; grain
// seeded per picture differs in each
async function frameReadings(s) {
  const { width, height } = PROBE_SIZE;
  s.renderer.setPixelRatio(1);
  s.renderer.setSize(width, height, false);
  aim(s, width / height);
  try {
    return await framesAtProbeSize(s, width, height);
  } finally {
    aim(s, s.size.width / s.size.height);
  }
}

async function framesAtProbeSize(s, width, height) {
  // a look whose first frames wait (for its pipelines, say) gets three tries to draw within one task
  let canvasPixels = null;
  for (let tries = 0; !canvasPixels && tries < 3; tries++) {
    canvasPixels = await anew(s, () => drawnOnCanvas(() => s.found.frame(frameContext(s), null), s.renderer.domElement));
  }
  // whether Spiffa can read this canvas at all: the plain render of the models, read in its task, is not blank
  // (the headless shell reads a WebGPU canvas as transparent black); the draw probe trusts the canvas only then
  const plain = await drawnOnCanvas(() => drawPlain(s), s.renderer.domElement).catch(() => null);
  s.canvasShows = !!plain && !blank(plain);
  const [target, again] = [new s.T.RenderTarget(width, height), new s.T.RenderTarget(width, height)];
  // three leaves the renderer's render target on the output target it last drew into (Renderer.render), where a look
  // that only sets its output target would draw again: each frame starts from the render target the first one did
  const start = s.renderer.getRenderTarget();
  for (const into of [target, again]) {
    s.renderer.setRenderTarget(start);
    await s.found.frame(frameContext(s), into);
  }
  const read = async (one) => {
    const pixels = await readTarget(s.renderer, one, width, height, { straight: false });
    one.dispose();
    return pixels;
  };
  return { canvas: canvasPixels && premultiplied(canvasPixels), target: await read(target), again: await read(again) };
}
