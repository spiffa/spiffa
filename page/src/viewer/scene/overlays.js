// A scene's layers (ui-spec.md section 19, "Layers and overlays") as SVG paths over a panel, defined by the data: the
// scene style's `layers` (style.js: the project's, then the draw list's own, each later one taking the place of an
// earlier one of its id), else Spiffa's one generic layer, All (DEFAULT_LAYERS). Each layer shows the draw list's overlays
// of a role (polylines, rings and labels), the items at a field of it (outlines of lanes, plots, stretches of the path…)
// or its props of some kinds or tags (a ring round each), draped on the ground with heightAt and projected to the
// panel's CSS pixels. Pure: no three, no DOM.
//
// A layer's definition (docs/scene-styles.md, *Layers*):
//   {id, label, on? (on while the address names no layers), and what it shows, one of
//    overlays: "<role>", the draw list's overlays of that role, each drawn as its kind says;
//    field: "<field>", the list at that field of the draw list ("layers.plots"), each item drawn as `shape` says:
//      "line" (the default: through its `points`), "band" (along its `points`, `width` the item's key of its whole
//      width, or `halfWidths` the key of its half width at each point, else `half` metres, 0.5), "rectangle" (its
//      `center`, `size` [x, z] and `yaw`), "stretch" (the path from its `start` metres along it to its `end`, as wide
//      as the path; none on a scene without a path) or "ring" (round its `position`, `radius` metres);
//    kinds: [kind…] or tags: [tag…], the props of those kinds, or with any of those `tags`, a ring of `radius` metres
//      (1) round each;
//    all: true, every overlay, and every list under the draw list's `layers` as lines;
//   and text?: the item's key whose value is written at it}
import { fieldAt, heightAt, pathAt } from "./drawlist.js";
import { mergeById, styleOf } from "./style.js";

// Spiffa's own layer, the only one it names, while the data defines none
export const DEFAULT_LAYERS = Object.freeze([{ id: "all", label: "All", all: true }]);
// a layer's id: letters, digits, "-", "_" and "."; "-" alone in the address is no layer on
const ID = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;
export const NONE = "-";

// layerDefs(dl) → the definitions of the draw list's layers in the Dropdown's order: its style's, each with an id and
// a label, else Spiffa's
export function layerDefs(dl) {
  const own = mergeById(styleOf(dl).layers).filter((d) => typeof d.id === "string" && ID.test(d.id) && typeof d.label === "string" && d.label);
  return own.length ? own : DEFAULT_LAYERS;
}

// the lists under the draw list's `layers`
const layerLists = (dl) => Object.values(dl.layers && typeof dl.layers === "object" ? dl.layers : {}).filter(Array.isArray);
// the props a layer of kinds or tags shows
const propsOf = (dl, def) =>
  (dl.props ?? []).filter(
    (p) =>
      Array.isArray(p?.position) &&
      ((Array.isArray(def.kinds) && def.kinds.includes(p.kind)) || (Array.isArray(def.tags) && Array.isArray(p.tags) && p.tags.some((t) => def.tags.includes(t)))),
  );
// whether a layer shows the overlay `o`, and the overlays it shows
const showsOverlay = (def, o) => def.all === true || (typeof def.overlays === "string" && o?.role === def.overlays);
const overlaysOf = (dl, def) => (dl.overlays ?? []).filter((o) => showsOverlay(def, o));

// whether a layer has anything to show in the draw list (an overlay of its role, an item at its path, a prop of its
// kinds or tags)
function shows(dl, def) {
  if (def.all === true) return overlaysOf(dl, def).length > 0 || layerLists(dl).some((items) => items.length > 0);
  if (typeof def.overlays === "string") return overlaysOf(dl, def).length > 0;
  if (typeof def.field === "string") return Array.isArray(fieldAt(dl, def.field)) && fieldAt(dl, def.field).length > 0;
  return propsOf(dl, def).length > 0;
}

// rolesOf(dl) → [{id, label}]: the layers the draw list has anything to show in, in the Dropdown's order
export const rolesOf = (dl) => layerDefs(dl).flatMap((def) => (shows(dl, def) ? [{ id: def.id, label: def.label }] : []));

// layersOn(dl, address) → the Set of the ids of the layers on: the address's layers (`layers`, its ids with commas;
// NONE for none), else, while it names none (null), the draw list's layers that are `on`
export function layersOn(dl, address) {
  if (address === NONE) return new Set();
  if (address) return new Set(address.split(",").filter(Boolean));
  return new Set(dl ? layerDefs(dl).flatMap((d) => (d.on === true ? [d.id] : [])) : []);
}

// the address's layers for the ids on: none (null) while they are the ones on by default, NONE for no layer on
export function layersAddress(dl, ids) {
  const on = layersOn(dl, null);
  if (ids.length === on.size && ids.every((id) => on.has(id))) return null;
  return ids.length ? ids.join(",") : NONE;
}

// how far apart a draped line's points are at most, in metres, and how many sides a ring has
const STEP = 2;
const RING_SIDES = 48;
// how far above the ground a draped line runs, so the ground never hides it where the grid's triangles bulge
const LIFT = 0.05;

// the points of a line through `corners` ([x, z] each), every STEP metres at most, on the ground (a scene note's
// span and area too, SceneShapes.jsx)
export function drape(dl, corners, closed = false) {
  const ring = closed ? [...corners, corners[0]] : corners;
  const points = [];
  for (let i = 0; i < ring.length; i++) {
    const [x, z] = ring[i];
    if (i > 0) {
      const [px, pz] = ring[i - 1];
      const steps = Math.ceil(Math.hypot(x - px, z - pz) / STEP);
      for (let k = 1; k < steps; k++) {
        const t = k / steps;
        points.push([px + (x - px) * t, pz + (z - pz) * t]);
      }
    }
    if (!(closed && i === ring.length - 1)) points.push([x, z]);
  }
  return points.map(([x, z]) => [x, heightAt(dl, x, z) + LIFT, z]);
}

// the corners of a ring of `radius` metres round [x, y, z], and the ring on the ground
const circle = ([x, , z], radius) =>
  Array.from({ length: RING_SIDES }, (_, i) => [x + radius * Math.cos((i * 2 * Math.PI) / RING_SIDES), z + radius * Math.sin((i * 2 * Math.PI) / RING_SIDES)]);
const ring = (dl, point, radius) => drape(dl, circle(point, radius), true);

// a line `half` metres each side of the polyline `points` ([x, y, z] each) as one outline: along its left, then back
// along its right; halfs(i) is the half width at point i
function band(points, halfs) {
  const left = [];
  const right = [];
  points.forEach(([x, , z], i) => {
    const [a, b] = [points[Math.max(i - 1, 0)], points[Math.min(i + 1, points.length - 1)]];
    const l = Math.hypot(b[0] - a[0], b[2] - a[2]) || 1;
    const [dx, dz] = [(b[0] - a[0]) / l, (b[2] - a[2]) / l];
    const h = halfs(i);
    left.push([x + dz * h, z - dx * h]);
    right.push([x - dz * h, z + dx * h]);
  });
  return [...left, ...right.reverse()];
}

// a field's rectangle (a selected prop's footprint too): its centre, its size [across x, across z] and its turn
// (radians) about up
export function rectangle({ center: [cx, , cz], size: [sx, sz], yaw = 0 }) {
  const [c, s] = [Math.cos(yaw), Math.sin(yaw)];
  return [
    [-1, -1],
    [1, -1],
    [1, 1],
    [-1, 1],
  ].map(([u, v]) => {
    const [x, z] = [(u * sx) / 2, (v * sz) / 2];
    return [cx + x * c + z * s, cz - x * s + z * c];
  });
}

// a stretch of the path, from `start` metres along it to `end`, as wide as the path
function stretch(dl, { start, end }) {
  const distances = [];
  for (let s = start; s < end; s += STEP) distances.push(s);
  distances.push(end);
  const points = distances.map((s) => pathAt(dl, s).point);
  return band(points, () => dl.path.width / 2);
}

// a band's half width at point i of item `item` (a layer's `width`, `halfWidths` and `half`)
function halfOf(item, def) {
  const half = typeof def.half === "number" ? def.half : 0.5;
  if (typeof def.halfWidths === "string") return (i) => item[def.halfWidths]?.[i] ?? half;
  if (typeof def.width === "string") return () => item[def.width] / 2;
  return () => half;
}
// the words a layer's item has, its `text` key's
const textOf = (item, def) => (typeof def.text === "string" ? item?.[def.text] : undefined);

// the shapes of a field layer's items by its `shape`, each [{corners ([x, z]), closed, label?}]
const SHAPES = {
  line: (dl, items, def) =>
    items.filter((item) => item?.points?.length > 1).map((item) => ({ corners: item.points.map(([x, , z]) => [x, z]), closed: false, label: textOf(item, def) })),
  band: (dl, items, def) => items.map((item) => ({ corners: band(item.points, halfOf(item, def)), closed: true, label: textOf(item, def) })),
  rectangle: (dl, items, def) => items.map((item) => ({ corners: rectangle(item), closed: true, label: textOf(item, def) })),
  stretch: (dl, items, def) => (dl.path ? items.map((item) => ({ corners: stretch(dl, item), closed: true, label: textOf(item, def) })) : []),
  ring: (dl, items, def) =>
    items.filter((item) => Array.isArray(item?.position)).map((item) => ({ corners: circle(item.position, def.radius ?? 1), closed: true, label: textOf(item, def) })),
};

// the SVG path through screen points ({x, y, front}): a point behind the camera (front false) breaks it
export function pathOf(at, closed) {
  let d = "";
  let pen = false;
  for (const p of at) {
    if (p.front === false) {
      pen = false;
      continue;
    }
    d += `${pen ? "L" : "M"}${p.x.toFixed(1)} ${p.y.toFixed(1)}`;
    pen = true;
  }
  return closed && at.every((p) => p.front !== false) ? `${d}Z` : d;
}

// the screen point of a label: over its first point
const labelAt = (project, point) => {
  const [p] = project([point]);
  return p.front === false ? null : { x: p.x, y: p.y };
};

// overlayPaths(dl, project, ids) → [{d, kind, role, label?, at?}]: the paths of the layers of `ids` (a Set of layer
// ids) that are on, draped on the ground and projected with project(points) → [{x, y, front}] (front false: behind
// the camera). role is the layer's id; kind is the overlay's own (polyline, ring), ring for a prop's, or outline for a
// field's item; label is the words drawn at `at`, the screen point of its spot (a label overlay has no path: d is "").
// The overlays come first, in the draw list's order, then each field's and each prop layer's, in the layers' order.
export function overlayPaths(dl, project, ids) {
  const paths = [];
  const on = layerDefs(dl).filter((def) => ids.has(def.id));
  const push = (role, kind, points, closed, label) => {
    const at = label ? labelAt(project, points[0]) : null;
    paths.push({ d: pathOf(project(points), closed), kind, role, ...(at && { label, at }) });
  };
  for (const o of dl.overlays ?? []) {
    const def = on.find((d) => showsOverlay(d, o));
    if (!def || !o.points?.length) continue;
    if (o.kind === "label") {
      const at = o.label ? labelAt(project, o.points[0]) : null;
      if (at) paths.push({ d: "", kind: "label", role: def.id, label: o.label, at });
      continue;
    }
    const points = o.kind === "ring" ? ring(dl, o.points[0], o.radius ?? 1) : drape(dl, o.points.map(([x, , z]) => [x, z]));
    const at = o.label ? labelAt(project, o.points[0]) : null;
    paths.push({ d: pathOf(project(points), o.kind === "ring"), kind: o.kind, role: def.id, ...(at && { label: o.label, at }) });
  }
  for (const def of on) {
    if (def.all === true) {
      for (const items of layerLists(dl)) {
        for (const shape of SHAPES.line(dl, items, def)) push(def.id, "outline", drape(dl, shape.corners, false), false, shape.label);
      }
    } else if (typeof def.field === "string") {
      const items = fieldAt(dl, def.field);
      if (!Array.isArray(items) || !items.length) continue;
      for (const shape of (SHAPES[def.shape] ?? SHAPES.line)(dl, items, def)) {
        const points = drape(dl, shape.corners, shape.closed);
        push(def.id, "outline", points, shape.closed, shape.label);
      }
    } else if (typeof def.overlays !== "string") {
      for (const p of propsOf(dl, def)) push(def.id, "ring", ring(dl, p.position, def.radius ?? 1), true, textOf(p, def));
    }
  }
  return paths;
}
