// A renderer factory only as the default export: Spiffa uses it only when the owner's export map names it.
import * as THREE from "three/webgpu";

export { THREE };

export default async function (canvas) {
  const renderer = new THREE.WebGPURenderer({ canvas, antialias: true });
  await renderer.init();
  return renderer;
}
