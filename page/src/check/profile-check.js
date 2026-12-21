// The check page's script (/dist/profile-check.js, built with the page and served by Spiffa): Spiffa's render code, with
// Spiffa's three, driven through window.harness by derive/profile-check.mjs (`spiffa profile check`) and by Spiffa's own
// profile smoke, on the page derive/profile-check.html, which they serve on the Spiffa origin under /__check/.
import * as THREE from "three/webgpu";
import { HOOKS } from "../render/detect.js";
import { createPanel, openProfile } from "../render/panel.js";
import { checkDefaults, checkPresentation } from "./presentation.js";

// the WebGL contexts and WebGPU devices the page made, the look's among them, so that a check can lose them; held
// weakly, so that a context nothing else holds goes as it would
const contexts = new Set();
const getContext = HTMLCanvasElement.prototype.getContext;
HTMLCanvasElement.prototype.getContext = function (type, ...rest) {
  const made = getContext.call(this, type, ...rest);
  if (made && (type === "webgl2" || type === "webgl") && ![...contexts].some((r) => r.deref() === made)) contexts.add(new WeakRef(made));
  return made;
};
const devices = new Set();
if (globalThis.GPUAdapter) {
  const requestDevice = GPUAdapter.prototype.requestDevice;
  GPUAdapter.prototype.requestDevice = async function (...args) {
    const device = await requestDevice.apply(this, args);
    devices.add(new WeakRef(device));
    return device;
  };
}

const panels = {};
const profiles = {};
const lost = [];
// the GPU errors each panel heard (createPanel's onGpuError): [{on, message}]
const gpuErrors = [];

window.harness = {
  panels,
  lost,
  gpuErrors,
  // Spiffa's own three, the one its panels draw with
  three: THREE,
  // opens a panel on canvas #<on> with the module at entryUrl (none: Spiffa's own Three.js), its clock held at `clock`
  // (a number) from before its first frame; answers what it found: {why, found (detect.js's keys), hooks (their
  // export names), features, diagnostics}
  async open({ on = "a", entryUrl, names, settings, backend, clock }) {
    const profile = await openProfile(entryUrl ? { id: "harness", build: "test", entryUrl, names } : "three");
    profiles[on] = profile;
    const canvas = document.getElementById(on);
    // a conformance run is a capture page: a profile may pin the look it captures in (say, a PC tier with no HDR)
    panels[on] = await createPanel({ profile, canvas, settings, backend, purpose: "capture", onLost: (info) => lost.push({ on, info }), onGpuError: (e) => gpuErrors.push({ on, message: e.message }) });
    if (clock !== undefined) panels[on].setClock(clock);
    const found = Object.keys(profile.found ?? {}).filter((key) => profile.found[key] !== null && key !== "revision");
    // the hooks found, by the export names Spiffa looks for first (createRenderer, THREE, setupScene …)
    const hooks = found.map((key) => HOOKS.find(([k]) => k === key)?.[1][0] ?? key);
    return { why: profile.why ?? null, found, hooks, features: panels[on].features(), diagnostics: panels[on].diagnostics() };
  },
  // a capture as base64 PNG bytes, with the size the look gave and the capture's words
  async capture(on, size) {
    const { blob, got, words } = await panels[on].capture(size);
    const bytes = new Uint8Array(await blob.arrayBuffer());
    let text = "";
    for (let i = 0; i < bytes.length; i += 0x8000) text += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
    return { png: btoa(text), got, words };
  },
  // the checks of the settings of the look opened on canvas #<on> and of its presentation config ui: {defaults,
  // presentation}, each {problems, notes} (presentation.js)
  settingsChecks(on, ui) {
    const found = profiles[on]?.found ?? {};
    const look = { schema: found.schema ?? null, defaults: found.settings ?? null };
    return { defaults: checkDefaults(look), presentation: checkPresentation(look, ui) };
  },
  // loses every WebGL context and WebGPU device the page made, as a GPU reset does: what it lost, in words
  loseDevices() {
    const said = [];
    for (const gl of [...contexts].map((r) => r.deref()).filter(Boolean)) {
      const ext = gl.getExtension("WEBGL_lose_context");
      if (ext && !gl.isContextLost()) {
        ext.loseContext();
        said.push(gl instanceof WebGL2RenderingContext ? "a WebGL2 context" : "a WebGL context");
      }
    }
    for (const device of [...devices].map((r) => r.deref()).filter(Boolean)) {
      device.destroy();
      said.push("a WebGPU device");
    }
    return said;
  },
};
