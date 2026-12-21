// A panel's kit orchestration, apart from panel.js (B and C are two of the places kit.js lists): the override
// view in the panel's place (B), the ghost, another model as a layer in the look's own render call (C), and what the
// look's frames cost. `s` is a panel's state (panel.js start); kit.js holds what they draw with.
import { clone as cloneSkinned } from "three/addons/utils/SkeletonUtils.js";
import { applyThreeSettings } from "./defaults.js";
import { WORDS } from "./detect.js";
import { anew, drawLook, lookSection, onClay, partsOf } from "./draw.js";
import { canvasView, dressGhost, drawOverride, ownView, putLayers, putSection } from "./kit.js";
import { showNodes } from "./lod.js";
import { rehome, syncBack } from "./rehome.js";
import { exclusive, withState } from "./with-state.js";

// ---- Placing models

// a model where its item puts it: position [x, y, z] in metres, yaw in degrees round +Y, a uniform scale
export function place(object, { position = [0, 0, 0], yaw = 0, scale = 1 }) {
  object.position.set(...position);
  object.rotation.set(0, (yaw * Math.PI) / 180, 0);
  object.scale.setScalar(scale);
}

// the rest pose: each node's transform and each mesh's morph weights as loaded
export function restOf(root) {
  const rest = new Map();
  root.traverse((o) => rest.set(o, [o.position.clone(), o.quaternion.clone(), o.scale.clone(), o.morphTargetInfluences?.slice()]));
  return rest;
}

// the bone matrices of root's skinned meshes, made now from its bones as they stand: three's node renderer makes them
// only once per frame of its own loop, so a draw after a pose or a part moved in the same frame would show the bones
// where the frame's first draw found them
export function updateSkins(root) {
  root.updateMatrixWorld(true);
  root.traverse((o) => o.isSkinnedMesh && o.skeleton.update());
}

// ---- B. The override view in the panel's place: Spiffa's original graph on Spiffa's own renderer

// the override view that shows in the panel: the one asked for, else clay while a section the look cannot clip is on
// ('none': the look)
export const overrideShown = (s) => (s.override !== "none" ? s.override : onClay(s) ? "clay" : "none");
// why a section shows on clay
export const clayWords = (s) => (s.kind === "pixels" ? WORDS.pictures : WORDS.clipping);
// where the panel's override view draws: in Three.js its own renderer and canvas, else Spiffa's canvas in its place
export const viewOf = (s) => (s.plan.drawsIn === "three" ? ownView(s) : s.overrideView);

// Spiffa's original graph of what is placed, posed as the panel's instances and at the level each shows, in Spiffa's own
// scene (in Three.js the drawn graph itself): {scene, roots}
export function originals(s) {
  const roots = s.placed.map((p) => p.original);
  const three = s.plan.drawsIn === "three";
  if (!three) {
    for (const child of [...s.originalModels.children]) if (!roots.includes(child)) s.originalModels.remove(child);
    for (const p of s.placed) {
      syncBack(p.instance, p.original);
      updateSkins(p.original);
      if (p.original.parent !== s.originalModels) s.originalModels.add(p.original);
    }
  }
  // the level each shows (draw.js showLevels), whatever the look's last frame left on its instance
  for (const p of s.placed) if (p.shows) showNodes(p.original, p.shows);
  return { scene: three ? s.scene : s.originals, roots };
}

// puts the override view in the panel's place while one shows, else the look back; resized(s) sizes what shows
export async function showOverride(s, { backend, onLost, resized }) {
  if (s.plan.drawsIn === "three") return;
  const on = overrideShown(s) !== "none";
  if (on && !s.overrideView) {
    s.overrideView = await canvasView(s.display, { scene: s.originals, models: s.originalModels, kit: s.originalKit }, { backend, onLost });
    s.observer.observe(s.overrideView.canvas);
  }
  s.overrideView?.show(on);
  await resized(s);
}

// a frame of the override view: the look draws nothing while it fills the panel
export function drawOverridden(s) {
  const view = viewOf(s);
  const { roots } = originals(s);
  return exclusive(view.renderer, () => {
    view.use?.();
    view.fit?.(s.size);
    drawOverride(view, roots, overrideShown(s), s.camera, null, s.section);
  });
}

// ---- C. The ghost: another model over the look, in its own render call

// the ghost of the loaded source in s: Spiffa's own copy of that model, rehomed as the panel's models are, in the kit's
// ghost material, placed as `item` says: {item, source, instance, rest}
export function makeGhost(s, source, item) {
  const instance = dressGhost(s.plan.rehomed ? rehome(source.root, s.T) : cloneSkinned(source.root), s);
  place(instance, item);
  return { item, source, instance, rest: restOf(instance) };
}

// frees what the ghost in s holds of its own: a rehomed ghost's geometry
export function freeGhost(s) {
  if (s.ghost && s.plan.rehomed) s.ghost.instance.traverse((o) => o.geometry?.dispose());
}

// ---- Frame cost

// measureLook(s, {frames, pixelRatio}) → {msPerFrame, frames, backend, gpuWait}: the look drawn `frames` times through
// its renderer as a panel frame draws it (with the kit's layers and the section), at the panel's size and pixelRatio,
// each frame timed from its draw until the GPU has done it: on WebGPU until device.queue.onSubmittedWorkDone()
// (gpuWait 'queue'), else until a read of one pixel of a target of Spiffa's own, which waits for every draw before it
// ('read'). The time a node renderer's look waits for its loop's next frame (draw.js anew) is not counted. A
// pixels-only module hands back finished pictures, whose cost Spiffa cannot see: refused with its words.
export async function measureLook(s, { frames, pixelRatio }) {
  if (s.kind === "pixels") throw new Error(WORDS.pictures);
  const { renderer } = s;
  const onQueue = !!renderer.backend?.isWebGPUBackend;
  const pixel = onQueue ? null : renderer.isWebGLRenderer ? new s.T.WebGLRenderTarget(1, 1) : new s.T.RenderTarget(1, 1);
  const done = () => {
    if (onQueue) return renderer.backend.device.queue.onSubmittedWorkDone();
    return renderer.isWebGLRenderer ? renderer.readRenderTargetPixelsAsync(pixel, 0, 0, 1, 1, new Uint8Array(4)) : renderer.readRenderTargetPixelsAsync(pixel, 0, 0, 1, 1);
  };
  let spent = 0;
  try {
    await withState(
      renderer,
      s.scene,
      async () => {
        if (pixel) renderer.initRenderTarget(pixel);
        // a scissored group draws the panel in its box on the group's canvas
        const box = s.share?.box(s);
        if (box) box();
        else if (!s.share) {
          renderer.setPixelRatio(pixelRatio);
          renderer.setSize(s.size.width, s.size.height, false);
        }
        if (s.plan.drawsIn === "three") applyThreeSettings(renderer, s.settings);
        putLayers(s);
        const cut = lookSection(s);
        const uncut = cut && putSection(s, cut);
        try {
          for (let i = 0; i < frames; i++) {
            await anew(s, async () => {
              const start = performance.now();
              await drawLook(s);
              await done();
              spent += performance.now() - start;
            });
          }
        } finally {
          uncut?.();
        }
      },
      partsOf(s),
    );
  } finally {
    pixel?.dispose();
  }
  return { msPerFrame: spent / frames, frames, backend: onQueue ? "WebGPU" : "WebGL2", gpuWait: onQueue ? "queue" : "read" };
}
