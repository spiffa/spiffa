// withState(renderer, scene, fn): everything the kit touches on a borrowed renderer and its scene goes through this one
// helper: the probes, captures, the layers in the look's own render call and the shared canvas. It
// saves the state below, runs fn, and puts it back, also when fn throws.
//   - the renderer: autoClear, the render target, the output render target, viewport, scissor and scissorTest, clear
//     colour and alpha, toneMapping, toneMappingExposure, outputColorSpace, shadowMap.enabled, size and pixel ratio
//   - the scene: background, backgroundIntensity, environment, environmentIntensity, fog, and the kit Group's children
//   - the camera's layers
//   - the clipping: the ClippingGroups' enabled, clippingPlanes and clipIntersection (the panel's models and kit
//     Group); on a classic WebGLRenderer the materials' clippingPlanes and localClippingEnabled
// It reads and writes only through the renderer's public API, whichever copy of three made it (Spiffa's Vector2, Vector4
// and Color serve as targets: three copies into them by their fields).
//
// A section that holds a renderer's state, and every frame drawn with it, runs alone on that renderer (exclusive):
// Spiffa's shared renderer keeps a size, pixel ratio, viewport and scissor per canvas, so another panel's frame drawn
// while a section waits (for its pixels, say) would switch the canvas, and the section's restore would then write its
// panel's state onto the other's canvas.
import { Color, Vector2, Vector4 } from "three/webgpu";

const SCENE_FIELDS = ["background", "backgroundIntensity", "environment", "environmentIntensity", "fog"];

// readState answers the state withState keeps; parts names the panel's camera, kit Group and ClippingGroups (a list)
// when it has them.
function readState(renderer, scene, { camera, kit, clipping = [] } = {}) {
  const materialPlanes = new Map();
  if (renderer.isWebGLRenderer) scene?.traverse((o) => [o.material].flat().forEach((m) => m && materialPlanes.set(m, m.clippingPlanes)));
  return {
    autoClear: renderer.autoClear,
    renderTarget: renderer.getRenderTarget(),
    outputRenderTarget: renderer.getOutputRenderTarget?.() ?? null,
    viewport: renderer.getViewport(new Vector4()),
    scissor: renderer.getScissor(new Vector4()),
    scissorTest: renderer.getScissorTest(),
    clearColor: renderer.getClearColor(new Color()),
    clearAlpha: renderer.getClearAlpha(),
    toneMapping: renderer.toneMapping,
    toneMappingExposure: renderer.toneMappingExposure,
    outputColorSpace: renderer.outputColorSpace,
    shadowMap: renderer.shadowMap.enabled,
    size: renderer.getSize(new Vector2()),
    pixelRatio: renderer.getPixelRatio(),
    localClippingEnabled: renderer.localClippingEnabled,
    scene: Object.fromEntries(SCENE_FIELDS.map((k) => [k, scene?.[k]])),
    kit: kit ? [...kit.children] : null,
    layers: camera ? camera.layers.mask : null,
    clipping: clipping.map((group) => ({ group, enabled: group.enabled, clippingPlanes: group.clippingPlanes, clipIntersection: group.clipIntersection })),
    materialPlanes,
  };
}

function restore(renderer, scene, state, { camera, kit }) {
  renderer.autoClear = state.autoClear;
  renderer.setRenderTarget(state.renderTarget);
  renderer.setOutputRenderTarget?.(state.outputRenderTarget);
  if (renderer.getPixelRatio() !== state.pixelRatio) renderer.setPixelRatio(state.pixelRatio);
  if (!renderer.getSize(new Vector2()).equals(state.size)) renderer.setSize(state.size.x, state.size.y, false);
  renderer.setViewport(state.viewport);
  renderer.setScissor(state.scissor);
  renderer.setScissorTest(state.scissorTest);
  renderer.setClearColor(state.clearColor, state.clearAlpha);
  renderer.toneMapping = state.toneMapping;
  renderer.toneMappingExposure = state.toneMappingExposure;
  renderer.outputColorSpace = state.outputColorSpace;
  renderer.shadowMap.enabled = state.shadowMap;
  if (state.localClippingEnabled !== undefined) renderer.localClippingEnabled = state.localClippingEnabled;
  if (scene) for (const k of SCENE_FIELDS) if (scene[k] !== state.scene[k]) scene[k] = state.scene[k];
  if (kit) {
    for (const child of [...kit.children]) if (!state.kit.includes(child)) kit.remove(child);
    for (const child of state.kit) if (child.parent !== kit) kit.add(child);
  }
  if (camera) camera.layers.mask = state.layers;
  for (const { group, ...saved } of state.clipping) Object.assign(group, saved);
  state.materialPlanes.forEach((planes, m) => {
    if (m.clippingPlanes === planes) return;
    m.clippingPlanes = planes;
    m.needsUpdate = true;
  });
}

// what an object is in stateOf: its uuid, else a name of Spiffa's own
const names = new WeakMap();
let named = 0;
function who(value) {
  if (!value || typeof value !== "object") return value ?? null;
  if (value.uuid) return value.uuid;
  if (!names.has(value)) names.set(value, `#${++named}`);
  return names.get(value);
}

// stateOf(renderer, scene, parts) answers the state withState keeps as plain data, each object by who it is, for a test
// (or Spiffa's diagnostics) to compare before and after.
export function stateOf(renderer, scene, parts = {}) {
  const plain = {};
  for (const [key, value] of Object.entries(readState(renderer, scene, parts))) {
    if (typeof value?.toArray === "function") plain[key] = value.toArray();
    else if (key === "scene") plain.scene = Object.fromEntries(Object.entries(value).map(([k, v]) => [k, who(v)]));
    else if (key === "kit") plain.kit = value && value.map(who);
    else if (key === "clipping") plain.clipping = value.map(({ group, clippingPlanes, ...rest }) => ({ group: who(group), ...rest, clippingPlanes: who(clippingPlanes) }));
    else if (key === "materialPlanes") plain.materialPlanes = [...value].map(([material, planes]) => [who(material), who(planes)]);
    else plain[key] = who(value);
  }
  return plain;
}

// what runs on each renderer: the last section or frame queued on it
const sections = new WeakMap();

// exclusive(renderer, fn) runs fn once every section and frame queued before it on renderer has ended, and answers what
// fn answers. Without a renderer (the pixels-only form) fn runs at once.
export function exclusive(renderer, fn) {
  if (!renderer) return Promise.resolve().then(fn);
  const done = (sections.get(renderer) ?? Promise.resolve()).then(fn);
  sections.set(
    renderer,
    done.then(
      () => {},
      () => {},
    ),
  );
  return done;
}

// withState runs fn() alone on the renderer with the state saved, and answers what it answers. parts.use, when given,
// makes the panel's canvas the one a shared renderer draws on, before the state is read.
export function withState(renderer, scene, fn, parts = {}) {
  return exclusive(renderer, async () => {
    parts.use?.();
    const state = readState(renderer, scene, parts);
    try {
      return await fn();
    } finally {
      restore(renderer, scene, state, parts);
    }
  });
}
