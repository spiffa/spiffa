// A scene's draw list (the `scene:<key>` file of a scene version, ui-spec.md section 19) as the page reads it: where a
// point is relative to its path, where it has one, the ground's height, the prop nearest a spot, and a version's draw
// lists. The path rules are internal/scene's (drawlist.go, path.go), checked against the same cases
// (internal/scene/testdata/pathplace.json, tests/pathplace.test.mjs), so a spot reads the same on the page and on the
// server. Pure: no three, no DOM.
//
// World coordinates are metres in the scene's frame, y up. A path runs from its first point to its last; on a path
// along +z its left is +x.

// the format a scene exporter writes. An exporter that names its own family of the format (another "<name>-scene/3")
// writes the same revision.
const FORMAT = "spiffa-scene/3";
const isFormat = (format) => format === FORMAT || /^[a-z0-9-]+-scene\/3$/.test(format);

// each point's distance along a polyline from its first, on the ground
function groundLength(points) {
  const distances = [0];
  for (let i = 1; i < points.length; i++) {
    const [a, b] = [points[i - 1], points[i]];
    distances.push(distances[i - 1] + Math.hypot(b[0] - a[0], b[2] - a[2]));
  }
  return distances;
}

// parseDrawList(json) → the draw list (the file's JSON, read), its path, if it has one, with its distances: when the
// file gives none, its length on the ground from its first point; `path` null for a scene without one. It throws, in
// the Go package's words, for a draw list the path and height rules cannot read.
export function parseDrawList(json) {
  if (!isFormat(json.format)) throw new Error(`format: want "${FORMAT}", have "${json.format ?? ""}"`);
  let path = null;
  if (json.path) {
    const points = json.path.points ?? [];
    if (points.length < 2) throw new Error(`path: want at least 2 points, have ${points.length}`);
    const distances = json.path.distances ?? groundLength(points);
    if (distances.length !== points.length) throw new Error(`path: distances: want ${points.length} values, have ${distances.length}`);
    for (let i = 1; i < distances.length; i++) if (distances[i] < distances[i - 1]) throw new Error(`path: distances: they fall at point ${i}`);
    const width = json.path.width ?? 0;
    if (!(width >= 0)) throw new Error(`path: width: want 0 or more, have ${width}`);
    path = { ...json.path, points, distances, width };
  }
  if (!(json.size > 0)) throw new Error(`size: want more than 0, have ${json.size}`);
  if (!(json.n >= 2)) throw new Error(`n: want at least 2, have ${json.n}`);
  const heights = json.heights ?? [];
  if (heights.length !== json.n * json.n) throw new Error(`heights: want ${json.n * json.n} values, have ${heights.length}`);
  return { ...json, path };
}

// heightAt(dl, x, z) → the ground's height at (x, z), bilinear on the grid; outside it, the height at its nearest edge
export function heightAt(dl, x, z) {
  const { n, size, heights } = dl;
  const cell = (v) => {
    const f = Math.min(Math.max((v / size + 0.5) * (n - 1), 0), n - 1);
    const i = Math.min(Math.trunc(f), n - 2);
    return [i, f - i];
  };
  const [ix, tx] = cell(x);
  const [iz, tz] = cell(z);
  const h = (i, k) => heights[i * n + k];
  return (1 - tx) * ((1 - tz) * h(ix, iz) + tz * h(ix, iz + 1)) + tx * ((1 - tz) * h(ix + 1, iz) + tz * h(ix + 1, iz + 1));
}

// pathPlace(dl, x, y, z) → where the point is relative to the path: {along, side, fromEdge, above}, or null for a
// scene without one. The nearest point of the centre line on the ground (the first segment wins a tie), its distance
// along the path, the side (on the centre line is right), the distance from the path's edge (below 0 on it), and the
// height above the centre line there.
export function pathPlace(dl, x, y, z) {
  if (!dl.path) return null;
  const { points, distances, width } = dl.path;
  let best = null;
  let bestD = Infinity;
  for (let i = 1; i < points.length; i++) {
    const [a, b] = [points[i - 1], points[i]];
    const dx = b[0] - a[0];
    const dz = b[2] - a[2];
    const l2 = dx * dx + dz * dz;
    const t = l2 > 0 ? Math.min(Math.max(((x - a[0]) * dx + (z - a[2]) * dz) / l2, 0), 1) : 0;
    const px = a[0] + t * dx;
    const pz = a[2] + t * dz;
    const d = Math.hypot(x - px, z - pz);
    if (d >= bestD) continue;
    bestD = d;
    best = {
      along: distances[i - 1] + t * (distances[i] - distances[i - 1]),
      side: (x - px) * dz - (z - pz) * dx > 0 ? "left" : "right",
      fromEdge: d - width / 2,
      above: y - (a[1] + t * (b[1] - a[1])),
    };
  }
  return best;
}

// pathAt(dl, along) → {point, dx, dz}: the centre line at that distance along the path, clamped to its ends, and the
// unit direction of its segment on the ground (a distance at a path point is on the segment that ends there, as
// pathPlace finds it). The draw list must have a path.
export function pathAt(dl, along) {
  const { points, distances } = dl.path;
  const last = points.length - 1;
  const s = Math.min(Math.max(along, distances[0]), distances[last]);
  let i = distances.findIndex((v) => v >= s);
  i = Math.min(Math.max(i, 1), last);
  const [a, b] = [points[i - 1], points[i]];
  const span = distances[i] - distances[i - 1];
  const t = span > 0 ? (s - distances[i - 1]) / span : 0;
  const point = [0, 1, 2].map((k) => a[k] + t * (b[k] - a[k]));
  const l = Math.hypot(b[0] - a[0], b[2] - a[2]);
  return { point, dx: l > 0 ? (b[0] - a[0]) / l : 0, dz: l > 0 ? (b[2] - a[2]) / l : 0 };
}

// fieldAt(dl, field) → the value at a field of the draw list, its keys and list indexes joined by dots
// ("marks.spots.0.position"), or undefined (a scene style's places and layers, cameras.js and overlays.js)
export function fieldAt(dl, field) {
  if (typeof field !== "string" || !field) return undefined;
  return field.split(".").reduce((v, key) => (v !== null && typeof v === "object" ? v[key] : undefined), dl);
}

// the path's length, its last distance; 0 for a scene without one
export const pathLength = (dl) => (dl.path ? dl.path.distances[dl.path.distances.length - 1] : 0);

// pointAt(dl, along, side, fromEdge) → [x, y, z]: the point on the ground at that distance along the path, on the side
// ("left", else right) and that far from its edge
export function pointAt(dl, along, side, fromEdge) {
  const { point, dx, dz } = pathAt(dl, along);
  const out = (dl.path.width / 2 + fromEdge) * (side === "left" ? 1 : -1);
  // the left of the direction (dx, dz) is (dz, -dx)
  const x = point[0] + dz * out;
  const z = point[2] - dx * out;
  return [x, heightAt(dl, x, z), z];
}

// how far from a spot, on the ground, the nearest prop a note names may be, in metres (internal/scene NearProp)
export const NEAR_PROP = 50;

// nearestProp(dl, x, z, skip) → {id, kind, distance} of the prop nearest (x, z) on the ground within NEAR_PROP, leaving
// out the prop of id `skip` (the one a note is on); null for none. The first in the draw list's order wins a tie.
export function nearestProp(dl, x, z, skip) {
  let best = null;
  let bestD = Infinity;
  for (const p of dl.props ?? []) {
    if (!p.id || p.id === skip || !Array.isArray(p.position)) continue;
    const d = Math.hypot(p.position[0] - x, p.position[2] - z);
    if (d <= NEAR_PROP && d < bestD) {
      bestD = d;
      best = { id: p.id, kind: p.kind, distance: Math.round(d * 100) / 100 };
    }
  }
  return best;
}

// ---- A version's draw lists (ui-spec.md section 19): its files of role `scene`, `scene:<key>`, or `variant:<name>`
// with a JSON MIME type, in the version's order

export const isDrawList = (f) => f.role === "scene" || f.role.startsWith("scene:") || (f.role.startsWith("variant:") && f.mime?.startsWith("application/json"));
export const drawListsOf = (version) => version.files.filter((f) => !f.purged && isDrawList(f));

// drawListOf(version, role) → the draw list a panel of that role shows: the one of the role, else (a role the version
// has no draw list of, as the address's default `model`) the version's first that Spiffa has bytes of, as its thumbnail
// (derive.Thumbnailed), else its first, missing; null for a version with none
export function drawListOf(version, role) {
  const lists = drawListsOf(version);
  return lists.find((f) => f.role === role) ?? lists.find((f) => !f.missing) ?? lists[0] ?? null;
}

// a draw list's name on the seed strip: "Seed 7" (scene:7), "Seed 7 · reversed" (scene:7-rev), "Variant B"
// (variant:b) or "Scene" (scene)
export function drawListLabel(role) {
  if (role === "scene") return "Scene";
  const variant = role.match(/^variant:(.+)$/);
  if (variant) return `Variant ${variant[1].charAt(0).toUpperCase()}${variant[1].slice(1)}`;
  const key = role.slice("scene:".length);
  const reversed = key.match(/^(.+)-rev$/);
  return reversed ? `Seed ${reversed[1]} · reversed` : `Seed ${key}`;
}
