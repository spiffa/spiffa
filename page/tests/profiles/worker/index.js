// A profile that starts a module Worker from a file of its own build: profile.smoke.mjs adds it on its test Spiffa
// with worker.js and word.js beside this file, as a build leaves them, so Spiffa serves all three as the build's files
// (files.ServeBuildFile). Its renderer factory starts worker.js, which imports word.js beside it and posts its word;
// globalThis.__workerSaid holds what the worker posted, or why it did not run.
import * as THREE from "three/webgpu";
export { THREE };
export async function createRenderer(canvas) {
  globalThis.__workerSaid = new Promise((resolve) => {
    const worker = new Worker(new URL("./worker.js", import.meta.url), { type: "module" });
    worker.onmessage = (e) => resolve(e.data);
    worker.onerror = (e) => resolve(`the worker failed: ${e.message || "it did not load"}`);
  });
  const r = new THREE.WebGPURenderer({ canvas, antialias: true });
  await r.init();
  return r;
}
