// A renderer factory on another three, 0.186.1 (REVISION '186'), with its three.
import * as THREE from "three-r186/webgpu";

export { THREE };

export async function createRenderer(canvas) {
  const renderer = new THREE.WebGPURenderer({ canvas, antialias: true });
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  await renderer.init();
  return renderer;
}
