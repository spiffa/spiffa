// A scene's named cameras (ui-spec.md section 19, the Cameras Dropdown), defined by the data: Spiffa's two generic ones
// (DEFAULT_CAMERAS), then the scene style's `cameras` (style.js: the project's, then the draw list's own), each later
// one taking the place of an earlier one of its id (style.js mergeById). Each definition is resolved on the draw list
// to a Camera of the viewer's rig (camera.js), or to null where the draw list has nothing it names. Pure: no three.
//
// A camera's definition (docs/scene-styles.md, *Cameras*):
//   {id, label, projection?: "perspective" | "orthographic", fov? (degrees, 50), shows? (an orthographic one's metres
//    from top to bottom; the terrain's side), and either
//    frame: "all" | {kinds: [kind…]} | {items: [prop id…]}, direction? ([x, y, z], [1, 0.75, -1]): it looks at the
//      middle of the terrain's, or of those props', bounds from that way, as far back as shows them whole; or
//    look: place | [place…] and from: place | [place…]: what it looks at and where it stands, each the first place of
//      the list the draw list has}
// A place is one of
//   {point: [x, y, z]}; {path: metres | "start" | "middle" | "end" | "<field>"}, the path's centre line that far along
//   it (a field names a number in the draw list, such as "marks.focus"), `by` metres further along; none on a scene
//   without a path; {kinds: [kind…]}, the first prop of any of them; {items: [id…]}, the first prop of any of those
//   ids; {field: "<field>"}, the point [x, y, z] the draw list holds there ("marks.spots.0.position"); {look: true} (in
//   `from` only), the point it looks at
// moved, in this order, `along` metres the way the path runs there (+z away from the path) and `left` metres to its
// left (+x), by `offset` [x, y, z], and then set `ground` metres above the ground there or raised `up` metres.
import { fieldAt, heightAt, pathAt, pathLength } from "./drawlist.js";
import { mergeById, styleOf } from "./style.js";

// Spiffa's own cameras, the only ones it names: the map, top-down over the whole terrain from 300 m with +z up the screen
// (the rig's map controls), and the overview of everything. A style may define either again, but not take it away.
export const DEFAULT_CAMERAS = Object.freeze([
  { id: "map", label: "Map", projection: "orthographic", look: { point: [0, 0, 0] }, from: { point: [0, 300, 0] } },
  { id: "overview", label: "Overview", frame: "all" },
]);
// the first camera of Map and of 3D (content.js frame), and the words for a camera the draw list has nothing for
export const MAP = "map";
export const OVERVIEW = "overview";
export const NOT_IN_FILE = "Not in this scene file";
// the words for a camera a note, a bookmark or the address names by an id the data does not define
export const NOT_IN_DATA = "this camera is not in this scene's data";

// an id the address and a note's camera keep: letters, digits, "-", "_" and "." (no bookmark's 1–9)
const ID = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;
export const isCameraId = (id) => typeof id === "string" && ID.test(id) && !/^[1-9]$/.test(id);

const FOV = 50;
const DIRECTION = [1, 0.75, -1];

// cameraDefs(dl) → the definitions of the draw list's cameras in the Dropdown's order: Spiffa's, then its style's, each
// with an id and a label
export const cameraDefs = (dl) => mergeById(DEFAULT_CAMERAS, styleOf(dl).cameras).filter((d) => isCameraId(d.id) && typeof d.label === "string" && d.label);

const isPoint = (v) => Array.isArray(v) && v.length === 3 && v.every((n) => typeof n === "number" && Number.isFinite(n));
const number = (v) => typeof v === "number" && Number.isFinite(v);
// the way +z, away from the path
const PLUS_Z = { dx: 0, dz: 1 };

// the distance along the path a place's `path` names, or null
function alongOf(dl, path) {
  if (number(path)) return path;
  if (path === "start") return dl.path.distances[0];
  if (path === "middle") return pathLength(dl) / 2;
  if (path === "end") return pathLength(dl);
  const v = fieldAt(dl, path);
  return number(v) ? v : null;
}

// a place's own point, with the way the path runs there ({point, dx, dz}), or null
function baseOf(dl, p, look) {
  if (p.point !== undefined) return isPoint(p.point) ? { point: p.point, ...PLUS_Z } : null;
  if (p.path !== undefined) {
    if (!dl.path) return null;
    const along = alongOf(dl, p.path);
    return along === null ? null : pathAt(dl, number(p.by) ? along + p.by : along);
  }
  const propOf = (test) => dl.props?.find((q) => test(q) && isPoint(q.position)) ?? null;
  if (Array.isArray(p.kinds)) {
    const prop = propOf((q) => p.kinds.includes(q.kind));
    return prop && { point: prop.position, ...PLUS_Z };
  }
  if (Array.isArray(p.items)) {
    const prop = propOf((q) => p.items.includes(q.id));
    return prop && { point: prop.position, ...PLUS_Z };
  }
  if (p.field !== undefined) {
    const v = fieldAt(dl, p.field);
    return isPoint(v) ? { point: v, ...PLUS_Z } : null;
  }
  if (p.look === true) return look ? { point: look, ...PLUS_Z } : null;
  return null;
}

// placeOf(dl, places, look) → the point [x, y, z] of the first of `places` (a place or a list of them) the draw list
// has, moved as it says; null for none. `look` is the point a camera looks at, for a place {look: true}.
export function placeOf(dl, places, look = null) {
  for (const p of Array.isArray(places) ? places : [places]) {
    if (!p || typeof p !== "object") continue;
    const base = baseOf(dl, p, look);
    if (!base) continue;
    const { dx, dz } = base;
    let [x, y, z] = base.point;
    if (number(p.along)) {
      x += dx * p.along;
      z += dz * p.along;
    }
    // the left of the direction (dx, dz) is (dz, -dx)
    if (number(p.left)) {
      x += dz * p.left;
      z -= dx * p.left;
    }
    if (isPoint(p.offset)) {
      x += p.offset[0];
      y += p.offset[1];
      z += p.offset[2];
    }
    if (number(p.ground)) y = heightAt(dl, x, z) + p.ground;
    else if (number(p.up)) y += p.up;
    return [x, y, z];
  }
  return null;
}

// the bounds [min, max] a frame names: the terrain's ("all"), or the places of the props of its kinds or items; null
// for none
function boundsOf(dl, frame) {
  if (frame === "all") {
    const half = dl.size / 2;
    const [low, high] = dl.heights.reduce(([a, b], v) => [Math.min(a, v), Math.max(b, v)], [Infinity, -Infinity]);
    return [
      [-half, low, -half],
      [half, high, half],
    ];
  }
  const kinds = Array.isArray(frame?.kinds) ? frame.kinds : null;
  const items = Array.isArray(frame?.items) ? frame.items : null;
  const points = (dl.props ?? []).filter((p) => isPoint(p.position) && (kinds?.includes(p.kind) || items?.includes(p.id))).map((p) => p.position);
  if (!points.length) return null;
  return [0, 1].map((end) => [0, 1, 2].map((k) => (end ? Math.max : Math.min)(...points.map((p) => p[k]))));
}

// the camera that frames `frame` from `direction`: at the middle of its bounds, as far back as keeps a sphere round
// them (of 1 m at least) in its field of view
function framed(dl, def, fov) {
  const bounds = boundsOf(dl, def.frame);
  if (!bounds) return null;
  const [min, max] = bounds;
  const target = [0, 1, 2].map((k) => (min[k] + max[k]) / 2);
  const radius = Math.max(Math.hypot(...[0, 1, 2].map((k) => max[k] - min[k])) / 2, 1);
  const way = isPoint(def.direction) && Math.hypot(...def.direction) > 0 ? def.direction : DIRECTION;
  const length = Math.hypot(...way);
  const distance = radius / Math.sin(((fov / 2) * Math.PI) / 180);
  const position = target.map((v, k) => v + (way[k] / length) * distance);
  if (def.projection === "orthographic") return { position, target, fov, projection: "orthographic", height: number(def.shows) ? def.shows : 2 * radius };
  return { position, target, fov, projection: "perspective" };
}

// resolveCamera(dl, def) → the Camera of a camera's definition on the draw list, or null where it has nothing the
// definition names
export function resolveCamera(dl, def) {
  const fov = number(def.fov) && def.fov > 0 && def.fov < 180 ? def.fov : FOV;
  if (def.frame !== undefined) return framed(dl, def, fov);
  const target = placeOf(dl, def.look);
  const position = target && placeOf(dl, def.from, target);
  if (!position) return null;
  if (def.projection === "orthographic") return { position, target, fov, projection: "orthographic", height: number(def.shows) ? def.shows : dl.size };
  return { position, target, fov, projection: "perspective" };
}

// sceneCameras(dl) → {id: Camera | null}: each of the draw list's cameras (cameraDefs), null where it has nothing the
// definition names
export function sceneCameras(dl) {
  return Object.fromEntries(cameraDefs(dl).map((def) => [def.id, resolveCamera(dl, def)]));
}

// the first camera of the mode (orthographic: Map, else 3D) of the draw list's cameras: the map's or the overview's,
// else Spiffa's own
export function firstCamera(dl, cameras, projection) {
  const id = projection === "orthographic" ? MAP : OVERVIEW;
  return cameras[id] ?? resolveCamera(dl, DEFAULT_CAMERAS.find((d) => d.id === id));
}

// modeOf(defs, id) → the mode the camera `id` shows in: "map" for an orthographic one, else "3d"; before its
// definition is known (defs null), Spiffa's map is Map and any other 3D
export function modeOf(defs, id) {
  const def = (defs ?? DEFAULT_CAMERAS).find((d) => d.id === id);
  if (def) return def.projection === "orthographic" ? "map" : "3d";
  return id === MAP ? "map" : "3d";
}

// the Cameras Dropdown's one group (viewer/content.js cameraGroups) of the camera definitions `defs` (cameraDefs), each
// by its label, disabled with NOT_IN_FILE while the draw list has nothing it names
export const cameraGroups = (defs) => [{ title: null, items: defs.map((d) => [d.id, d.label, NOT_IN_FILE]) }];

// whether the rig's camera `now` is at `camera` (a named one, as the rig placed it): the same projection, the target
// within 1 mm, and the place and field of view (a perspective camera's) or the height (an orthographic one's, whose
// place the rig sets back from the target to show it)
const MM = 0.001;
const apart = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);
export function atCamera(camera, now) {
  if (!camera || !now || camera.projection !== (now.projection ?? "perspective") || apart(camera.target, now.target) > MM) return false;
  if (camera.projection === "orthographic") return Math.abs(camera.height - now.height) <= MM;
  return apart(camera.position, now.position) <= MM && Math.abs(camera.fov - now.fov) <= 0.01;
}
