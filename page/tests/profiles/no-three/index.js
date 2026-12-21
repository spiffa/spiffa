// A renderer factory without its three: Spiffa's objects go into its renderer as they are.
import { ACESFilmicToneMapping, WebGPURenderer } from "three/webgpu";

export { REVISION } from "three/webgpu";

export async function createRenderer(canvas) {
  const renderer = new WebGPURenderer({ canvas, antialias: true });
  renderer.toneMapping = ACESFilmicToneMapping;
  await renderer.init();
  return renderer;
}
