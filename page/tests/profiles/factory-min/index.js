// The least a user hands over (render-profiles.md, *The least you hand over*): a renderer factory and its three.
import * as THREE from 'three/webgpu';
export { THREE };
export async function createRenderer(canvas) {
  const r = new THREE.WebGPURenderer({ canvas, antialias: true });
  r.toneMapping = THREE.ACESFilmicToneMapping;
  await r.init();
  return r;
}
