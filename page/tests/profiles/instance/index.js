// One renderer handed over as it is, on a canvas of its own, with its three.
import * as THREE from "three/webgpu";

export { THREE };

export const renderer = new THREE.WebGPURenderer({ antialias: true });
renderer.toneMapping = THREE.ACESFilmicToneMapping;
