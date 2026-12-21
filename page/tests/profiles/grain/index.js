// The grain profile: a look with fresh film grain on every picture it draws, as a film-look post pass
// seeds its grain from a count of its pictures. Its frame draws the scene through three's pass() over an opaque
// backdrop and the output transform, then adds grain to every pixel, backdrop and all, from a seed that changes on every
// renderFrame call, so even the canvas and an output target drawn in one frame differ by their grain. `grain` is its
// strength in display levels over 255 (0.06: up to 15 levels either way, two pictures up to 31 apart, as a real film-look
// pass measured up to 33); `blind` draws the backdrop and its grain alone, without the scene and Spiffa's models.
// window.__grainTargets lists the size ("64x64") of each output target it drew into, and window.__grainCameras the
// camera's place ([x, y, z]) at each of those draws, for the probes' tests.
import * as THREE from "three/webgpu";
import { fract, mix, pass, rand, renderOutput, screenUV, uniform, vec2, vec3, vec4 } from "three/tsl";

export { THREE };

export const settings = { grain: 0.06, blind: false };

export async function createRenderer(canvas, { backend } = {}) {
  const renderer = new THREE.WebGPURenderer({ canvas, antialias: true, forceWebGL: backend === "webgl2" });
  await renderer.init();
  return renderer;
}

const BACKDROP = vec3(0.2, 0.25, 0.3);

// the grain pass of a renderer, made for one scene, camera and blind
const pipelines = new WeakMap();
function pipelineFor(renderer, scene, camera, blind) {
  let made = pipelines.get(renderer);
  if (made?.scene !== scene || made?.camera !== camera || made?.blind !== blind) {
    made?.pipeline.dispose();
    const seed = uniform(0);
    const strength = uniform(0);
    let base = BACKDROP;
    if (!blind) {
      const color = pass(scene, camera).getTextureNode();
      base = mix(BACKDROP, color.rgb, color.a);
    }
    // new noise on every pixel for each seed, added to the picture as it shows
    const noise = rand(fract(screenUV.add(vec2(seed.mul(0.618034), seed.mul(0.414214))))).sub(0.5).mul(strength.mul(2));
    const pipeline = new THREE.RenderPipeline(renderer, vec4(renderOutput(vec4(base, 1)).rgb.add(noise), 1));
    pipeline.outputColorTransform = false;
    made = { scene, camera, blind, seed, strength, pipeline };
    pipelines.set(renderer, made);
  }
  return made;
}

// the frame into target (an output target) or onto the canvas, with grain no picture before it had
export function renderFrame({ renderer, scene, camera, settings: given }, target = null) {
  const made = pipelineFor(renderer, scene, camera, given.blind);
  if (target) {
    (globalThis.__grainTargets ??= []).push(`${target.width}x${target.height}`);
    (globalThis.__grainCameras ??= []).push(camera.position.toArray());
  }
  made.seed.value++;
  made.strength.value = given.grain;
  const before = renderer.getOutputRenderTarget();
  renderer.setOutputRenderTarget(target);
  try {
    made.pipeline.render();
  } finally {
    renderer.setOutputRenderTarget(before);
  }
}
