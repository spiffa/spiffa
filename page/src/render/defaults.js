// Spiffa's own renderer and its Three.js settings: the no-profile case, and the renderer the kit draws override views
// on. One WebGPURenderer per page, shared across Spiffa's own canvases through a CanvasTarget each when it runs on
// WebGPU; on WebGL2 (it falls back by itself, or `backend: 'webgl2'` forces it) each canvas has its own. Never shared
// with a profile's renderer, and never a profile's.
import {
  ACESFilmicToneMapping,
  BackSide,
  Box3,
  CanvasTarget,
  CanvasTexture,
  CapsuleGeometry,
  ClippingGroup,
  Color,
  DataTexture,
  EquirectangularReflectionMapping,
  Group,
  HalfFloatType,
  InstancedMesh,
  LinearFilter,
  LinearSRGBColorSpace,
  LinearToneMapping,
  Mesh,
  MeshBasicMaterial,
  MeshStandardMaterial,
  OrthographicCamera,
  PerspectiveCamera,
  Plane,
  PlaneGeometry,
  REVISION,
  RGBAFormat,
  RenderTarget,
  SRGBColorSpace,
  Scene,
  SkinnedMesh,
  Vector3,
  WebGPURenderer,
} from "three/webgpu";

// Spiffa's three as a namespace of what the panel makes its scene, cameras, targets, sections and kit layers with when a
// profile brings no three of its own (a profile's THREE has the same names).
export const SPIFFA_THREE = {
  REVISION,
  BackSide,
  Box3,
  CanvasTexture,
  CapsuleGeometry,
  ClippingGroup,
  Color,
  DataTexture,
  EquirectangularReflectionMapping,
  Group,
  HalfFloatType,
  InstancedMesh,
  LinearFilter,
  LinearSRGBColorSpace,
  Mesh,
  MeshBasicMaterial,
  MeshStandardMaterial,
  OrthographicCamera,
  PerspectiveCamera,
  Plane,
  PlaneGeometry,
  RGBAFormat,
  RenderTarget,
  SRGBColorSpace,
  Scene,
  SkinnedMesh,
  Vector3,
};

// How strong Spiffa's neutral light (neutral-env.js) is: scene.environmentIntensity wherever Spiffa sets it as the scene's
// environment (Three.js panels, a profile without setupScene, override views). At 1 a light material clips under the
// default linear mapping (box.glb, base colour 0.8: 60 % of its opaque pixels at 255, clay on a textured rock kit 7 %);
// measured on both, 0.6 leaves none at 255, box.glb's brightest pixel at 220 and clay's lit face at 188.
export const NEUTRAL_INTENSITY = 0.6;

// The Three.js settings, with their schema for the Settings popover: the neutral light on or off, exposure and tone
// mapping on Spiffa's renderer, and a grid under the model.
export const threeSettings = { environment: true, exposure: 1, toneMapping: "none", grid: false };
export const threeSettingsSchema = {
  type: "object",
  properties: {
    environment: { type: "boolean", title: "Neutral light" },
    exposure: { type: "number", title: "Exposure", minimum: 0.25, maximum: 2, multipleOf: 0.05 },
    toneMapping: {
      type: "string",
      title: "Tone mapping",
      oneOf: [
        { const: "none", title: "None" },
        { const: "aces", title: "ACES" },
      ],
    },
    grid: { type: "boolean", title: "Grid" },
  },
};

// the renderer state the Three.js settings set, before each frame Spiffa's shared renderer draws for a panel; tone
// mapping "none" is three's linear one, which only scales by the exposure (three applies exposure only in tone mapping)
export function applyThreeSettings(renderer, settings) {
  renderer.toneMapping = settings.toneMapping === "aces" ? ACESFilmicToneMapping : LinearToneMapping;
  renderer.toneMappingExposure = settings.exposure;
}

// chainDeviceLoss keeps the device-loss handler a renderer has (three's own, or one its profile set, as a game's
// own device-loss watch does) and calls it first, then onLost. A classic WebGLRenderer tells of a lost context instead.
export function chainDeviceLoss(renderer, onLost) {
  if (!onLost) return;
  if ("onDeviceLost" in renderer) {
    const theirs = renderer.onDeviceLost;
    renderer.onDeviceLost = (info) => {
      theirs?.call(renderer, info);
      onLost(info);
    };
  } else {
    renderer.domElement?.addEventListener("webglcontextlost", (event) => onLost({ api: "WebGL", message: event.statusMessage ?? "context lost" }));
  }
}

const make = async (canvas, backend) => {
  const renderer = new WebGPURenderer({ canvas, alpha: true, antialias: true, forceWebGL: backend === "webgl2" });
  await renderer.init();
  return renderer;
};

// The page's shared WebGPU renderer, drawing on a canvas of its own that is never shown: {ready, users, lost}, ready the
// renderer (null where WebGPU is not there: then each canvas gets its own renderer, and none is tried again), users
// the canvases that hold it, counted from the moment each asks (so the last canvas let go while a new one waits for
// ready() does not dispose the renderer, and its device, that the new one is then handed), lost the listeners of the
// panels that draw with it. A lost device takes it away from canvases that ask after: they get a new one, and the
// lost one goes with its last canvas.
let shared = null;
let noWebGPU = false;
function holdShared() {
  shared ??= (() => {
    const own = { users: 0, lost: new Set() };
    own.ready = make(document.createElement("canvas"), "auto").then((renderer) => {
      if (!renderer.backend.isWebGPUBackend) {
        renderer.dispose();
        noWebGPU = true;
        if (shared === own) shared = null;
        return null;
      }
      chainDeviceLoss(renderer, (info) => {
        if (shared === own) shared = null;
        own.lost.forEach((listener) => listener(info));
      });
      return renderer;
    });
    return own;
  })();
  shared.users++;
  return shared;
}
function letGo(own) {
  if (--own.users > 0) return;
  if (shared === own) shared = null;
  own.ready.then((renderer) => renderer?.dispose(), () => {});
}

// spiffaRenderer(canvas, {backend, onLost}) answers Spiffa's renderer for one of its canvases: {renderer, use(), dispose()}.
// use() makes canvas the one it draws on, before each frame; dispose() lets the canvas go (the shared renderer is
// disposed with its last canvas).
export async function spiffaRenderer(canvas, { backend = "auto", onLost } = {}) {
  if (backend !== "webgl2" && !noWebGPU) {
    const own = holdShared();
    let page;
    try {
      page = await own.ready;
    } catch (e) {
      letGo(own);
      throw e;
    }
    if (page) {
      const target = new CanvasTarget(canvas);
      if (onLost) own.lost.add(onLost);
      return {
        renderer: page,
        use: () => page.setCanvasTarget(target),
        dispose() {
          own.lost.delete(onLost);
          target.dispose();
          letGo(own);
        },
      };
    }
    letGo(own);
  }
  const renderer = await make(canvas, "webgl2");
  chainDeviceLoss(renderer, onLost);
  return { renderer, use() {}, dispose: () => renderer.dispose() };
}
