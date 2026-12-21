// A factory of classic three's WebGLRenderer, with its three.
import * as THREE from "three";

export { THREE };

export function createRenderer(canvas) {
  const renderer = new THREE.WebGLRenderer({ canvas, antialias: true });
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  return renderer;
}
