// Adjust's gizmo (ui-spec.md section 18, "Adjust"): a part's own axes, its handles, axes and rings drawn
// as SVG over a panel from the panel's camera (never in its scene, and never three's TransformControls, so it draws
// over every profile), and what a drag on them or a step does to the part's change; and createGizmo, the same handles
// on an object of Spiffa's own content along the world's axes. Every point and direction is in the
// model's own glTF space (math.js), which is the panel's world: the viewer places its model where its glTF scene is.
// Screen spots are a panel's CSS pixels from its top left, y down, as panel.project() gives them.
import { Quaternion, Vector3 } from "three/webgpu";
import { arrowPath } from "../../notes/compose.js";
import { dot, minus, pcaAxes } from "./math.js";

// a part's three axes, by name: its main axis, which Twist turns about; its side axis, the one of the other two nearer
// the body's side to side (glTF x), which Swing turns about, forward and back; and its forward axis, the third, which
// Out–in turns about
export const AXES = ["side", "main", "forward"];
// the body's axes: up, the character's left and its front
const BODY = { main: [0, 1, 0], side: [1, 0, 0], forward: [0, 0, 1] };
// how long a handle is on the screen, in CSS pixels, and a Turn ring's radius as a share of it
const HANDLE = 80;
const RING = 0.85;
// the points a ring is drawn through, and half a Size handle's square, in CSS pixels
const RING_POINTS = 64;
const SQUARE = 4;

const scaled = (a, k) => a.map((v) => v * k);
const plus = (a, b) => a.map((v, i) => v + b[i]);
// a direction flipped, when need be, so that its largest component is positive
const upright = (v) => (v[[0, 1, 2].reduce((m, i) => (Math.abs(v[i]) > Math.abs(v[m]) ? i : m), 0)] < 0 ? scaled(v, -1) : v);
// a number of pixels for an SVG path, to a tenth
const px = (v) => Math.round(v * 10) / 10;

// partAxes(points, pivot, kind) → {main, side, forward}: a part's own axes (unit vectors), from its points ([x, y, z],
// in the model's space at rest) and its pivot, as its parts file's `axes` says: `pca`, the principal axes of its
// points (math.js pcaAxes), its longest the main axis, pointing from the pivot toward the points' middle (down a hand
// hanging from its wrist, toward a shoe's toe); `body`, or a part without axes of its own, the body's (up, left, front).
// The side and forward axes point the way of their largest component.
export function partAxes(points, pivot, kind) {
  const found = kind === "pca" ? pcaAxes(points) : null;
  if (!found) return BODY;
  const [first, a, b] = found;
  const middle = scaled(
    points.reduce((sum, p) => plus(sum, p), [0, 0, 0]),
    1 / points.length,
  );
  const main = dot(first, minus(middle, pivot)) < 0 ? scaled(first, -1) : first;
  const [side, forward] = Math.abs(a[0]) >= Math.abs(b[0]) ? [a, b] : [b, a];
  return { main, side: upright(side), forward: upright(forward) };
}

// a part's axes turned by its turn q ([x, y, z, w]): the axes its handles and steps move and turn it along
export function turnedAxes(axes, q) {
  const turn = new Quaternion(...q);
  return Object.fromEntries(AXES.map((name) => [name, new Vector3(...axes[name]).applyQuaternion(turn).toArray()]));
}

// q turned on by `degrees` about `axis` (a unit direction in the model's space): the turn of a part turned so far,
// then about that axis through its pivot
export function turnAbout(q, axis, degrees) {
  const step = new Quaternion().setFromAxisAngle(new Vector3(...axis), (degrees * Math.PI) / 180);
  return step.multiply(new Quaternion(...q)).normalize().toArray();
}

// how long a handle is in metres at `point`, so that it is HANDLE pixels long on a panel `height` CSS pixels high seen
// through `camera` ({position, target, fov, projection}, panel.getCamera()): an orthographic view is as high at any
// distance as at its target
export function handleLength({ position, target, fov, projection }, point, height) {
  const way = minus(target, position);
  const distance = Math.hypot(...way);
  const depth = projection === "orthographic" ? distance : dot(minus(point, position), way) / distance;
  return (HANDLE * 2 * depth * Math.tan((fov * Math.PI) / 360)) / height;
}

// gizmoPaths(mode, {centre, axes, length, names}, project) → {centre, handles: [{axis, d, tip}]}: the gizmo of a part
// whose pivot is at `centre` now, along its turned axes (those `names` names, in its order: a part's AXES unless
// given), `length` metres long (handleLength), through the panel's project(points): the pivot's spot, and for each
// axis an SVG path and its tip's spot. Move ('move') is an arrow along each axis, Turn ('turn') a ring about it, Size
// ('size') a line along it with a square at its end; null while the pivot is out of the view.
export function gizmoPaths(mode, { centre, axes, length, names = AXES }, project) {
  const tips = names.map((name) => plus(centre, scaled(axes[name], length)));
  const [middle, ...ends] = project([centre, ...tips]);
  if (!middle.visible) return null;
  const spot = { x: middle.x, y: middle.y };
  const handles = names.map((axis, i) => {
    const tip = { x: ends[i].x, y: ends[i].y };
    let d;
    if (mode === "move") d = arrowPath([[px(spot.x), px(spot.y)], [px(tip.x), px(tip.y)]]);
    else if (mode === "size") {
      d = `M${px(spot.x)},${px(spot.y)}L${px(tip.x)},${px(tip.y)}M${px(tip.x - SQUARE)},${px(tip.y - SQUARE)}h${2 * SQUARE}v${2 * SQUARE}h${-2 * SQUARE}Z`;
    } else d = ring(centre, axes[axis], length * RING, project);
    return { axis, d, tip };
  });
  return { centre: spot, handles };
}

// a ring of `radius` metres about `axis` through `centre`, as an SVG path through its spots on the screen
function ring(centre, axis, radius, project) {
  const normal = new Vector3(...axis);
  const u = new Vector3().crossVectors(normal, Math.abs(normal.y) < 0.9 ? new Vector3(0, 1, 0) : new Vector3(1, 0, 0)).normalize();
  const v = new Vector3().crossVectors(normal, u);
  const points = Array.from({ length: RING_POINTS }, (_, i) => {
    const angle = (2 * Math.PI * i) / RING_POINTS;
    return plus(centre, plus(scaled(u.toArray(), radius * Math.cos(angle)), scaled(v.toArray(), radius * Math.sin(angle))));
  });
  return `${project(points)
    .map(({ x, y }, i) => `${i ? "L" : "M"}${px(x)},${px(y)}`)
    .join("")}Z`;
}

// how far a drag of `move` ([dx, dy] CSS pixels) along an arrow goes, in metres: its share of the arrow, from the
// pivot's spot `from` to the tip's `to`, `length` metres long; an axis that points at the camera, less than a pixel long
// on the screen, has no length to drag along
export function alongAxis(from, to, length, [dx, dy]) {
  const [sx, sy] = [to.x - from.x, to.y - from.y];
  const squared = sx * sx + sy * sy;
  return squared < 1 ? 0 : ((dx * sx + dy * sy) / squared) * length;
}

// how far a drag from `from` to `to` turned round the pivot's spot `centre`, in degrees about an axis that points
// toward the camera (`facing`) or away from it: counter-clockwise as the camera sees it is a positive turn about an
// axis toward it. The short way round, so a drag adds up its steps.
export function sweep(centre, from, to, facing) {
  const angle = (p) => Math.atan2(p.y - centre.y, p.x - centre.x);
  let degrees = ((angle(to) - angle(from)) * 180) / Math.PI;
  if (degrees > 180) degrees -= 360;
  if (degrees <= -180) degrees += 360;
  // the screen's y is down: counter-clockwise as seen is a falling angle
  return facing ? -degrees : degrees;
}

// how much a drag on a Size handle from `from` to `to` sizes the part: how much farther from the pivot's spot `centre`
// it went; 1 for a drag that began on the pivot
export function stretch(centre, from, to) {
  const start = Math.hypot(from.x - centre.x, from.y - centre.y);
  return start < 1 ? 1 : Math.hypot(to.x - centre.x, to.y - centre.y) / start;
}

// ---- A gizmo on an object of Spiffa's own content (a scene's prop)

const SVG = "http://www.w3.org/2000/svg";
// the world's axes by name, each in the colour Adjust gives a part's side, main and forward axes
const WORLD = { x: [1, 0, 0], y: [0, 1, 0], z: [0, 0, 1] };
const WORLD_TONES = { x: "stroke-danger", y: "stroke-success", z: "stroke-accent" };

// createGizmo(overlay, target, {translate, rotate, view, onChange}) → {setMode(mode), draw(), dispose()}: the handles of
// `target`, an Object3D of Spiffa's own content (never added to a profile's scene), drawn as SVG in `overlay` (an element
// over the panel, its CSS pixels the panel's) from the panel's camera (`view`, the panel: project() and getCamera()), as
// Adjust's are (gizmoPaths): in Move ('move', the first mode) an arrow along each of the world's axes `translate` names
// ('xyz', or 'xz' on the ground), in Turn ('turn') a ring about each `rotate` names ('xyz', or 'y' about up). A drag on
// one moves the target along that axis (its parent's axes are the world's), or turns it about it through its place,
// and onChange(target) hears of each step. draw() draws it again for the panel's camera now (after the camera moved).
export function createGizmo(overlay, target, { translate = "xyz", rotate = "xyz", view, onChange = () => {} }) {
  const svg = document.createElementNS(SVG, "svg");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", "pointer-events-none absolute inset-0 z-20 size-full overflow-visible");
  overlay.append(svg);
  let mode = "move";
  // what is drawn now: gizmoPaths' {centre, handles} with the axes, length, place and camera it was drawn with
  let shape = null;
  let drag = null;

  const spotOf = (e) => {
    const r = overlay.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };
  const path = (attributes) => {
    const p = document.createElementNS(SVG, "path");
    for (const [key, value] of Object.entries(attributes)) p.setAttribute(key, value);
    return p;
  };
  function down(e, axis) {
    if (e.button !== 0 || !shape) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    const from = spotOf(e);
    const facing = dot(shape.axes[axis], minus(shape.camera.position, shape.place)) > 0;
    drag = { axis, mode, from, last: from, shape, facing, turned: 0, position: target.position.clone(), quaternion: target.quaternion.clone() };
  }
  function move(e) {
    if (!drag) return;
    const now = spotOf(e);
    const direction = new Vector3(...drag.shape.axes[drag.axis]);
    if (drag.mode === "move") {
      const tip = drag.shape.handles.find((h) => h.axis === drag.axis).tip;
      const metres = alongAxis(drag.shape.centre, tip, drag.shape.length, [now.x - drag.from.x, now.y - drag.from.y]);
      target.position.copy(drag.position).addScaledVector(direction, metres);
    } else {
      drag.turned += sweep(drag.shape.centre, drag.last, now, drag.facing);
      drag.last = now;
      target.quaternion.copy(new Quaternion().setFromAxisAngle(direction, (drag.turned * Math.PI) / 180).multiply(drag.quaternion));
    }
    target.updateMatrixWorld();
    onChange(target);
    draw();
  }
  const up = () => (drag = null);
  // a handle: its path over a halo, and a wider stroke to take hold of, seen by the pointer only
  function handle({ axis, d }) {
    const g = document.createElementNS(SVG, "g");
    g.setAttribute("data-handle", axis);
    g.setAttribute("fill", "none");
    g.setAttribute("stroke-linecap", "round");
    g.setAttribute("stroke-linejoin", "round");
    const grab = path({ d, stroke: "transparent", "stroke-width": 16, class: "cursor-grab active:cursor-grabbing", style: "pointer-events: stroke; touch-action: none" });
    grab.addEventListener("pointerdown", (e) => down(e, axis));
    grab.addEventListener("pointermove", move);
    grab.addEventListener("pointerup", up);
    grab.addEventListener("pointercancel", up);
    g.append(path({ d, class: "stroke-background", "stroke-width": 5 }), path({ d, class: WORLD_TONES[axis], "stroke-width": 3 }), grab);
    return g;
  }
  function draw() {
    const camera = view.getCamera();
    const place = target.getWorldPosition(new Vector3()).toArray();
    const names = [...(mode === "move" ? translate : rotate)];
    const axes = Object.fromEntries(names.map((name) => [name, WORLD[name]]));
    const length = handleLength(camera, place, overlay.clientHeight || 1);
    const paths = gizmoPaths(mode === "move" ? "move" : "turn", { centre: place, axes, length, names }, (points) => view.project(points));
    shape = paths && { ...paths, axes, length, place, camera };
    // a drag keeps its handle under the pointer: only the paths change while it goes on
    if (drag && shape) {
      for (const g of svg.children) {
        const d = shape.handles.find((h) => h.axis === g.getAttribute("data-handle"))?.d;
        if (d) for (const p of g.children) p.setAttribute("d", d);
      }
      return;
    }
    svg.replaceChildren(...(shape ? shape.handles.map(handle) : []));
  }
  draw();
  return {
    setMode(next) {
      mode = next;
      drag = null;
      draw();
    },
    draw,
    dispose: () => svg.remove(),
  };
}
