// A scene's style (docs/scene-styles.md): what a project adds to Spiffa's neutral scene viewer: its own prop kinds,
// cameras and layers. Spiffa itself knows no kind, and names only its generic cameras and layer (cameras.js
// DEFAULT_CAMERAS, overlays.js DEFAULT_LAYERS): without a style a prop with no kit node is a magenta box, and every prop
// turns by its yaw alone. A style gives
// - shapes: a kind's plain shape, drawn where no kit node is, standing on its origin: {box: [x, y, z]} or
//   {cylinder: [top radius, bottom radius, height], segments, axis: "y" | "x" | "z"}, in `colour` ("#rrggbb");
// - nodes: another kit node name to try for an asset's, by the asset;
// - turns: degrees a kind's shape is turned about up, on top of its yaw;
// - tilts: the kinds that lean by their tilt (about their own z, after the yaw);
// - cameras: the Cameras menu's cameras, each {id, label, …} (cameras.js);
// - layers: the Layers menu's layers, each {id, label, …} (overlays.js).
// It comes from two places, the later winning per key: the style the asset's project allows in its spiffa.json (by the
// name the asset gives, else the project's one style; served at GET /api/scene-style) and the draw list's own `style`.
// Pure: no three, no DOM.

export const EMPTY_STYLE = Object.freeze({ shapes: {}, nodes: {}, turns: {}, tilts: [], cameras: [], layers: [] });

// a style's object of `key`, or {} for anything else
const record = (v) => (v && typeof v === "object" && !Array.isArray(v) ? v : {});
const list = (v) => (Array.isArray(v) ? v.filter((x) => typeof x === "string") : null);

// mergeById(...lists) → the definitions ({id, …}) of the lists, each later one taking the place of an earlier one of its
// id, in that one's place, and one of a new id after them all; an entry with no string id is left out
export function mergeById(...lists) {
  const out = [];
  for (const defs of lists) {
    for (const def of Array.isArray(defs) ? defs : []) {
      if (typeof def?.id !== "string") continue;
      const at = out.findIndex((d) => d.id === def.id);
      if (at >= 0) out[at] = def;
      else out.push(def);
    }
  }
  return out;
}

// mergeStyles(...styles) → the style of them all, each later one winning: its shapes, nodes and turns per kind or
// asset, its cameras and layers per id (mergeById), its tilts whole
export function mergeStyles(...styles) {
  const out = { shapes: {}, nodes: {}, turns: {}, tilts: [], cameras: [], layers: [] };
  for (const style of styles.map(record)) {
    Object.assign(out.shapes, record(style.shapes));
    Object.assign(out.nodes, record(style.nodes));
    Object.assign(out.turns, record(style.turns));
    out.tilts = list(style.tilts) ?? out.tilts;
    out.cameras = mergeById(out.cameras, style.cameras);
    out.layers = mergeById(out.layers, style.layers);
  }
  return out;
}

// the style of draw list `dl`: the one content.js gave it, else none
export const styleOf = (dl) => dl?.style ?? EMPTY_STYLE;

// the turn of a prop's shape about up, in radians, by its kind (turns)
export const turnOf = (dl, kind) => ((styleOf(dl).turns?.[kind] ?? 0) * Math.PI) / 180;

// whether a prop of `kind` leans by its tilt (tilts)
export const tiltsOf = (dl, kind) => (styleOf(dl).tilts ?? []).includes(kind);

// a prop's turn as THREE's Euler: its collider's rotation (quat) wins; else its yaw, and its tilt about its own z when
// its kind leans (pick.js and three-scene.js share it)
export function propRotation(THREE, dl, p) {
  if (p.quat) return new THREE.Quaternion(...p.quat);
  const euler = tiltsOf(dl, p.kind) ? new THREE.Euler(0, p.yaw, p.tilt ?? 0, "YZX") : new THREE.Euler(0, p.yaw ?? 0, 0);
  return new THREE.Quaternion().setFromEuler(euler);
}

// a shape's colour as a number, grey for none or one that is no #rrggbb
const GREY = 0x9a9a9a;
export const colourOf = (colour) => (/^#[0-9a-f]{6}$/i.test(colour ?? "") ? parseInt(colour.slice(1), 16) : GREY);

// shapeGeometry(THREE, spec) → the geometry of a style's shape standing on its origin, or null for a spec that is no
// box or cylinder of 3 numbers
export function shapeGeometry(THREE, spec) {
  const three = (v) => Array.isArray(v) && v.length === 3 && v.every((n) => typeof n === "number" && n >= 0);
  if (three(spec?.box)) {
    const [x, y, z] = spec.box;
    return new THREE.BoxGeometry(x, y, z).translate(0, y / 2, 0);
  }
  if (three(spec?.cylinder)) {
    const [top, bottom, height] = spec.cylinder;
    const geometry = new THREE.CylinderGeometry(top, bottom, height, spec.segments || 32);
    if (spec.axis === "x") return geometry.rotateZ(Math.PI / 2).translate(0, Math.max(top, bottom), 0);
    if (spec.axis === "z") return geometry.rotateX(Math.PI / 2).translate(0, Math.max(top, bottom), 0);
    return geometry.translate(0, height / 2, 0);
  }
  return null;
}
