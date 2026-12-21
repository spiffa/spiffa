// The panel: the scene, camera, clock and models Spiffa owns, drawn by Spiffa's own renderer or by a profile's,
// calling the hooks it detected, with Spiffa's kit (kit.js) over any of them. Spiffa only borrows a profile's renderer and
// calls its hooks; a profile never sees Spiffa's files, camera controls or kit. The viewer (src/viewer/) talks to the
// panel alone.
import { AnimationMixer, GridHelper, Matrix4, Quaternion, REVISION, Scene, Vector2, Vector3 } from "three/webgpu";
import { clone as cloneSkinned } from "three/addons/utils/SkeletonUtils.js";
import { borrow } from "./borrow.js";
import { SPIFFA_THREE, NEUTRAL_INTENSITY, applyThreeSettings, spiffaRenderer, threeSettings } from "./defaults.js";
import { WORDS, describe, detect, planFor } from "./detect.js";
import { FOV, aim, anew, drawLook, drawPixels, firstView, lookSection, onClay, partsOf, stageContext } from "./draw.js";
import { OVERRIDES, canvasAfter, conceptLayer, figureLayer, freeLayer, indexWhenIdle, notices, putLayers, putSection, surfaceAt, surfaceHit } from "./kit.js";
import { createModelLoader, disposeGraph } from "./loader.js";
import { keepLevel, levelChooser, levelNodes, lodChange, placedSphere } from "./lod.js";
import { neutralEnvironment } from "./neutral-env.js";
import { objectAt, stampedPaths } from "./node-paths.js";
import { clayWords, drawOverridden, freeGhost, makeGhost, measureLook, originals, overrideShown, place, restOf, showOverride, updateSkins, viewOf } from "./panel-kit.js";
import { drawn, probe, readOverride, readback, waiting } from "./readback.js";
import { rehome } from "./rehome.js";
import { findSun } from "./sun.js";
import { exclusive, stateOf, withState } from "./with-state.js";
import { gpuDone, watchGpuErrors } from "./gpu-errors.js";

// openProfile(ref) imports a profile module once per (profile, build), which the ES module cache does by its URL, and
// answers what Spiffa found in it: {ref, module, found, why?}. 'three' (or nothing) is Spiffa's own Three.js. Nothing in
// the module is called here.
export async function openProfile(ref) {
  if (!ref || ref === "three") return { ref: "three", module: null, found: null };
  let module;
  try {
    module = await import(/* the build's entry file, served on Spiffa's origin */ ref.entryUrl);
  } catch (e) {
    return { ref, module: null, found: null, why: WORDS.notLoaded(e.message) };
  }
  const { usable, why, found } = detect(module, ref.names ?? {});
  return { ref, module, found: usable ? found : null, why };
}

const toArray = (v) => [v.x, v.y, v.z];

// the levels a placed model is drawn at (setModels; lod.js): its item's own, else As in the game its files' model and
// LOD roles, each a whole file; null for a model drawn as its file alone. One array per item, so the nodes a level
// hides are worked out once for it (chooseLevels).
const itemLevels = new WeakMap();
function levelsOf(item) {
  if (item.levels?.length) return item.levels;
  if (item.lod !== "game") return null;
  if (!itemLevels.has(item)) {
    const files = Object.entries(item.files ?? { model: item.url }).filter(([role]) => role === "model" || role.startsWith("lod:"));
    itemLevels.set(item, files.map(([role, file]) => ({ key: role, role, file, paths: [] })));
  }
  return itemLevels.get(item);
}

// the look's ctx.levels of a placed model (render-profiles.md, prepareModel): its levels, each with its file's role
const levelsContext = (item) => (item.levels ?? []).map(({ key, label, role, paths }) => ({ key, ...(label && { label }), file: role, paths }));

// a copy of a model with its own materials, for a profile that gets Spiffa's objects as they are: prepareModel changes
// materials in place, so one root cannot carry two panels' materials (geometry and textures stay shared)
function cloneModel(root) {
  const copy = cloneSkinned(root);
  const materials = new Map();
  const own = (m) => {
    if (!materials.has(m)) materials.set(m, m.clone());
    return materials.get(m);
  };
  copy.traverse((o) => {
    if (o.material) o.material = Array.isArray(o.material) ? o.material.map(own) : own(o.material);
  });
  return copy;
}

// a Group of a three T that a section may clip (a ClippingGroup, off until a section turns it on), or a plain Group
function holder(T, name, clips) {
  const group = clips ? new T.ClippingGroup() : new T.Group();
  if (clips) group.enabled = false;
  group.name = name;
  return group;
}

// the WebGPU adapter a renderer draws on, as its device tells of it: {vendor, architecture, description}, or null
function adapterOf(renderer) {
  const info = renderer?.backend?.isWebGPUBackend ? renderer.backend.device?.adapterInfo : null;
  return info ? { vendor: info.vendor, architecture: info.architecture, description: info.description } : null;
}

// a small number for each renderer a panel draws with, the same for panels that share one (diagnostics)
const rendererIds = new WeakMap();
let renderers = 0;
const rendererId = (renderer) => {
  if (!renderer) return null;
  if (!rendererIds.has(renderer)) rendererIds.set(renderer, ++renderers);
  return rendererIds.get(renderer);
};

// createPanel({profile, canvas, settings, onLost, onGpuError, onProgress, backend, quality, purpose, share, postOff})
// draws on canvas with the profile opened by openProfile (none: Spiffa's own Three.js) and answers the panel. backend
// ('auto' | 'webgl2'), quality and purpose ('view' | 'capture') go to the profile's renderer factory; onLost hears of a
// lost device after the renderer's own handler; onGpuError(error) hears of the first error the GPU raised while the
// panel drew (gpu-errors.js), a frame that failed, after which settle(), measure() and capture() fail with it; onProgress({url, loaded, total}) hears a model file's bytes come in (total 0
// while unknown). The panel pool (viewer/renderers.js) gives the rest:
//   share    a scissored group: the one renderer a factory made for the module, on a canvas behind all its panels,
//            which draws this panel in its box there (canvas then only sizes the panel and holds what Spiffa puts in its
//            place): {canvas, lend(s, requestFrame), box(s), redraw(requestFrame), animate(requestFrame, on)}. lend gives
//            s the group's {kind, renderer} and what lets it go, and takes the panel's frames; box(s) answers what sets
//            the panel's viewport and scissor on the renderer for a frame, or null while the panel shows nothing there;
//            redraw asks every panel of the group for a frame, so they all draw in one task: the browser clears a canvas
//            it has shown; animate tells the group whether the panel's look animates, and the group's one
//            requestAnimationFrame then draws every panel once a display frame (viewer/renderers.js groupFrames)
//   postOff  words that turn the look's renderFrame off for this panel (Spiffa's own switch: the module is not changed),
//            said with the panel's words
export async function createPanel({ profile, canvas, settings: given = {}, onLost, onGpuError, onProgress, backend = "auto", quality, purpose = "view", share = null, postOff = null }) {
  let state;
  // what the panel was asked for, kept to redo it all in Three.js when a look cannot draw Spiffa's model
  let models = [];
  let view = null;
  let pose = null;
  // the parts Adjust moves (setParts)
  let parts = [];
  // Spiffa's own content drawn beside the models (setContent): {root, background, dispose}, or null
  let content = null;
  // the kit: the override view in place of the look ('none': the look), the wireframe over the look, the ghost's
  // model, the section ({planes, caps}, or null)
  let override = "none";
  let wireOver = false;
  let ghostItem = null;
  // the figure and concept picture layers asked for (setFigure's and setConcept's specs), each null while off
  const layerItems = { figure: null, concept: null };
  // the stand asked for (setStand's spec), or null
  let standItem = null;
  let section = null;
  let fixed = null;
  let last = performance.now();
  // the seconds step() asked the next frame to tick the stage and stand by, while the clock is held
  let stepped = 0;
  let frames = Promise.resolve();
  let raf = 0;
  let disposed = false;
  // the frame asked for and not started yet, which a later ask joins (a scissored group asks every panel at once)
  let asked = null;
  // the hits' index of the models placed (kit.js indexWhenIdle), built in idle time once indexHits asked for it, else
  // by the first hit: null while it is not asked for
  let indexing = false;
  let hitsIndex = null;

  // fresh: Spiffa's own renderer draws on a fresh canvas in place of the panel's, which the profile's renderer or
  // pictures held: a canvas gives only the kind of context it gave first (webgl2, webgpu or 2d)
  async function start(plan, { fresh = false } = {}) {
    const s = { plan, words: [...plan.words], dropped: [], placed: [], probes: null, targets: new Map() };
    const found = plan.found ?? null;
    s.found = found;
    s.T = plan.T ?? SPIFFA_THREE;
    s.settings = { ...(plan.drawsIn === "three" ? threeSettings : (found.settings ?? {})), ...given };
    s.display = canvas;
    if (plan.drawsIn === "profile") {
      try {
        if (share) {
          share.lend(s, requestFrame);
          s.share = share;
        } else {
          await borrow(s, found, plan.module, { canvas, backend, quality, purpose, onLost });
        }
      } catch (e) {
        s.fallback = `${WORDS.failed}: ${e.message}`;
      }
      if (s.fallback) {
        s.release?.();
        return start({ drawsIn: "three", words: [...plan.words, s.fallback] }, { fresh: s.touched });
      }
    } else {
      const shown = fresh ? standIn() : canvas;
      const away = () => {
        if (shown === canvas) return;
        shown.remove();
        canvas.hidden = false;
      };
      let spiffa;
      try {
        spiffa = await spiffaRenderer(shown, { backend, onLost });
      } catch (e) {
        away();
        throw e;
      }
      Object.assign(s, {
        kind: "spiffa",
        renderer: spiffa.renderer,
        use: spiffa.use,
        display: shown,
        release() {
          spiffa.dispose();
          away();
        },
      });
    }
    // the GPU's first error while the panel draws on this renderer: a frame that failed (gpu-errors.js)
    s.unwatchGpu = watchGpuErrors(s.renderer, (error) => {
      if (s.gpuError) return;
      s.gpuError = error;
      if (s === state && !disposed) onGpuError?.(error);
    });
    const T = s.T;
    // how a section cuts the look: a WebGPURenderer clips only through a ClippingGroup, a classic
    // WebGLRenderer through its materials' planes; any other look draws its section on clay
    s.cuts = s.renderer?.isWebGPURenderer ? (T.ClippingGroup ? "group" : null) : s.renderer?.isWebGLRenderer ? "materials" : null;
    s.scene = new T.Scene();
    // the loaded models, and nothing else of the scene, under the section's ClippingGroup
    s.models = holder(T, "spiffa-models", s.cuts === "group");
    s.scene.add(s.models);
    // the kit's layers in the look, beside the model roots: empty but for one frame at a time (kit.js putLayers,
    // putSection), and cut with the models
    s.kit = holder(T, "spiffa-kit", s.cuts === "group");
    s.scene.add(s.kit);
    // a pixels-only module keeps its render call to itself: no layers go into it (features() says so)
    s.layers = s.kind !== "pixels";
    Object.assign(s, { override, wire: wireOver && s.layers, ghost: null, section });
    // Spiffa's original graph, for override views, hits and objects(), in a scene of Spiffa's own apart from the look's,
    // its roots and caps in ClippingGroups of Spiffa's three (in Three.js the original is what is drawn)
    if (plan.drawsIn === "profile") {
      s.originals = new Scene();
      s.originalModels = holder(SPIFFA_THREE, "spiffa-models", true);
      s.originalKit = holder(SPIFFA_THREE, "spiffa-kit", true);
      s.originals.add(s.originalModels, s.originalKit);
    }
    s.perspective = new T.PerspectiveCamera(FOV, 1, 0.01, 1000);
    s.orthographic = new T.OrthographicCamera();
    s.camera = s.perspective;
    s.target = new T.Vector3();
    s.bounds = { min: [0, 0, 0], max: [0, 0, 0], center: [0, 0, 0], radius: 0 };
    s.neutral = neutralEnvironment(T);
    s.loader = await loaderFor(s.renderer);
    if (found?.stage) s.stage = (await found.stage(s.scene, stageContext(s))) ?? null;
    else if (plan.drawsIn === "profile" || s.settings.environment) Object.assign(s.scene, { environment: s.neutral, environmentIntensity: NEUTRAL_INTENSITY });
    lookForSun(s);
    // a redraw no caller asked for has no one to fail: its failure is kept for diagnostics() (redrawError) until one
    // draws again, and a lasting failure fails the next call that draws. A model placed before the canvas had a size is
    // probed once it has one.
    s.observer = new ResizeObserver(() =>
      resized(s)
        .then((sized) => sized && (s === state && waiting(s) ? queue(probed).then(render) : render()))
        .then(
          () => (s.redrawError = null),
          (e) => (s.redrawError = e.message),
        ),
    );
    s.observer.observe(s.display);
    await resized(s);
    return s;
  }

  // the sun Spiffa finds in the stage (sun.js), apart from the models, the kit and the stand: after setupScene and after
  // each update(settings)
  function lookForSun(s) {
    s.sun = findSun(s.scene, [s.models, s.kit, s.stand?.root].filter(Boolean));
  }

  // the stage's update(settings), then the sun again
  async function restage(s) {
    await s.stage?.update?.(s.settings);
    lookForSun(s);
  }

  // a canvas of Spiffa's own after the panel's, which hides until the panel closes (as with a renderer export)
  function standIn() {
    const fresh = canvasAfter(canvas);
    canvas.hidden = true;
    return fresh;
  }

  // KTX2 files are transcoded for the renderer that draws them; the pixels-only form draws with one Spiffa cannot see,
  // so Spiffa's own renderer answers for it
  async function loaderFor(renderer) {
    if (renderer) return createModelLoader(renderer);
    const spiffa = await spiffaRenderer(document.createElement("canvas"), { backend });
    const loader = createModelLoader(spiffa.renderer);
    spiffa.dispose();
    return loader;
  }

  // the size of what shows the panel (the display, or the override view in its place) in CSS pixels, set on the renderer
  // alone on it (a shared renderer's other canvases may be in the middle of a section); false while it has none. A
  // scissored group's renderer takes the size of the group's canvas, set only when it changes: a new size clears it.
  const resized = (s) => exclusive(s.renderer, () => resize(s));
  // what the override view in the panel's place needs of it (panel-kit.js showOverride)
  const overrideNeeds = { backend, onLost, resized };
  function resize(s) {
    const shown = s.overrideView && !s.overrideView.canvas.hidden ? s.overrideView.canvas : s.display;
    const { clientWidth: width, clientHeight: height } = shown;
    if (!width || !height) return false;
    s.size = { width, height, pixelRatio: Math.min(window.devicePixelRatio, 2) };
    if (s.kind === "pixels") {
      canvas.width = Math.round(width * s.size.pixelRatio);
      canvas.height = Math.round(height * s.size.pixelRatio);
    } else if (s.share) {
      const { clientWidth: w, clientHeight: h } = s.share.canvas;
      const size = s.renderer.getSize(new Vector2());
      if (w && h && (size.x !== w || size.y !== h)) s.renderer.setSize(w, h, false);
    } else {
      s.use?.();
      if (s.kind === "spiffa") s.renderer.setPixelRatio(s.size.pixelRatio);
      s.renderer.setSize(width, height, false);
    }
    aim(s, width / height);
    return true;
  }

  function setView(s, { position, target, fov, projection, up }) {
    s.target.set(...target);
    s.perspective.position.set(...position);
    if (fov) s.perspective.fov = fov;
    if (up) s.perspective.up.set(...up);
    s.perspective.lookAt(s.target);
    const distance = s.perspective.position.distanceTo(s.target) || 1;
    s.perspective.near = distance / 100;
    s.perspective.far = distance + Math.max(s.bounds.radius, 1) * 10;
    s.perspective.updateMatrixWorld();
    if (projection) s.camera = projection === "orthographic" ? s.orthographic : s.perspective;
    aim(s, s.perspective.aspect);
  }

  // bounds over everything placed, updated in place so the stage's ctx.bounds stays the object it was given
  function measure(s) {
    s.models.updateMatrixWorld(true);
    const box = new s.T.Box3().setFromObject(s.models);
    const empty = box.isEmpty();
    const center = empty ? [0, 0, 0] : toArray(box.getCenter(new s.T.Vector3()));
    Object.assign(s.bounds, {
      min: empty ? [0, 0, 0] : toArray(box.min),
      max: empty ? [0, 0, 0] : toArray(box.max),
      center,
      radius: empty ? 0 : box.getSize(new s.T.Vector3()).length() / 2,
    });
  }

  // ---- Models

  // the loaded files by URL, each loaded once while the panel holds it: {gltf, root, info, url}
  const loaded = (s, item) => {
    s.sources ??= new Map();
    if (!s.sources.has(item.url)) {
      const progress = onProgress && ((bytes) => onProgress({ url: item.url, ...bytes }));
      s.sources.set(item.url, s.loader.load(item.url, item.id, progress).then((source) => Object.assign(source, { url: item.url })));
    }
    return s.sources.get(item.url);
  };

  // frees the loaded files nothing placed refers to: neither the file a placed model draws nor, for a model placed with
  // lod 'game' or 'auto', one of its levels' files it may swap to or its model file, which it is measured by (in
  // Three.js the panel's copy of the loaded graph is the drawn one, on Spiffa's renderer)
  function evict(s) {
    const wanted = new Set();
    for (const p of s.placed) {
      wanted.add(p.item.url).add(p.source.url);
      if (!p.item.lod) continue;
      for (const level of levelsOf(p.item) ?? []) wanted.add(level.file);
      if (p.item.files?.model) wanted.add(p.item.files.model);
    }
    if (s.ghost) wanted.add(s.ghost.item.url);
    for (const level of s.stand?.levels ?? []) wanted.add(level.item.url);
    for (const [url, source] of s.sources ?? []) {
      if (wanted.has(url)) continue;
      s.sources.delete(url);
      source.then((x) => x.release(), () => {});
    }
  }

  // the panel's instance of a model and Spiffa's original of it: the original is its copy of the loaded
  // graph (loader.js), the instance its rehomed twin, or its copy for a profile without its own three, or the original
  // itself in Three.js
  async function instantiate(s, item, inUse) {
    const source = await loaded(s, item);
    const taken = inUse.some((p) => p.source === source && p.original === source.root);
    const original = taken ? cloneModel(source.root) : source.root;
    let instance = original;
    if (s.plan.rehomed) instance = rehome(original, s.T, s.dropped);
    else if (s.plan.drawsIn === "profile") {
      instance = cloneModel(original);
      // a light carries its copy's node class into the profile's node system: left out, with words
      let lights = false;
      instance.traverse((o) => {
        if (!o.isLight) return;
        o.visible = false;
        lights = true;
      });
      if (lights && !s.words.includes(WORDS.lights)) s.words.push(WORDS.lights);
    }
    return { item, source, original, instance, rest: restOf(instance), info: { ...source.info, id: item.id }, role: "model" };
  }

  // the look's ctx.files for a model drawing the file of `role`: with lod 'game' or 'auto', that role's own
  // (item.filesFor, its own flow map), else the item's files; and its ctx.levels
  const prepare = (s, entry, role = entry.role) =>
    s.found?.materials?.(entry.instance, { ...stageContext(s), files: entry.item.filesFor?.[role] ?? entry.item.files ?? {}, levels: levelsContext(entry.item) });

  async function placeModels(s, items) {
    const next = [];
    for (const item of items) {
      const kept = s.placed.find((p) => p.item.url === item.url && p.item.id === item.id && !next.includes(p));
      const entry = kept ?? (await instantiate(s, item, [...s.placed, ...next]));
      entry.item = item;
      place(entry.instance, item);
      if (entry.instance !== entry.original) place(entry.original, item);
      if (!kept) await prepare(s, entry);
      next.push(entry);
    }
    for (const p of s.placed) {
      if (next.includes(p)) continue;
      s.models.remove(p.instance);
      if (p.instance !== p.original) {
        disposeGraph(p.instance, { shared: !s.plan.rehomed });
        // objects() keeps the originals in a scene of Spiffa's own
        p.original.removeFromParent();
      }
    }
    s.placed = next;
    evict(s);
    for (const p of next) if (p.instance.parent !== s.models) s.models.add(p.instance);
    measure(s);
    await restage(s);
    grid(s);
    // the first view (draw.js), with everything placed in the picture
    if (!view) setView(s, firstView(s.bounds, s.perspective.aspect));
    return next.map((p) => p.info);
  }

  // the Three.js grid under what is placed
  function grid(s) {
    if (s.grid) s.scene.remove(s.grid);
    s.grid = null;
    if (s.plan.drawsIn !== "three" || !s.settings.grid) return;
    const size = Math.max(1, Math.ceil(s.bounds.radius * 4));
    s.grid = new GridHelper(size, size * 2);
    s.grid.position.set(s.bounds.center[0], s.bounds.min[1], s.bounds.center[2]);
    s.scene.add(s.grid);
  }

  // ---- Pose: Spiffa's AnimationMixer, then the profile's poseModel

  // dt is the clock's advance, given only by setPose; every other call (setModels, an LOD swap, a ghost, a fall-back)
  // replays the stored pose as a jump, so the rules never advance twice or without a clock step
  function applyPose(s, dt = null) {
    if (!pose) return;
    for (const entry of [...s.placed, ...(s.ghost ? [s.ghost] : [])]) {
      if (pose.model !== undefined && pose.model !== entry.item.id) continue;
      entry.mixer ??= new AnimationMixer(entry.instance);
      entry.mixer.stopAllAction();
      for (const [o, [position, quaternion, scale, weights]] of entry.rest) {
        o.position.copy(position);
        o.quaternion.copy(quaternion);
        o.scale.copy(scale);
        weights?.forEach((w, i) => (o.morphTargetInfluences[i] = w));
      }
      place(entry.instance, entry.item);
      const clip = entry.source.gltf.animations.find((c) => c.name === pose.clip);
      if (clip) {
        entry.mixer.clipAction(clip).play();
        entry.mixer.setTime(pose.time ?? 0);
      }
      for (const [name, weight] of Object.entries(pose.morphs ?? {})) {
        entry.instance.traverse((o) => {
          const i = o.morphTargetDictionary?.[name];
          if (i !== undefined) o.morphTargetInfluences[i] = weight;
        });
      }
      // the look's rules on top, only when asked for: with dt while the clock plays, a jump without it
      if (pose.shapes === "rules") s.found?.pose?.(entry.instance, { clip: pose.clip ?? null, time: pose.time ?? 0, dt: dt ?? 0, jump: dt == null });
      updateSkins(entry.instance);
    }
  }

  // ---- Layers in the look's own render call: the figure and the concept picture (kit.js)

  const LAYERS = { figure: figureLayer, concept: conceptLayer };

  // the layer `kind` asked for, made in s's three in place of the one there; a pixels-only module keeps its render
  // call to itself, so it gets none. One that cannot be made (a figure with no `at`, a closed bitmap) throws and is
  // none: the one there is freed and none is left asked for.
  function dressLayer(s, kind) {
    let next = null;
    try {
      if (layerItems[kind] && s.layers) next = LAYERS[kind](s.T, layerItems[kind]);
    } catch (e) {
      layerItems[kind] = null;
      throw e;
    } finally {
      freeLayer(s[kind]);
      s[kind] = next;
    }
  }

  function setLayer(kind, spec) {
    return queue(() => {
      if (spec && !state.layers) throw new Error(WORDS.pictures);
      layerItems[kind] = spec;
      dressLayer(state, kind);
    }).then(render);
  }

  // ---- The stand: the look's createStand, over levels Spiffa loads, rehomes and prepares

  // the look's title in a stand's words: its meta's, else its registration's
  const lookTitle = (s) => s.found?.meta?.title ?? profile?.ref?.title ?? profile?.ref?.id;
  // why the panel of state s draws no stand, in its words: Spiffa's Three.js, or a look without createStand; null: it can
  const standRefusal = (s) => (s.plan.drawsIn === "three" ? WORDS.threeNoStand : s.found?.stand ? null : WORDS.noStand(lookTitle(s)));

  // the look's stand over the prepared levels ([{role, item, entry}]), its root in the panel's scene beside the models
  // and outside their ClippingGroup; answers its StandInfo
  async function raiseStand(s, levels) {
    const made = await s.found.stand({ ...standItem, levels: levels.map(({ role, entry }) => ({ role, root: entry.instance })) }, stageContext(s));
    s.stand = { ...made, levels };
    s.scene.add(made.root);
    return made.info;
  }

  // takes the look's stand out of the scene and disposes it; its levels go too unless keepLevels
  function lowerStand(s, { keepLevels = false } = {}) {
    if (!s.stand) return;
    s.scene.remove(s.stand.root);
    s.stand.dispose?.();
    if (!keepLevels) for (const { entry } of s.stand.levels) disposeGraph(entry.instance, { shared: !s.plan.rehomed });
    s.stand = null;
  }

  // the stand of standItem in s, in place of the one there: each level loaded, rehomed and prepared as a model is,
  // then the look's createStand; answers its StandInfo (null for none)
  async function stand(s) {
    lowerStand(s);
    if (!standItem) return null;
    const levels = [];
    // the levels as lod.js takes them: a level of nodes is its file without the other levels' nodes
    const asLevels = standItem.levels.map(({ role, url, paths }) => ({ key: role, file: url, paths: paths ?? [] }));
    try {
      for (const { role, url, files } of standItem.levels) {
        const item = { id: `stand:${role}`, url, files };
        // a level is never placed, so its instance may come from the panel's graph of the file, whoever else draws it,
        // at the file's own origin; it is the panel's own copy of that graph
        const entry = await instantiate(s, item, []);
        place(entry.instance, {});
        levels.push({ role, item, entry });
        for (const node of keepLevel(entry.instance, asLevels, role, url)) disposeGraph(node, { shared: !s.plan.rehomed });
        await prepare(s, entry, role);
      }
      return await raiseStand(s, levels);
    } catch (e) {
      for (const { entry } of levels) disposeGraph(entry.instance, { shared: !s.plan.rehomed });
      throw e;
    }
  }

  // ---- Parts: Adjust's changes

  // each node of each part (setParts) turned and sized about its pivot and moved, in its model's own space, from its
  // rest as loaded (a pose does not move a node a part moves); a node moved before and no longer is goes back to its
  // rest. The instance is the one drawn; the original follows it as it follows a pose (panel-kit.js originals), so hits
  // and override views see the parts moved.
  function moveParts(s) {
    for (const entry of s.placed) {
      for (const node of entry.moved ?? []) {
        const rest = entry.rest.get(node);
        node.position.copy(rest[0]);
        node.quaternion.copy(rest[1]);
        node.scale.copy(rest[2]);
      }
      entry.moved = [];
      if (!parts.length) {
        updateSkins(entry.instance);
        continue;
      }
      // the nodes' parents in the model's own space, all taken before any node moves
      entry.instance.updateMatrixWorld(true);
      const model = new Matrix4().fromArray(entry.instance.matrixWorld.elements).invert();
      const moves = [];
      for (const { nodes, pivot, t, q, s: size } of parts) {
        const [x, y, z] = pivot;
        const change = new Matrix4()
          .compose(new Vector3(x + t[0], y + t[1], z + t[2]), new Quaternion(...q), new Vector3(size, size, size))
          .multiply(new Matrix4().makeTranslation(-x, -y, -z));
        for (const path of nodes) {
          const node = objectAt(entry.instance, path);
          if (node?.parent) moves.push([node, model.clone().multiply(new Matrix4().fromArray(node.parent.matrixWorld.elements)), change]);
        }
      }
      const [position, quaternion, scale] = [new Vector3(), new Quaternion(), new Vector3()];
      for (const [node, parent, change] of moves) {
        // read through the public fields: a rehomed node is of the profile's own three
        const { position: p, quaternion: r, scale: k } = node;
        const local = new Matrix4().compose(new Vector3(p.x, p.y, p.z), new Quaternion(r.x, r.y, r.z, r.w), new Vector3(k.x, k.y, k.z));
        parent.clone().invert().multiply(change).multiply(parent).multiply(local).decompose(position, quaternion, scale);
        node.position.set(position.x, position.y, position.z);
        node.quaternion.set(quaternion.x, quaternion.y, quaternion.z, quaternion.w);
        node.scale.set(scale.x, scale.y, scale.z);
        entry.moved.push(node);
      }
      updateSkins(entry.instance);
    }
  }

  // ---- Levels: one level of each placed model at a time (lod.js), the one its item fixes, Auto's by the levels' rules
  // (lod 'auto') or the look's pickLod's (lod 'game')

  // the one measure of a model's levels (lod.js placedSphere): the bounding sphere of the version's model file as placed,
  // whichever level is drawn, so a level chosen never changes the choice; made once for each file and placement. A model
  // with nothing to bound counts as one a metre high at its place.
  async function measureOf(s, entry, levels) {
    const url = entry.item.files?.model ?? levels[0].file;
    const placement = JSON.stringify([url, entry.item.position, entry.item.yaw, entry.item.scale]);
    if (entry.lodSphere?.placement !== placement) {
      const { root } = await loaded(s, { id: entry.item.id, url });
      const sphere = placedSphere(root, entry.item) ?? { center: entry.item.position ?? [0, 0, 0], radius: 0.5 };
      entry.lodSphere = { placement, sphere };
    }
    return entry.lodSphere.sphere;
  }

  // the file of `level` drawn for a placed model in place of the one it draws, prepared for that level's file role
  async function swapIn(s, entry, level) {
    const role = level.role ?? level.key;
    const swapped = await instantiate(s, { ...entry.item, url: level.file }, s.placed);
    place(swapped.instance, entry.item);
    await prepare(s, swapped, role);
    s.models.remove(entry.instance);
    if (entry.instance !== entry.original) disposeGraph(entry.instance, { shared: !s.plan.rehomed });
    Object.assign(entry, { ...swapped, item: entry.item, role, mixer: null, moved: [], shows: null });
    s.models.add(entry.instance);
    applyPose(s);
    moveParts(s);
  }

  // the level each placed model with levels draws: its item's `level` (else the level of the file it names, else the
  // first), or with lod 'auto' Auto's and with lod 'game' the look's pickLod's at the camera's distance from its measure
  // (once the panel has a size). A level of another file swaps that file in; the nodes the level hides are kept for
  // every draw (draw.js showLevels), and the look is told in ctx.lod. The first model chosen for is the panel's
  // diagnostics().lod: the level drawn, where along the view ray the choice first leaves the one at 1 m and the level it
  // changes to there (lod.js lodChange).
  async function chooseLevels(s) {
    const pick = s.found?.lod;
    s.lod = null;
    s.lods = {};
    const shown = {};
    let mode = null;
    for (const entry of s.placed) {
      const levels = levelsOf(entry.item);
      if (!levels) continue;
      const wants = entry.item.lod === "auto" || (entry.item.lod === "game" && pick) ? entry.item.lod : null;
      mode ??= wants ?? "level";
      let key = entry.item.level ?? levels.find((l) => l.file === entry.item.url)?.key ?? levels[0].key;
      let choose = null;
      if (wants && s.size) {
        const sphere = await measureOf(s, entry, levels);
        choose = levelChooser({ mode: wants, levels, pick, view: s, sphere });
        key = choose(s.camera.position.distanceTo(new s.T.Vector3(...sphere.center)));
      }
      // a key the version has no level of leaves the level drawn
      const level = levels.find((l) => l.key === key) ?? levels.find((l) => l.key === entry.level) ?? levels[0];
      if (level.file !== entry.source.url) await swapIn(s, entry, level);
      if (entry.shows?.level !== level || entry.shows.levels !== levels) {
        entry.shows = { level, levels, ...levelNodes(levels, level.key, level.file, stampedPaths(entry.instance)) };
      }
      entry.level = level.key;
      shown[entry.item.id] = level.key;
      if (wants === "game") s.lods[entry.item.id] = level.key;
      if (choose) s.lod ??= { [wants === "game" ? "role" : "key"]: level.key, ...lodChange(choose) };
    }
    s.levels = shown;
    s.lodContext = { mode: mode ?? "level", shown };
  }

  // ---- Drawing

  async function frame() {
    const s = state;
    if (disposed || !s.size) return;
    const now = performance.now();
    const dt = fixed === null ? (now - last) / 1000 : stepped;
    stepped = 0;
    last = now;
    s.stage?.tick?.(dt);
    s.stand?.tick?.(dt);
    await chooseLevels(s);
    if (overrideShown(s) !== "none") return drawOverridden(s);
    if (s.kind === "pixels") {
      const picture = await drawPixels(s, { width: canvas.width, height: canvas.height, pixelRatio: 1 });
      s.context2d.clearRect(0, 0, canvas.width, canvas.height);
      s.context2d.drawImage(picture, 0, 0, canvas.width, canvas.height);
      drawn(picture);
      return;
    }
    // the kit's layers and the section go into the look's own render call, inside withState, which takes them out
    // again
    const cut = lookSection(s);
    const layered = s.wire || !!s.ghost || !!s.figure || !!s.concept || !!cut;
    // in a scissored group, the panel's box on the group's canvas; none while it shows nothing there
    const box = s.share?.box(s);
    if (s.share && !box) return;
    const look = async () => {
      s.use?.();
      box?.();
      if (s.plan.drawsIn === "three") applyThreeSettings(s.renderer, s.settings);
      if (layered) putLayers(s);
      const uncut = cut && putSection(s, cut);
      try {
        return await anew(s, () => drawLook(s));
      } finally {
        uncut?.();
      }
    };
    await (layered || box ? withState(s.renderer, s.scene, look, partsOf(s)) : exclusive(s.renderer, look));
  }

  // the probes, once the look shows (an override view in its place draws without it) and its canvas has a size; a look
  // that cannot draw Spiffa's model gives way to Three.js, and a section moves to clay once they find that the look cannot
  // clip (a clipping probe that could not tell runs again on the next model or section)
  async function probed() {
    if (state.override !== "none") return;
    const had = state.probes;
    if (!(await probe(state))) await fallBack(state.fallback);
    else if (state.section && state.probes !== had) await showOverride(state, overrideNeeds);
  }

  // the ghost of ghostItem in s, in place of the one there (panel-kit.js makeGhost); answers its ModelInfo
  async function ghost(s) {
    freeGhost(s);
    s.ghost = null;
    if (ghostItem && s.layers) {
      s.ghost = makeGhost(s, await loaded(s, ghostItem), ghostItem);
      applyPose(s);
    }
    evict(s);
    return s.ghost && { ...s.ghost.source.info, id: ghostItem.id };
  }

  // a frame; in a scissored group a frame of every panel of it
  function render() {
    return state.share ? state.share.redraw(requestFrame) : queue(frame);
  }

  // a frame, which an ask before it starts joins
  function requestFrame() {
    asked ??= queue(() => {
      asked = null;
      return frame();
    });
    return asked;
  }

  // while the look animates (its stage ticks, the clock runs), a frame each display frame: from the panel's own
  // requestAnimationFrame, or in a scissored group from the group's one, which draws every panel of it once
  function loop() {
    cancelAnimationFrame(raf);
    const animates = !disposed && fixed === null && !!(state.stage?.tick || state.stand?.tick);
    if (state.share) return state.share.animate(requestFrame, animates);
    if (!animates) return;
    raf = requestAnimationFrame(async () => {
      await render();
      loop();
    });
  }

  // redoes the panel in Three.js, with the words that say why
  async function fallBack(why) {
    const before = state;
    dispose(before);
    state = await start({ drawsIn: "three", words: [...before.words, why] }, { fresh: before.touched });
    await placeModels(state, models);
    if (view) setView(state, view);
    await ghost(state);
    // a layer that cannot be made again (its bitmap closed since) is dropped; the fall-back goes on without it
    for (const kind of Object.keys(LAYERS)) {
      try {
        dressLayer(state, kind);
      } catch {}
    }
    // Spiffa's Three.js draws no stand
    standItem = null;
    applyPose(state);
    moveParts(state);
    reindex();
  }

  // the hits' index of the models placed now, once it is asked for, in place of the one before
  function reindex() {
    hitsIndex?.stop();
    hitsIndex = indexing ? indexWhenIdle(state.placed.map((p) => p.original)) : null;
  }

  async function settled() {
    await frames;
  }

  // fails with the GPU's error once the device has done the work sent so far, when it raised one while the panel drew
  async function drewOnGpu() {
    const s = state;
    if (!s.gpuError) await gpuDone(s.renderer);
    if (s.gpuError) throw s.gpuError;
  }

  function dispose(s) {
    s.unwatchGpu?.();
    s.observer.disconnect();
    lowerStand(s);
    s.stage?.dispose?.();
    s.overrideView?.dispose();
    freeGhost(s);
    for (const kind of Object.keys(LAYERS)) freeLayer(s[kind]);
    for (const p of s.placed) if (p.instance !== p.original) disposeGraph(p.instance, { shared: !s.plan.rehomed });
    for (const source of s.sources?.values() ?? []) source.then((x) => x.release(), () => {});
    for (const target of s.targets.values()) target.dispose();
    s.neutral.dispose();
    s.loader.dispose();
    s.release?.();
  }

  // the work the panel's methods queue, one at a time, so a frame never sees half a change; a failure fails its own
  // caller and leaves the queue going
  function queue(work) {
    const done = frames.then(work);
    frames = done.catch(() => {});
    return done;
  }

  // the look's own post pass off: neither renderFrame nor capture is called
  const plan = planFor(profile);
  if (postOff && plan.found?.frame) Object.assign(plan, { found: { ...plan.found, frame: null, capture: null }, words: [...plan.words, postOff] });
  state = await start(plan);
  return {
    // patch merges into the settings: the stage's update, then prepareModel again for each model. The kit's state is on
    // the graphs only inside a frame or a capture, which never overlaps this, so prepareModel meets the materials it
    // left last, and the next frame swaps from the ones it leaves now.
    setSettings(patch) {
      return queue(async () => {
        const s = state;
        Object.assign(s.settings, patch);
        if (s.plan.drawsIn === "three") Object.assign(s.scene, { environment: s.settings.environment ? s.neutral : null, environmentIntensity: NEUTRAL_INTENSITY });
        grid(s);
        await restage(s);
        for (const entry of s.placed) await prepare(s, entry);
        // a new stand from its levels prepared again, after the old one's dispose()
        if (s.stand) {
          const { levels } = s.stand;
          lowerStand(s, { keepLevels: true });
          for (const { entry, role } of levels) await prepare(s, entry, role);
          await raiseStand(s, levels);
        }
        loop();
      }).then(render);
    },

    // Spiffa's own content drawn beside the models' roots, in place of the one before (whose dispose() the panel calls, as
    // it does when the panel goes), or none (null): {root (an Object3D of Spiffa's three, with its own lights in it: a
    // scene's stage, ui-spec.md section 19), background (a Color of Spiffa's three, or null), dispose()}. Only Spiffa's own
    // Three.js draws it; the bounds take it in.
    setContent(next) {
      if (next && state.plan.drawsIn !== "three") return Promise.reject(new Error("Only Spiffa's own Three.js draws a content of its own"));
      return queue(() => {
        const s = state;
        if (content) {
          s.models.remove(content.root);
          content.dispose?.();
        }
        content = next;
        if (next) s.models.add(next.root);
        s.scene.background = next?.background ?? null;
        measure(s);
        grid(s);
        // the camera's depth range spans the new bounds
        if (view) setView(s, view);
      }).then(render);
    },

    // a file loaded with the panel's loader (loader.js), for a content of Spiffa's own built from it (a scene's kits):
    // {gltf, root, info, release()}; onProgress({loaded, total}) hears its bytes come in
    loadFile(url, onProgress) {
      return state.loader.load(url, url, onProgress);
    },

    // [{id, url, files?, position?, yaw?, scale?, levels?, level?, lod?: 'game' | 'auto', filesFor?}] → ModelInfo[], in
    // the order given. levels ([{key, label?, role, file, paths, from?, size?}], nearest first: lod.js, its file a URL
    // and role that file's role) are the model's LOD levels, of which it draws one at a time: `level` (a key; none: the
    // level of the file `url` names, else the first), or with lod 'auto' the one Auto chooses by their rules, with lod
    // 'game' the one the look's pickLod chooses (without levels, among its model and LOD files). filesFor ({role:
    // files}) gives the look the files for each level's file it swaps to, else files.
    async setModels(items) {
      models = items;
      let infos;
      await queue(async () => {
        await placeModels(state, items);
        applyPose(state);
        moveParts(state);
        await probed();
        infos = state.placed.map((p) => p.info);
        reindex();
        loop();
      });
      await render();
      return infos;
    },

    // {position, target, fov?, projection?: 'perspective' | 'orthographic', up?}, positions as [x, y, z] in metres, up
    // the way up the screen (a map's +Z; none: the camera's own, +Y unless a camera said another)
    setCamera(next) {
      return queue(() => {
        view = { ...(view ?? {}), ...next };
        setView(state, view);
      }).then(render);
    },

    // the camera as it is drawn (a profile's follow camera may have moved it)
    getCamera() {
      const s = state;
      return {
        position: toArray(s.camera.position),
        target: toArray(s.target),
        fov: s.perspective.fov,
        projection: s.camera.isOrthographicCamera ? "orthographic" : "perspective",
      };
    },

    // a pose for the models (or the one with id `model`): `clip` at `time` seconds through Spiffa's AnimationMixer (no
    // clip: the rest pose), morph weights by name, then, with shapes 'rules', the profile's poseModel, which may
    // overwrite the shapes it rules; dt, the clock's advance since the last pose while it plays, is left out on a jump.
    // Manual shapes (or none named) are the weights given alone.
    setPose(next) {
      return queue(() => {
        pose = next;
        applyPose(state, next?.dt ?? null);
        moveParts(state);
      }).then(render);
    },

    // the parts Adjust moves (ui-spec.md section 18, "Adjust"): [{nodes, pivot, t, q, s}], each node (a node path,
    // render/node-paths.js) turned by q ([x, y, z, w]) and sized by s about the pivot ([x, y, z]), then moved by t
    // ([x, y, z]), from its rest, in the model's own GLB scene space (glTF axes, metres); [] puts every node back.
    // Frames, captures, hits and override views show them so.
    setParts(next) {
      return queue(() => {
        parts = next;
        moveParts(state);
      }).then(render);
    },

    // an override view in place of the look: one of OVERRIDES ('clay', 'wireframe', 'normals', 'matcap',
    // 'uv-checker', 'vertex-colors'), or 'none' for the look. While one fills the panel the look draws nothing.
    // One Spiffa cannot make (its canvas gets no graphics context, say) fails, and leaves the panel showing what it did.
    setOverride(kind) {
      if (!OVERRIDES.includes(kind)) return Promise.reject(new Error(`No override view "${kind}"`));
      return queue(async () => {
        const was = override;
        override = kind;
        state.override = kind;
        try {
          await showOverride(state, overrideNeeds);
        } catch (e) {
          override = was;
          state.override = was;
          state.overrideView?.show(overrideShown(state) !== "none");
          throw e;
        }
        await probed();
      }).then(render);
    },

    // a section through the models: planes [[nx, ny, nz, constant]] in world space (glTF axes, metres;
    // a point p is cut away where n·p + constant < 0), [] for none; caps (on) close the cut of a closed mesh in the cap
    // colour. It cuts the look in its own frame, or shows on clay in the panel's place where the look cannot clip
    // (diagnostics().section); override views and hits are cut too.
    setClipping(planes, { caps = true } = {}) {
      const valid = Array.isArray(planes) && planes.every((p) => Array.isArray(p) && p.length === 4 && p.every(Number.isFinite) && Math.hypot(p[0], p[1], p[2]) > 0);
      if (!valid) return Promise.reject(new Error(`A section's planes are [nx, ny, nz, constant] with a normal: ${JSON.stringify(planes)}`));
      return queue(async () => {
        section = planes.length ? { planes: planes.map((p) => [...p]), caps: !!caps } : null;
        state.section = section;
        if (section) await probed();
        await showOverride(state, overrideNeeds);
      }).then(render);
    },

    // the wireframe over the look, a layer in its own render call, on or off
    setWireOver(on) {
      return queue(() => {
        wireOver = !!on;
        state.wire = wireOver && state.layers;
      }).then(render);
    },

    // another model as a ghost over the look, a layer in its own render call, or null:
    // {id, url, position?, yaw?, scale?} → its ModelInfo (null for none)
    setGhost(item) {
      let info = null;
      return queue(async () => {
        ghostItem = item;
        try {
          info = await ghost(state);
        } catch (e) {
          // a model that does not load is no ghost: none is left asked for
          ghostItem = null;
          throw e;
        }
      })
        .then(render)
        .then(() => info);
    },

    // the 1.8 m figure, a clay capsule standing at `at` ([x, y, z], world metres), a layer in the look's own render
    // call, or null for none. A pixels-only module refuses it with its words.
    setFigure(spec) {
      return setLayer("figure", spec);
    },

    // the concept picture over the model, a layer in the look's own render call, or null for none:
    // {image (an ImageBitmap), box: [x0, y0, x1, y1] (its figure box, pixels from its top left), side: 'front' |
    // 'back', bounds: {min, max} (world metres), opacity}, drawn as kit.js conceptLayer places it. A pixels-only module
    // refuses it with its words.
    setConcept(spec) {
      return setLayer("concept", spec);
    },

    // a stand of trees drawn by the look's createStand (render-profiles.md), or null for none: {levels: [{role, url,
    // files?}] (nearest first), from, count, seed, height, shadowReach, sway}. Spiffa loads, rehomes and prepares each
    // level as it does a model and hands the look {role, root} for each with the rest of the spec; it answers the
    // look's StandInfo. Spiffa's Three.js and a look without createStand refuse it with their words.
    setStand(spec) {
      let info = null;
      return queue(async () => {
        const s = state;
        if (spec && standRefusal(s)) throw new Error(standRefusal(s));
        standItem = spec;
        try {
          info = await stand(s);
        } catch (e) {
          // a stand that cannot be made is none: none is left asked for
          standItem = null;
          throw e;
        } finally {
          evict(s);
          loop();
        }
      })
        .then(render)
        .then(() => info);
    },

    // what the look's frames cost: {msPerFrame, frames, backend, gpuWait: 'queue' | 'read'}, from `frames` frames
    // drawn at the panel's size and pixelRatio (panel-kit.js measureLook)
    measure({ frames = 120, pixelRatio = 1 } = {}) {
      let result;
      return queue(async () => {
        if (state.gpuError) throw state.gpuError;
        result = await measureLook(state, { frames, pixelRatio });
        // a frame the GPU refused has no time
        await drewOnGpu();
      }).then(() => result);
    },

    // a number holds the clock at that time (the stage's tick gets dt 0); null lets it run
    setClock(time) {
      fixed = time;
      last = performance.now();
      loop();
    },

    // the clock held, if it runs, and one frame whose stage and stand tick by `seconds` (spiffaViewer.step)
    step(seconds) {
      fixed ??= 0;
      stepped += seconds;
      loop();
      return render();
    },

    // each model placed: {id, clips, morphs, bounds (as loaded), triangles, position, scale}
    models() {
      return state.placed.map(({ item, info }) => ({
        id: item.id,
        clips: info.clips,
        morphs: info.morphs,
        bounds: info.bounds,
        triangles: info.meshes.reduce((n, m) => n + m.triangles, 0),
        position: item.position ?? [0, 0, 0],
        scale: item.scale ?? 1,
      }));
    },

    render,

    // resolves once everything asked for is in and drawn
    async settle() {
      await settled();
      await render();
      await drewOnGpu();
    },

    // a picture of the panel's view at width × height: {blob, width, height, got, words}; got is the size the look
    // gave, when it differs it was scaled. A panel whose canvas has no size (a hidden container) has no view to capture.
    async capture({ width, height, type = "image/png" }) {
      await settled();
      let result;
      await queue(async () => {
        const s = state;
        if (!s.size) throw new Error("This panel has no size on the page, as when it is hidden: show it, then capture again.");
        const kind = overrideShown(s);
        result = kind === "none" ? await readback(s, { width, height }) : await readOverride(s, viewOf(s), originals(s).roots, kind, { width, height });
      });
      // a classic renderer drew the capture on the panel's canvas, which its size put back cleared
      if (state.renderer?.isWebGLRenderer && result.via !== "override") await render();
      // a picture of a frame the GPU refused is not the view
      await drewOnGpu();
      const canvas2d = new OffscreenCanvas(width, height);
      canvas2d.getContext("2d").putImageData(new ImageData(new Uint8ClampedArray(result.data), width, height), 0, 0);
      const s = state;
      const words = [];
      // an override view asked for is not the look, and its words are not about it; clay in the look's place says why
      if (result.via !== "override") {
        if (s.plan.drawsIn === "profile" && !["frame", "capture", "pixels"].includes(result.via)) words.push(s.camera.isOrthographicCamera ? WORDS.ortho : WORDS.postNotInCaptures);
        // the plain render in place of a frame the probe could not grade (the profile's own capture is graded)
        if (result.via === "plain" && s.probes?.frame.ok === false) words.push(WORDS.frame);
      } else if (s.override === "none") {
        words.push(clayWords(s));
      }
      return { blob: await canvas2d.convertToBlob({ type }), width, height, got: result.got, words };
    },

    // where world points [x, y, z] land on the panel, in CSS pixels from its top left; visible: in front of the
    // camera and inside the view (not tested against what hides it)
    project(points) {
      const s = state;
      s.camera.updateMatrixWorld();
      return points.map((point) => {
        const p = new s.T.Vector3(...point);
        const inView = p.clone().applyMatrix4(s.camera.matrixWorldInverse);
        p.project(s.camera);
        const front = s.camera.isOrthographicCamera || inView.z < 0;
        return {
          x: ((p.x + 1) / 2) * s.size.width,
          y: ((1 - p.y) / 2) * s.size.height,
          visible: front && Math.abs(p.x) <= 1 && Math.abs(p.y) <= 1,
        };
      });
    },

    // the surface under (x, y), CSS pixels from the panel's top left: {model (its id), node (path), mesh (the glTF
    // mesh's name), triangle (counted on across the node's primitives), barycentric, point, normal}, point and normal
    // in the model's own GLB scene space (glTF axes, Spiffa's placement undone), or null where no model shows (the side a
    // section cuts away included). A raycast of Spiffa's original graph posed as the panel's instances, so it needs no
    // profile.
    hit(x, y) {
      const s = state;
      if (!s.size) return null;
      originals(s);
      const models = s.placed.map((p) => ({ id: p.item.id, root: p.original, info: p.info }));
      return surfaceHit(models, s.camera, [(x / s.size.width) * 2 - 1, 1 - (y / s.size.height) * 2], s.section?.planes);
    },

    // builds the hits' index of the models placed, and of those placed later, in idle time, so a hit on a heavy mesh
    // need not build it first; until it is asked for, the first hit builds what it needs. The viewer asks once its
    // notes need hits on the panel (Pin mode, or pins on it), so a panel nobody pins on spends nothing on it.
    indexHits() {
      if (indexing) return Promise.resolve();
      indexing = true;
      return queue(reindex);
    },

    // where a hit's spot of the surface is now ({model?, node, triangle, barycentric}; model: the first placed when
    // left out): {point, normal} as hit gives them, or null when that model, node or triangle is not there
    locate(at) {
      const s = state;
      originals(s);
      const entry = at.model === undefined ? s.placed[0] : s.placed.find((p) => p.item.id === at.model);
      return entry ? surfaceAt(entry.original, at) : null;
    },

    // Spiffa's original graph, posed as the panel's instances: {scene, camera, roots}, for the UV layout and Adjust; for a
    // profile the originals sit in a scene of Spiffa's own, apart from the look's
    objects() {
      const s = state;
      return { ...originals(s), camera: s.camera };
    },

    // the detected table in words, for the profile popover, then the panel's own words
    features() {
      const s = state;
      const rows = describe(s.found, { probes: s.probes ?? {}, drawsIn: s.plan.drawsIn, rehomed: s.plan.rehomed, revision: s.found?.revision, cuts: s.cuts, canvasShows: s.canvasShows });
      const words = [
        ...s.words,
        ...s.dropped,
        // a borrowed renderer draws an orthographic view with the plain render; the pixels-only form gets the
        // orthographic camera itself, and nothing of it is off
        ...(s.camera.isOrthographicCamera && s.plan.drawsIn === "profile" && s.kind !== "pixels" ? [WORDS.ortho] : []),
        ...(s.section?.caps ? [WORDS.caps] : []),
      ];
      return [...rows, ...words.map((w) => ({ key: "note", words: w }))];
    },

    diagnostics() {
      const s = state;
      const backend = s.kind === "pixels" ? "pictures" : s.renderer.backend?.isWebGPUBackend ? "WebGPU" : "WebGL2";
      return {
        drawsIn: s.plan.drawsIn,
        // id: the same number for panels that share a renderer (null for the pixels-only form)
        // adapter: the WebGPU adapter's {vendor, architecture, description}, null on WebGL2 and for pictures
        renderer: { kind: s.kind, backend, classic: !!s.renderer?.isWebGLRenderer, id: rendererId(s.renderer), adapter: adapterOf(s.renderer) },
        rehomed: !!s.plan.rehomed,
        revision: s.found?.revision ?? REVISION,
        probes: s.probes,
        words: [...s.words],
        dropped: [...s.dropped],
        // Auto's choice ({key, farAt, next}) or the game's ({role, farAt, next}) for the first model placed with one
        lod: s.lod ?? null,
        // the level each model placed with lod 'game' draws, by its id
        lods: { ...s.lods },
        // the level each model placed with levels draws, by its id
        levels: { ...s.levels },
        // the sun Spiffa found in the stage (sun.js): {direction}, or null
        sun: s.sun ?? null,
        // the stand drawn now, its look's StandInfo (null: none), and why the panel draws none (null: it can)
        stand: s.stand?.info ?? null,
        standReason: standRefusal(s),
        // the settings the look knows, by name (a note's settings it does not know are dropped)
        settings: Object.keys(s.plan.drawsIn === "three" ? threeSettings : (s.found?.settings ?? {})),
        // the settings it draws with now: its look's defaults, with those given over them
        values: { ...s.settings },
        override: s.override,
        // the section and where it shows: {planes, caps, shows: 'look' | 'clay'}, or null
        section: s.section && { ...s.section, shows: onClay(s) ? "clay" : "look" },
        // what the override view that shows cannot show: [{kind: 'no-vertex-colors', node}]
        notices: notices(s.placed.map((p) => p.original), overrideShown(s)),
        // the hits' index: 'off' until indexHits asks for it, then 'building' in idle time, and 'built'
        hitIndex: !hitsIndex ? "off" : hitsIndex.left() ? "building" : "built",
        // why the last redraw no caller asked for (after a resize) failed; null once one draws again
        redrawError: s.redrawError ?? null,
        // the GPU's first error while the panel drew (gpu-errors.js), its words; null while it raised none
        gpuError: s.gpuError?.message ?? null,
        // what withState keeps of a profile's renderer and the panel's scene, as plain data (null for the pixels-only
        // form, and on Spiffa's own renderer, whose canvas is another panel's between frames)
        state: s.kind === "factory" || s.kind === "instance" ? stateOf(s.renderer, s.scene, partsOf(s)) : null,
      };
    },

    dispose() {
      disposed = true;
      hitsIndex?.stop();
      loop();
      return frames.finally(() => {
        content?.dispose?.();
        dispose(state);
      });
    },
  };
}
