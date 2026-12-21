// The fake profile: a game look with every hook a profile may have but capture, on its own
// three, so captures go through Spiffa's readback. Its stage is a coloured directional light, a stronger white sun from
// [-1, 1, 0] (the one Spiffa finds) and a grey ground disc (setting ground); its frame draws the scene, then a vignette
// pass; prepareModel tints every material, and never resolves while stall is on; poseModel drives Grip.L and Grip.R
// towards 1 under the look's rules (ruledMorphs), blending over dt and settling on a jump; createStand places a box
// per tree; pickLod takes the far file from 10 m. The tests build it with esbuild into tests/out/profiles/fake/
// (harness.mjs buildProfile), its three bundled with it.
// window.__fakeLoseDevice() tells each of its renderers that its device was lost; its own handler notes the loss in
// window.__fakeLost first. window.__fakeFrames counts its renderFrame calls; with window.__fakeAnimate set before a
// stage is made, the stage ticks (its key light's intensity moving with the time ticked), and each tick goes into
// window.__fakeTicks as [the stage's number, performance.now(), dt].
// window.__fakeFiles is the ctx.files its prepareModel was given last, and window.__fakePrepared the tint of each model
// it prepared, in order. window.__fakeLods lists what its pickLod was asked: {roles, distance, pixelHeight,
// viewportHeight, fov}. window.__fakeStands lists the stands it made:
// {count, levels (the roles given), nodes (each level's node paths of meshes, sorted), tint (the one prepareModel gave
// the first level), disposed}. window.__fakePoses lists what its poseModel was called with: {clip, time, dt, jump}.
// window.__fakePurposes lists the purpose each createRenderer call was given ('view' or 'capture').
// window.__fakeLod is the ctx.lod its renderFrame was given last; with the setting flipNodes on, its renderFrame sets
// every node of the models visible after it draws, as a look that switches nodes by its own rule does.
import * as THREE from "three/webgpu";
import { float, pass, screenUV, uniform, vec4 } from "three/tsl";

export { THREE };

export const meta = { title: "Fake look", source: "page/tests/profiles/fake" };

export const settings = { tint: "none", ignoreClipping: false, vignette: 0.3, ground: true, stall: false, flipNodes: false };
export const settingsSchema = {
  type: "object",
  properties: {
    tint: {
      type: "string",
      title: "Tint",
      oneOf: [
        { const: "none", title: "None" },
        { const: "red", title: "Red" },
        { const: "green", title: "Green" },
        { const: "blue", title: "Blue" },
      ],
    },
    ignoreClipping: { type: "boolean", title: "Ignore clipping" },
    vignette: { type: "number", title: "Vignette", minimum: 0, maximum: 1, multipleOf: 0.05 },
    ground: { type: "boolean", title: "Ground" },
    stall: { type: "boolean", title: "Stall" },
    flipNodes: { type: "boolean", title: "Flip nodes" },
  },
};

// the renderers it made that are not disposed yet
const renderers = new Set();

export async function createRenderer(canvas, { backend, purpose } = {}) {
  (globalThis.__fakePurposes ??= []).push(purpose);
  const renderer = new THREE.WebGPURenderer({ canvas, antialias: true, forceWebGL: backend === "webgl2" });
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  await renderer.init();
  renderer.onDeviceLost = (info) => (globalThis.__fakeLost ??= []).push({ who: "fake", message: info.message });
  renderers.add(renderer);
  const dispose = renderer.dispose.bind(renderer);
  renderer.dispose = () => {
    renderers.delete(renderer);
    return dispose();
  };
  return renderer;
}

globalThis.__fakeLoseDevice = () => {
  for (const renderer of renderers) renderer.onDeviceLost({ api: "WebGPU", message: "The fake profile's device was lost", reason: null });
};

// the stages made so far, which number them
let stages = 0;

export function setupScene(scene, { bounds, settings: given }) {
  const stage = ++stages;
  const light = new THREE.DirectionalLight(0xffc48a, 3);
  // the sun: the strongest directional light, from [-1, 1, 0]
  const sun = new THREE.DirectionalLight(0xffffff, 4);
  const ground = new THREE.Mesh(new THREE.CircleGeometry(1, 48), new THREE.MeshStandardMaterial({ color: 0x808080, roughness: 1 }));
  ground.rotation.x = -Math.PI / 2;
  const update = (now = given) => {
    const [x, y, z] = bounds.center;
    const r = Math.max(bounds.radius, 1);
    light.position.set(x + r * 2, y + r * 3, z + r * 2.5);
    light.target.position.set(x, y, z);
    sun.position.set(x - r * 3, y + r * 3, z);
    sun.target.position.set(x, y, z);
    ground.position.set(x, bounds.min[1], z);
    ground.scale.setScalar(r * 3);
    ground.visible = now.ground;
  };
  scene.add(light, light.target, sun, sun.target, ground);
  update();
  // ticking, the key light breathes with the stage's own time, so a frame shows how far its clock has run
  let time = 0;
  const tick = (dt) => {
    time += dt;
    light.intensity = 3 + Math.sin(time * 5);
    (globalThis.__fakeTicks ??= []).push([stage, performance.now(), dt]);
  };
  const ticks = globalThis.__fakeAnimate ? { tick } : {};
  return {
    update,
    ...ticks,
    dispose() {
      scene.remove(light, light.target, sun, sun.target, ground);
      light.dispose();
      sun.dispose();
      ground.geometry.dispose();
      ground.material.dispose();
    },
  };
}

// the vignette pass of a renderer, made for one scene and camera
const pipelines = new WeakMap();
function pipelineFor(renderer, scene, camera) {
  let made = pipelines.get(renderer);
  if (made?.scene !== scene || made?.camera !== camera) {
    made?.pipeline.dispose();
    const strength = uniform(settings.vignette);
    // three's pass() as it comes: it draws its scene once per frame of the renderer's own animation loop
    const color = pass(scene, camera).getTextureNode();
    const edge = screenUV.sub(0.5).length().mul(2);
    const fade = float(1).sub(strength.mul(edge.mul(edge))).max(0);
    made = { scene, camera, strength, pipeline: new THREE.RenderPipeline(renderer, vec4(color.rgb.mul(fade), color.a)) };
    pipelines.set(renderer, made);
  }
  return made;
}

// the scene, then the vignette, into target (an output target) or onto the canvas; with ignoreClipping every
// ClippingGroup in the scene is off for the call
export function renderFrame({ renderer, scene, camera, settings: given, lod }, target = null) {
  globalThis.__fakeFrames = (globalThis.__fakeFrames ?? 0) + 1;
  globalThis.__fakeLod = lod;
  const { pipeline, strength } = pipelineFor(renderer, scene, camera);
  strength.value = given.vignette;
  const off = [];
  if (given.ignoreClipping) scene.traverse((o) => o.isClippingGroup && o.enabled && off.push(o));
  for (const group of off) group.enabled = false;
  const before = renderer.getOutputRenderTarget();
  renderer.setOutputRenderTarget(target);
  try {
    pipeline.render();
  } finally {
    renderer.setOutputRenderTarget(before);
    for (const group of off) group.enabled = true;
  }
  if (given.flipNodes) scene.traverse((o) => o.userData.spiffaNode !== undefined && !o.isLight && (o.visible = true));
}

// each mesh's own material, and one material per tint
const own = new WeakMap();
const TINTS = { red: 0xd23c32, green: 0x3ca046, blue: 0x3c5ad2 };
const tints = new Map();
const tinted = (tint) => {
  if (!tints.has(tint)) tints.set(tint, new THREE.MeshStandardMaterial({ color: TINTS[tint], roughness: 0.6 }));
  return tints.get(tint);
};

export function prepareModel(root, { settings: given, files }) {
  if (given.stall) return new Promise(() => {});
  globalThis.__fakeFiles = files;
  (globalThis.__fakePrepared ??= []).push(given.tint);
  root.userData.fakeTint = given.tint;
  root.traverse((o) => {
    if (!o.isMesh) return;
    if (!own.has(o)) own.set(o, o.material);
    o.material = given.tint === "none" ? own.get(o) : tinted(given.tint);
  });
}

export function pickLod({ roles, distance, pixelHeight, viewportHeight, fov }) {
  (globalThis.__fakeLods ??= []).push({ roles, distance, pixelHeight, viewportHeight, fov });
  return distance < 10 ? "model" : "lod:far";
}

// the hand shapes its rules drive, and how fast they blend (per second, as the game's hand rules blend)
export const ruledMorphs = ["Grip.L", "Grip.R"];
const BLEND = 18;
// each model's grip as the rules left it last
const grips = new WeakMap();

export function poseModel(root, { clip, time, dt, jump }) {
  (globalThis.__fakePoses ??= []).push({ clip, time, dt, jump });
  const from = grips.get(root) ?? 0;
  const grip = jump ? 1 : from + (1 - from) * (1 - Math.exp(-dt * BLEND));
  grips.set(root, grip);
  root.traverse((o) => {
    for (const name of ruledMorphs) {
      const i = o.morphTargetDictionary?.[name];
      if (i !== undefined) o.morphTargetInfluences[i] = grip;
    }
  });
}

// the triangles of a level's meshes
function trianglesOf(root) {
  let count = 0;
  root.traverse((o) => o.isMesh && (count += (o.geometry.index ?? o.geometry.attributes.position).count / 3));
  return count;
}

// the node paths of a level's meshes, sorted
function nodesOf(root) {
  const paths = new Set();
  root.traverse((o) => o.isMesh && paths.add(o.userData.spiffaNode));
  return [...paths].sort();
}

// a box per tree, `height` high, placed by a small generator from `seed` in a field 12 m wide behind the model; every
// tree counts as drawn at the nearest level
export function createStand({ levels, count, seed, height: [low, high] }) {
  let state = seed >>> 0 || 1;
  const next = () => (state = (state * 1664525 + 1013904223) >>> 0) / 2 ** 32;
  const root = new THREE.Group();
  root.name = "fake-stand";
  const geometry = new THREE.BoxGeometry(0.4, 1, 0.4);
  const material = new THREE.MeshStandardMaterial({ color: 0x4f7a3a, roughness: 0.9 });
  for (let i = 0; i < count; i++) {
    const tree = new THREE.Mesh(geometry, material);
    const height = (low + (high - low) * next()) / 4;
    tree.scale.set(1, height, 1);
    tree.position.set(next() * 12 - 6, height / 2, -2 - next() * 8);
    root.add(tree);
  }
  const made = { count, levels: levels.map((l) => l.role), nodes: levels.map((l) => nodesOf(l.root)), tint: levels[0]?.root.userData.fakeTint, disposed: false };
  (globalThis.__fakeStands ??= []).push(made);
  const triangles = levels.map((l) => trianglesOf(l.root));
  return {
    root,
    info: {
      trees: count,
      levels: levels.map((l, i) => ({ role: l.role, triangles: triangles[i], view: i ? 0 : count, shadow: i ? 0 : count })),
      viewTriangles: count * (triangles[0] ?? 0),
      shadowTriangles: count * (triangles[0] ?? 0),
      wind: true,
    },
    dispose() {
      made.disposed = true;
      geometry.dispose();
      material.dispose();
    },
  };
}
