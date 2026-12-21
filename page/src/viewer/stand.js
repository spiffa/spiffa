// Stands (ui-spec.md section 28): the version's model drawn as a stand of trees by the look's createStand
// (render-profiles.md), its LOD files as the farther levels. The address keeps it as `stand`, base64url JSON of
// {count, from, seed, sway}, as a note's view.stand keeps it: how many trees, where each level after the first starts
// (metres), the seed that places them and whether they sway. No React and no three.
import { fromBase64url, toBase64url } from "./base64url.js";

// the trees a stand may have, and its defaults; the levels after the first start at fromDefaults(levels) metres, each
// given as its role (key) or as {role, from}: at its registered `from`, else Mid (lod:mid) at 36 and Far (lod:far) at
// 70 whatever levels there are (a version with only a far file starts it at 70), any other level i after the first at
// 36 + 34 i, each at least 1 m past the one before
export const TREES = { min: 10, max: 400 };
const DEFAULTS = { count: 160, seed: 7, sway: true };
const NAMED_FROM = { "lod:mid": 36, "lod:far": 70 };
export function fromDefaults(levels) {
  const from = [];
  levels.forEach((level, i) => {
    const { role, from: own } = typeof level === "string" ? { role: level } : level;
    from.push(Math.max(own ?? NAMED_FROM[role] ?? 36 + 34 * i, i ? from[i - 1] + 1 : 0));
  });
  return from;
}
// what Spiffa gives every stand: the trees' heights in metres, and how far from the camera they cast shadows
const HEIGHT = [6.2, 9.2];
const SHADOW_REACH = 50;
// where turning a stand on puts the camera: at eye height, 34 m out, looking into the stand
export const STAND_CAMERA = { position: [0, 1.7, 34], target: [0, 3.2, -30], fov: 55 };

// a stand at the defaults over levels whose levels after the first are `levels` (fromDefaults), nearest first
export const firstStand = (levels) => standOf({ ...DEFAULTS, from: fromDefaults(levels) });

// a stand as the address and a note keep it, each field it lacks or cannot use at its default; null for a value that
// is none
export function standOf(v) {
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  const count = Number.isInteger(v.count) ? Math.min(TREES.max, Math.max(TREES.min, v.count)) : DEFAULTS.count;
  const from = Array.isArray(v.from) && v.from.every((m) => typeof m === "number" && m >= 0) ? v.from : [];
  const seed = Number.isInteger(v.seed) ? v.seed : DEFAULTS.seed;
  const sway = typeof v.sway === "boolean" ? v.sway : DEFAULTS.sway;
  return { count, from, seed, sway };
}
export const encodeStand = (stand) => toBase64url(JSON.stringify(stand));
export function decodeStand(s) {
  try {
    return standOf(JSON.parse(fromBase64url(s ?? "")));
  } catch {
    return null;
  }
}

// what the panel's setStand takes for `stand` over `levels` ([{role, url, files, paths?, from?}], nearest first): each
// level after the first from where the stand says, else its default
export const standSpec = (stand, levels) => ({
  levels,
  from: fromDefaults(levels.slice(1)).map((m, i) => stand.from[i] ?? m),
  count: stand.count,
  seed: stand.seed,
  height: HEIGHT,
  shadowReach: SHADOW_REACH,
  sway: stand.sway,
});

// the levels ([{role, …}]) nearest first: the model, then its LOD files by falling triangle count. `triangles(role)`
// answers a file's count, null when none will come (its stats failed) and undefined while they are being made; a request
// it makes that is refused (4xx) counts as null, one that does not get through (a dropped connection, a 5xx) as undefined,
// as StatsPanel.jsx reads them. One whose count is not known keeps its place after those whose counts are. Answers
// {levels, complete}: complete once no count is still to come, so an order that is not complete is asked again.
export async function orderLevels(levels, triangles) {
  const [model, lods] = [levels.filter((l) => l.role === "model"), levels.filter((l) => l.role !== "model")];
  const counts = await Promise.all(lods.map((l) => triangles(l.role).catch((e) => (e?.status >= 400 && e.status < 500 ? null : undefined))));
  const known = lods.map((l, i) => [l, counts[i]]).filter(([, n]) => typeof n === "number");
  const unknown = lods.filter((_, i) => typeof counts[i] !== "number");
  return {
    levels: [...model, ...known.toSorted((a, b) => b[1] - a[1]).map(([l]) => l), ...unknown],
    complete: !counts.includes(undefined),
  };
}

// a count as the line says it: 5,120 as it is, and from a thousand up in thousands (324k) or millions (1.2M)
const counted = (n) => n.toLocaleString("en-US");
function rounded(n) {
  if (n < 1000) return counted(n);
  return Math.round(n / 1000) < 1000 ? `${Math.round(n / 1000)}k` : `${(n / 1e6).toFixed(1)}M`;
}

// the line under the canvas from the look's StandInfo: "160 trees · in view 42 × 5,120 + 88 × 1,240 = 324k triangles ·
// shadow 96k"
export function standLine({ trees, levels, viewTriangles, shadowTriangles }) {
  const inView = levels.map((l) => `${counted(l.view)} × ${counted(l.triangles)}`).join(" + ");
  return `${counted(trees)} trees · in view ${inView} = ${rounded(viewTriangles)} triangles · shadow ${rounded(shadowTriangles)}`;
}
