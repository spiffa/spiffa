// A model's named views (ui-spec.md section 27, the Views Dropdown): the views round its bounds, sun left and below,
// and the body views at the rig's joints (xray.js skeletonOf), framed as the old capture views were. Pure: no three,
// no React. The model's front is +z and its left +x (render/draw.js); an azimuth is atan2(x, z) of the way from the
// target to the camera, as a note's camera words have it (internal/modelanchor/words.go), and an elevation
// its angle above the level.
import { FOV } from "../render/draw.js";
import { skeletonOf } from "./xray.js";

// the Dropdown's groups: each view's name and words, and why one the model cannot give is disabled
export const VIEW_GROUPS = [
  {
    title: "Around",
    items: [
      ["front", "Front"],
      ["three-quarter", "3/4"],
      ["side", "Side"],
      ["back", "Back"],
      ["top", "Top"],
      ["below", "Below"],
      ["sun-left", "Sun left", "This look has no sun"],
    ],
  },
  {
    title: "Body",
    items: [
      ["throat", "Throat"],
      ["armpit-left", "Left armpit"],
      ["armpit-right", "Right armpit"],
      ["hand-left", "Left hand"],
      ["hand-right", "Right hand"],
      ["feet", "Feet"],
    ],
  },
];

// the first view's margin round the bounds (draw.js firstView)
const MARGIN = 1.15;
// the views round the bounds: azimuth and elevation in degrees
const AROUND = {
  front: [0, 0],
  "three-quarter": [35, 10],
  side: [90, 0],
  back: [180, 0],
  top: [0, 89],
  below: [0, -60],
};
// sun left: this far round from the sun, so its light comes from the screen's left, and this high
const SUN_LEFT = [90, 10];
// a body view: where it looks from (azimuth, elevation), the box it frames (metres), and the joint it looks at, by
// name (`side` as xray.js sideOf), or else the figure's proportion of the bounds' height (`up`) and of their width
// across (`across`, towards +x), named in the note; `some`: any of its joints will do (the feet)
const BODY = {
  throat: { from: [0, 13], box: 0.3, joints: [[/neck/i], [/head/i]], up: 0.85, across: 0, bone: "neck" },
  "armpit-left": { from: [24, -37], box: 0.35, joints: [[/upper.?arm|shoulder/i, "L"]], up: 0.75, across: 0, bone: "left upper-arm" },
  "armpit-right": { from: [-24, -37], box: 0.35, joints: [[/upper.?arm|shoulder/i, "R"]], up: 0.75, across: 0, bone: "right upper-arm" },
  "hand-left": { from: [90, 0], box: 0.3, joints: [[/hand|wrist/i, "L"]], up: 0.5, across: 0.25, bone: "left hand" },
  "hand-right": { from: [-90, 0], box: 0.3, joints: [[/hand|wrist/i, "R"]], up: 0.5, across: -0.25, bone: "right hand" },
  feet: { from: [0, 0], box: 0.6, joints: [[/foot|ankle/i, "L"], [/foot|ankle/i, "R"]], some: true, up: 0.04, across: 0, bone: "foot" },
};
const BELOW_NOTE = "Turns the ground off";
const proportions = (bone) => `No ${bone} bone found: shown from the figure's proportions`;

const radians = (degrees) => (degrees * Math.PI) / 180;
// the unit way from the target to a camera at this azimuth and elevation (degrees)
function wayOf(azimuth, elevation) {
  const [a, e] = [radians(azimuth), radians(elevation)];
  return [Math.sin(a) * Math.cos(e), Math.sin(e), Math.cos(a) * Math.cos(e)];
}
// the half angle a view of width / height = aspect fits things in: its height's, or its width's when narrower
function halfAngle(aspect) {
  const vertical = radians(FOV) / 2;
  return Math.min(vertical, Math.atan(Math.tan(vertical) * aspect));
}
const cameraAt = (target, [azimuth, elevation], distance) => ({
  position: target.map((t, i) => t + wayOf(azimuth, elevation)[i] * distance),
  target,
  fov: FOV,
});

// the first joint whose name matches `pattern` (and on `side`, when given), or null
function jointOf(skeleton, [pattern, side]) {
  return skeleton?.joints.find((j) => pattern.test(j.name) && (!side || j.side === side)) ?? null;
}
const midpoint = (points) => points[0].map((_, i) => points.reduce((sum, p) => sum + p[i], 0) / points.length);

// namedViews(bounds, skeleton, sun, settings, aspect = 1) → {name: {camera, note?, ps?} | null}: each named view of a
// model with bounds {min, max} in a view of width / height = aspect. The views round the bounds look at their centre
// and fit them as the first view does; sun-left needs `sun` (the way to the sun, [x, y, z]; null: none); below turns
// a look's ground off (`ps`, the settings it changes) where `settings` (the look's, as it draws now) have one on. A
// body view looks at its joints of `skeleton` (xray.js skeletonOf; null: none), else at the figure's proportions of
// the bounds with its note, and frames its box at the target.
export function namedViews(bounds, skeleton, sun, settings, aspect = 1) {
  const { min, max } = bounds;
  const centre = min.map((v, i) => (v + max[i]) / 2);
  const half = halfAngle(aspect);
  const radius = Math.hypot(...max.map((v, i) => v - min[i])) / 2 || 1;
  const around = (radius / Math.sin(half)) * MARGIN;
  const views = Object.fromEntries(Object.entries(AROUND).map(([name, from]) => [name, { camera: cameraAt(centre, from, around) }]));
  if (settings?.ground === true) Object.assign(views.below, { ps: { ground: false }, note: BELOW_NOTE });
  views["sun-left"] = sun ? { camera: cameraAt(centre, [Math.atan2(sun[0], sun[2]) / radians(1) + SUN_LEFT[0], SUN_LEFT[1]], around) } : null;
  const [height, width] = [max[1] - min[1], max[0] - min[0]];
  for (const [name, body] of Object.entries(BODY)) {
    const found = body.joints.map((j) => jointOf(skeleton, j)).filter(Boolean);
    // the feet look at the foot joints found, any other body view needs all of its joints
    const enough = body.some ? found.length > 0 : found.length === body.joints.length;
    const target = enough ? midpoint(found.map((j) => j.world)) : [centre[0] + body.across * width, min[1] + body.up * height, centre[2]];
    views[name] = { camera: cameraAt(target, body.from, body.box / 2 / Math.tan(half)), ...(!enough && { note: proportions(body.bone) }) };
  }
  return views;
}

// whether the rig's camera `now` ({position, target, fov, projection, height}, camera.js get()) is at the named
// `camera`: the target within 1 mm, and the place and field of view where it is perspective, or the height where it
// is orthographic. A named camera with no projection is the rig's (a model's views, in Ortho too); one that names
// orthographic is a map's, whose place the rig sets back from the target to show its height.
const MM = 0.001;
const apart = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);
export function atView(camera, now) {
  if (!camera || !now) return false;
  const projection = now.projection ?? "perspective";
  if ((camera.projection ?? projection) !== projection || apart(camera.target, now.target) > MM) return false;
  if (camera.projection === "orthographic") return Math.abs(camera.height - now.height) <= MM;
  return apart(camera.position, now.position) <= MM && Math.abs(camera.fov - now.fov) <= 0.01;
}

// namedCameras(content, h) → the named views (content.js cameras) of the panel of view h (Panels.jsx: its panel, its
// box, and the info its content's load gave) as it draws now: with its model's rig, the sun Spiffa finds in its stage,
// its settings and its shape; null while it shows nothing, or for a content with no named views
export function namedCameras(content, h) {
  if (!content.cameras || !h?.panel || h.stopped || !h.info) return null;
  const drawn = h.panel.diagnostics();
  const { clientWidth: width, clientHeight: height } = h.box;
  return content.cameras(h.info, {
    skeleton: skeletonOf(h.panel.objects().roots[0]),
    sun: drawn.sun?.direction ?? null,
    settings: drawn.values,
    aspect: width && height ? width / height : 1,
  });
}
