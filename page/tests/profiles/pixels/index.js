// The pixels-only form: a frame function that draws Spiffa's scene with a renderer of its own and hands back the
// picture. It draws at half the size it is asked for, so Spiffa has to scale it into the panel.
import * as THREE from "three/webgpu";

export { THREE };

let renderer;

export async function render(scene, camera, size) {
  if (!renderer) {
    renderer = new THREE.WebGPURenderer({ antialias: true });
    renderer.toneMapping = THREE.ACESFilmicToneMapping;
    await renderer.init();
  }
  renderer.setSize(Math.round(size.width / 2), Math.round(size.height / 2), false);
  renderer.render(scene, camera);
  return createImageBitmap(renderer.domElement);
}
