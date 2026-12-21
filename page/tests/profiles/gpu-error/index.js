// A look whose stage holds a mesh the GPU refuses to draw: its material reads nine vertex attributes besides the
// position, each in a buffer of its own, past WebGPU's least maxVertexBuffers (8). three makes the pipeline inside an
// error scope of its own, logs the validation error and skips the mesh, so nothing throws: the error only reaches Spiffa
// from the device (render/gpu-errors.js). On WebGL2 the mesh draws.
import * as THREE from 'three/webgpu';
import { attribute, float, vec4 } from 'three/tsl';
export { THREE };

export async function createRenderer(canvas, { backend } = {}) {
  const r = new THREE.WebGPURenderer({ canvas, antialias: true, forceWebGL: backend === 'webgl2' });
  r.toneMapping = THREE.ACESFilmicToneMapping;
  await r.init();
  return r;
}

const BUFFERS = 9;

export function setupScene(scene) {
  const geometry = new THREE.BoxGeometry(0.2, 0.2, 0.2);
  geometry.deleteAttribute('normal');
  geometry.deleteAttribute('uv');
  const count = geometry.getAttribute('position').count;
  let sum = float(0);
  for (let i = 0; i < BUFFERS; i++) {
    geometry.setAttribute(`a${i}`, new THREE.BufferAttribute(new Float32Array(count).fill(1 / BUFFERS), 1));
    sum = sum.add(attribute(`a${i}`, 'float'));
  }
  const material = new THREE.MeshBasicNodeMaterial();
  material.colorNode = vec4(sum, sum.mul(0.5), 0, 1);
  const mesh = new THREE.Mesh(geometry, material);
  mesh.name = 'refused';
  mesh.position.set(0, 0.1, 0);
  scene.add(mesh);
  return {
    dispose() {
      scene.remove(mesh);
      geometry.dispose();
      material.dispose();
    },
  };
}
