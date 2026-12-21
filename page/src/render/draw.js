// How a panel draws: the hooks' contexts, the first view, the cameras' projections for a size, and
// the frames the panel and its readback draw: the plain render, the look's frame, the plain render into an output
// target, and the pixels-only form's picture. `s` is a panel's state (panel.js start).
import { FOV } from "./constants.js";
import { showNodes } from "./lod.js";

export const stageContext = (s) => ({ THREE: s.T, renderer: s.renderer, camera: s.perspective, settings: s.settings, bounds: s.bounds });

// the level each placed model shows (panel.js chooseLevels): the visibility of its levels' nodes set again before every
// draw of the look, which its frame before may have changed (lod.js showNodes)
export function showLevels(s) {
  for (const p of s.placed ?? []) if (p.shows) showNodes(p.instance, p.shows);
}
// what the look's renderFrame and capture are given: the levels shown, set just before (showLevels), and ctx.lod,
// {mode: 'level' | 'auto' | 'game', shown: {[modelId]: key}}
const NO_LEVELS = { mode: "level", shown: {} };
export function frameContext(s) {
  showLevels(s);
  return { ...stageContext(s), scene: s.scene, camera: s.camera, lod: s.lodContext ?? NO_LEVELS };
}
// what withState keeps of the panel besides its renderer and scene: its camera, its kit Group, its ClippingGroups (the
// models' and the kit's, on a WebGPURenderer), and the call that makes its canvas a shared renderer's own
export const partsOf = (s) => ({ camera: s.camera, kit: s.kit, clipping: [s.models, s.kit].filter((group) => group.isClippingGroup), use: s.use });

// Where a panel's section draws: in the look's own frame, or on clay in Spiffa's override view where the
// look cannot clip: the pixels-only form, a renderer Spiffa has no way to clip, a look that failed the clipping probe.
export const onClay = (s) => !!s.section && s.plan.drawsIn === "profile" && (s.kind === "pixels" || !s.cuts || s.probes?.clipping.ok === false);
export const lookSection = (s) => (onClay(s) ? null : s.section);

// ---- The first view (ui-spec.md section 18), the one source for the panel's first frame and the viewer's camera rig

// the perspective camera's vertical field of view, in degrees (constants.js)
export { FOV };
// the first view: from the front-left (+Z is the model's front, +X its left), 35° round from the front and 10° above,
// with room around everything placed
const AZIMUTH = 35;
const ELEVATION = 10;
const MARGIN = 1.15;

// firstView(bounds, aspect) → {position, target, fov}: the first view of bounds {min, max} (null, or a box of no size:
// a metre round its centre) in a view of width / height = aspect
export function firstView(bounds, aspect) {
  const { min, max } = bounds ?? { min: [0, 0, 0], max: [0, 0, 0] };
  const center = min.map((v, i) => (v + max[i]) / 2);
  const radius = Math.hypot(...max.map((v, i) => v - min[i])) / 2 || 1;
  const vertical = (FOV * Math.PI) / 360;
  const half = Math.min(vertical, Math.atan(Math.tan(vertical) * aspect));
  const distance = (radius / Math.sin(half)) * MARGIN;
  const [azimuth, elevation] = [AZIMUTH, ELEVATION].map((degrees) => (degrees * Math.PI) / 180);
  const way = [Math.sin(azimuth) * Math.cos(elevation), Math.sin(elevation), Math.cos(azimuth) * Math.cos(elevation)];
  return { position: center.map((c, i) => c + way[i] * distance), target: center, fov: FOV };
}

// the cameras' projections for an aspect; the orthographic one shows at the target what the perspective one does
export function aim(s, aspect) {
  const distance = s.perspective.position.distanceTo(s.target) || 1;
  const half = distance * Math.tan((s.perspective.fov * Math.PI) / 360);
  s.perspective.aspect = aspect;
  Object.assign(s.orthographic, { left: -half * aspect, right: half * aspect, top: half, bottom: -half, near: s.perspective.near, far: s.perspective.far });
  s.orthographic.position.copy(s.perspective.position);
  s.orthographic.quaternion.copy(s.perspective.quaternion);
  s.perspective.updateProjectionMatrix();
  s.orthographic.updateProjectionMatrix();
}

// ---- A panel's look, drawn once per frame of its borrowed renderer
//
// A node renderer (three's WebGPURenderer) numbers the frames of its own animation loop in renderer.info.frame, and a
// node that updates once per frame draws again only in the next one: three's pass() (PassNode) draws its scene once
// per frame, so a second draw of the look within one frame would show the first one's scene. anew(s, draw) runs draw,
// a draw of the panel's look on its borrowed renderer (a frame, a probe's, a capture's), in a frame of that renderer
// in which Spiffa has not drawn this panel's look yet, waiting for the next animation frame when it has. Each panel
// counts its own draws: the panels a renderer draws scissored (one scene and camera each) all draw in one frame. While
// the page is hidden the browser runs no animation frames, and the draw waits with the renderer's loop. A loop that
// runs needs two animation frames at most (Spiffa's callback may come before the renderer's in a frame); one that does
// not run gets no more.
const lookFrames = new WeakMap();
const MOST_WAITED = 3;
const nextAnimationFrame = () => new Promise((resolve) => requestAnimationFrame(resolve));

export async function anew(s, draw) {
  const { renderer } = s;
  const counted = (s.kind === "factory" || s.kind === "instance") && renderer.isWebGPURenderer && typeof renderer.info?.frame === "number";
  if (!counted) return draw();
  for (let waited = 0; waited < MOST_WAITED && lookFrames.get(s) === renderer.info.frame; waited++) await nextAnimationFrame();
  try {
    return await draw();
  } finally {
    // frame 0: the renderer's loop has not started, so nothing of the look has drawn yet
    if (renderer.info.frame > 0) lookFrames.set(s, renderer.info.frame);
  }
}

export function drawPlain(s) {
  showLevels(s);
  return s.renderer.render(s.scene, s.camera);
}
// the look's frame: renderFrame with perspective cameras only, so in an orthographic view the plain render draws
export const drawLook = (s) => (s.found?.frame && s.camera.isPerspectiveCamera ? s.found.frame(frameContext(s), null) : drawPlain(s));

export function drawInto(s, target) {
  s.renderer.setOutputRenderTarget(target);
  drawPlain(s);
  s.renderer.setOutputRenderTarget(null);
}

// the pixels-only form's picture at size, the camera's aspect set for it first
export async function drawPixels(s, size) {
  showLevels(s);
  aim(s, size.width / size.height);
  try {
    return await s.found.pixels(s.scene, s.camera, size);
  } finally {
    aim(s, s.size.width / s.size.height);
  }
}
