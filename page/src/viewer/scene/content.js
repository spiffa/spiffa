// A scene as the viewer's content (viewer/content.js; ui-spec.md sections 19 and 20): a version's draw list, drawn as
// Spiffa's own content in Spiffa's own plain three.js renderer, whatever profiles are registered (no profile draws a
// scene). Its state in the viewer (Map or 3D, the named cameras, the layers, the readout, the toolbar, the notes'
// tools) is scene-view.jsx's, its slots scene-slot.jsx's. Its notes are scene anchors (anchors.js, which
// internal/scene checks and puts into words): pins, spans, areas, Adjusts on props and Screenshots, each at its point
// or, a span, along the path, and the server carries them to later versions with their props and, on a scene with a
// path, with the path (current, moved or outdated).
import {
  BoxGeometry,
  Box3,
  BufferAttribute,
  BufferGeometry,
  CircleGeometry,
  Color,
  CylinderGeometry,
  DirectionalLight,
  DoubleSide,
  Euler,
  Float32BufferAttribute,
  Group,
  HemisphereLight,
  InstancedMesh,
  Matrix4,
  Mesh,
  MeshBasicMaterial,
  MeshLambertMaterial,
  Plane,
  Quaternion,
  Raycaster,
  Shape,
  ShapeGeometry,
  Vector2,
  Vector3,
} from "three/webgpu";
import { api, blobUrl } from "../../api.js";
import { screenMedia } from "../../notes/NotesLayer.jsx";
import { threeSettingsSchema } from "../../render/defaults.js";
import { SLOTS } from "../bookmarks.js";
import { cleanSettings } from "../schema-controls.js";
import { adjustOf, hidesNote, noteContext, pointAnchor, scenePinPoint, screenshotAnchor, spotWords } from "./anchors.js";
import { cameraDefs, cameraGroups, DEFAULT_CAMERAS, firstCamera, isCameraId, modeOf, sceneCameras } from "./cameras.js";
import { heightAt, parseDrawList } from "./drawlist.js";
import { createScenePick, hitScene } from "./pick.js";
import { readoutWords } from "./Readout.jsx";
import { useSceneSlot } from "./scene-slot.jsx";
import { Overlay, SCENE_SETTINGS, Tools, useScene } from "./scene-view.jsx";
import { Compose } from "./SceneTools.jsx";
import { mergeStyles } from "./style.js";
import { BACKGROUND, buildScene } from "./three-scene.js";

// Spiffa's three as the scene is built in it (three-scene.js, pick.js)
const THREE = {
  Box3,
  BoxGeometry,
  BufferAttribute,
  BufferGeometry,
  CircleGeometry,
  Color,
  CylinderGeometry,
  DirectionalLight,
  DoubleSide,
  Euler,
  Float32BufferAttribute,
  Group,
  HemisphereLight,
  InstancedMesh,
  Matrix4,
  Mesh,
  MeshBasicMaterial,
  MeshLambertMaterial,
  Plane,
  Quaternion,
  Raycaster,
  Shape,
  ShapeGeometry,
  Vector2,
  Vector3,
};

// the tools the address opens with: Pin, Span and Area (an Adjust is its draft's, which the composer opens again)
const OPENING_TOOLS = ["pin", "span", "area"];

// the view state the address opens with, as a scene reads it: a named camera's mode wins (Map for Spiffa's map, else 3D,
// before the data that defines it is in; scene-view.jsx puts a camera of the data in its own mode once it is); a
// bookmark's number (1–9) is kept and names no mode (the viewer recalls the bookmark, its mode with it); mode=3d is
// 3D, anything else Map; at most 2 panels; the look is always Spiffa's own Three.js (a profile in the address
// is ignored), and a model's view settings (ortho, the override view, the UV layout, the LOD, Distance, Section, the
// turntable, the light copy) mean nothing to a scene
function opening(state) {
  const named = isCameraId(state.preset) ? state.preset : null;
  const preset = named ?? (SLOTS.includes(state.preset) ? state.preset : null);
  const mode = named ? (modeOf(null, named) === "map" ? null : "3d") : state.mode === "3d" ? "3d" : null;
  const panels = Math.min(state.panels, 2);
  return {
    ...state,
    mode,
    preset,
    tool: OPENING_TOOLS.includes(state.tool) ? state.tool : null,
    panels,
    cmp: panels === 2 ? state.cmp : "off",
    profile: null,
    ortho: false,
    override: "none",
    uv: false,
    lod: null,
    distance: null,
    cut: null,
    turn: false,
    copy: false,
  };
}

// a file's bytes read as JSON, give({loaded}) as they come in
async function readJson(url, signal, give) {
  const res = await fetch(url, { signal });
  if (!res.ok) throw new Error(`${res.status} ${res.statusText || "from the server"}`);
  const reader = res.body.getReader();
  const chunks = [];
  let loaded = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    chunks.push(value);
    loaded += value.length;
    give(loaded);
  }
  return JSON.parse(await new Blob(chunks).text());
}

// why a kit did not load, in words: an HTTP answer's status as the draw list's own (readJson), else the error's message
const kitError = (e) => (e?.response?.status ? `${e.response.status} ${e.response.statusText || "from the server"}` : e?.message || String(e));

// the scene style of the asset `slug` (GET /api/scene-style, style.js): the style its project's spiffa.json allows by
// the name the asset gives (sceneStyle), else the project's one style, read with each scene; `shown` is the asset on
// screen, read again when the slug is another's. One that cannot be read is warned of on the console, and the scene
// draws without it
async function projectStyle(slug, shown) {
  try {
    const asset = shown?.slug === slug ? shown : await api("GET", `/api/assets/${slug}`);
    return await api("GET", `/api/scene-style?${new URLSearchParams({ project: asset.handle ?? "", name: asset.sceneStyle ?? "" })}`);
  } catch (e) {
    console.warn(`Spiffa couldn't read the scene style of ${slug}: ${e?.message || e}. The scene draws without it.`);
    return {};
  }
}

// The draw list `file` of version `version` in view h's panel: read with its style (its project's, then its own `style`,
// style.js), its kits loaded with the panel's loader, built in
// Spiffa's three and set as the panel's content, with its pick proxy and named cameras kept on h (pick.js hitScene,
// scene-view.jsx). A kit file the version lacks leaves its props as magenta boxes, counted as unmapped; one that does
// not load leaves them as magenta boxes too, but the kit is named with why (built.info.failed, Readout.jsx) and warned
// of on the console, so a failed load never reads as art the kit lacks. The bytes of the draw list and its kits go to
// onProgress together. Info is the bounds, the cameras the data defines (cameras.js) and the first of Map and of 3D
// (frame, cameras).
async function load(h, source, { signal, onProgress, open, ctx, file, version }) {
  const kitFiles = version.files.filter((f) => f.role === "kit" && !f.missing && !f.purged);
  // the bytes in so far of each file, out of the draw list's and every kit's size
  const loaded = new Map();
  const total = file.size + kitFiles.reduce((sum, f) => sum + f.size, 0);
  const give = (key) => (bytes) => {
    loaded.set(key, bytes);
    onProgress({ loaded: [...loaded.values()].reduce((sum, n) => sum + n, 0), total });
  };
  const [json, project] = await Promise.all([readJson(blobUrl(file.hash, file.name), signal, give(file.hash)), projectStyle(source.asset, ctx.asset)]);
  const parsed = parseDrawList(json);
  const dl = { ...parsed, style: mergeStyles(project, parsed.style) };
  if (signal.aborted) return null;
  const panel = await open(null, { ...SCENE_SETTINGS, ...cleanSettings(threeSettingsSchema, ctx.view.current.settings) });
  if (signal.aborted) return null;
  const names = [...new Set((dl.props ?? []).map((p) => p.kit).filter(Boolean))];
  const held = [];
  const kits = new Map();
  const failed = new Map();
  await Promise.all(
    names.map(async (name) => {
      const f = kitFiles.find((k) => k.name === name.split("/").pop());
      if (!f) return;
      try {
        const kit = await panel.loadFile(blobUrl(f.hash, f.name), ({ loaded: bytes }) => give(f.hash)(bytes));
        held.push(kit);
        kits.set(name, kit.gltf);
      } catch (e) {
        // its props draw as magenta boxes, and the kit is named with why
        failed.set(name, kitError(e));
        if (!signal.aborted) console.warn(`Spiffa couldn't load the kit ${name} (${f.name}); its props show as magenta boxes.`, e);
      }
    }),
  );
  const release = () => held.forEach((kit) => kit.release());
  if (signal.aborted) {
    release();
    return null;
  }
  const built = buildScene(THREE, dl, kits, failed);
  const pick = createScenePick(THREE, dl);
  await panel.setContent({
    root: built.group,
    background: new Color(BACKGROUND),
    dispose() {
      built.dispose();
      pick.dispose();
      release();
    },
  });
  if (signal.aborted) return null;
  const cameras = sceneCameras(dl);
  const defs = cameraDefs(dl);
  Object.assign(h, { drawList: dl, built, pick, cameras, cameraDefs: defs });
  const half = dl.size / 2;
  const [low, high] = dl.heights.reduce(([a, b], v) => [Math.min(a, v), Math.max(b, v)], [Infinity, -Infinity]);
  const first = { map: firstCamera(dl, cameras, "orthographic"), overview: firstCamera(dl, cameras, "perspective") };
  return { bounds: { min: [-half, low, -half], max: [half, high, half] }, cameras, first };
}

// a scene's notes' marks in Map: on the ground, in world XZ metres, drawn where the panel's camera puts them now (its
// project), and kept from where the camera looks straight down (unproject) to a centimetre
function groundMedia({ panel, drawList }, size) {
  return {
    space: "world-xz",
    toScreen([x, z]) {
      const [p] = panel.project([[x, heightAt(drawList, x, z), z]]);
      return [p.x, p.y];
    },
    toMedia([sx, sy]) {
      const at = new Vector3((sx / size.width) * 2 - 1, 1 - (sy / size.height) * 2, 0).unproject(panel.objects().camera);
      return [Math.round(at.x * 100) / 100, Math.round(at.z * 100) / 100];
    },
  };
}

export const scene = {
  kind: "scene",
  // a scene opens in Map; its use() gives the rig of the mode on screen (Map or 3D, scene-view.jsx)
  rig: { controls: "map" },
  urlKeys: ["mode", "layers", "tool"],
  // the notes' words for a scene (content.js words)
  words: {
    missed: "Click on the scene to pin a note",
    empty: "Nothing shows yet: take the screenshot once the scene is in",
    off: "Off the scene: what's here",
  },
  opening,
  load,
  // the first camera: the map, or in 3D the overview (cameras.js firstCamera); the host places the one the address named
  frame: ({ first }, { projection }) => (projection === "orthographic" ? first.map : first.overview),
  // the named cameras of the host's Cameras Dropdown (cameras.js sceneCameras: the ones the data defines), each null
  // where the draw list has nothing its definition names
  cameras: ({ cameras }) => Object.fromEntries(Object.entries(cameras).map(([name, camera]) => [name, camera && { camera }])),
  camerasLabel: "Cameras",
  // the Dropdown's cameras before a draw list is in: Spiffa's own; once one is, its data's (scene-view.jsx cameraGroups)
  cameraGroups: cameraGroups(DEFAULT_CAMERAS),
  hit: hitScene,
  // its notes (ui-spec.md section 20): anchors.js's anchors, in the panel's camera and view; an Adjust with a change is
  // kept when another note goes beside the viewer
  noteKinds: ["pin", "span", "area", "adjust"],
  holds: ({ anchor }) => anchor?.shape === "adjust" && Object.values(adjustOf(anchor)).some(Boolean),
  describe: spotWords,
  pinAnchor: (hit, ctx) => pointAnchor(ctx.view.drawList, hit, noteContext(ctx)),
  screenshotAnchor: ({ panels, image, ...ctx }) =>
    screenshotAnchor({
      ...noteContext({ ...ctx, page: null }),
      screenshot: { image, panels: panels.map(({ view: h, source, label }) => ({ label, asset: source.asset, version: source.version, role: h.role })) },
    }),
  screenshotPin: ({ point, target, path, near }) => ({ point, target, ...(path && { path }), ...(near && { near }) }),
  pinWords: (pin) => (pin.point && pin.target ? readoutWords(pin) : null),
  pinPoint: scenePinPoint,
  // a note on a prop (an Adjust's, or a pin's or a Screenshot pin's target) is on that prop; a pin is behind what is
  // nearer at its place on the screen, but never behind its own prop, nor the ground under its own spot (hidesNote)
  pinNode: (t, mark) => (mark ? mark.pin?.target?.id : (t.anchor.adjust?.id ?? t.anchor.target?.id)),
  hides: hidesNote,
  // marks in Map stay on the ground; in 3D they are the canvas's, at the note's camera, as a model's
  media: ({ size, view, state }) => (state?.mode !== "3d" && view?.panel && view.drawList ? groundMedia(view, size) : screenMedia(size)),
  use: useScene,
  useSlot: useSceneSlot,
  Tools,
  Overlay,
  Compose,
};
