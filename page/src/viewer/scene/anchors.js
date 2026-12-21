// A scene note's anchor (ui-spec.md section 20): where on the scene a note is, in world metres, with the prop nearest it
// and, on a scene with a path, its place relative to the path (drawlist.js pathPlace), the camera it was made from, the draw list and mode it was made on, and the
// page's version for a note made in a compare panel. internal/scene anchor.go checks it and puts it into words, so its
// keys are that file's and no other. Pure: no three, no DOM.
//
// Each maker takes the draw list and `ctx`, the note's {camera, view, page}: the camera as the panel draws it
// (panel.getCamera(); an orthographic one with its height) and `name` while a named camera is on, the view {role, mode,
// size} (the draw list's role, Map or 3D, and the panel's CSS size), and page {asset, version} or null.
import { noteCamera, shownAs } from "../media.js";
import { heightAt, nearestProp, pathAt, pathPlace, pointAt } from "./drawlist.js";

// a number kept to a centimetre, or a tenth of a degree
const cm = (v) => Math.round(v * 100) / 100 + 0;
const tenth = (v) => Math.round(v * 10) / 10 + 0;

// noteContext({camera, view, page, state}) → ctx: a note's camera, view and page as the host gives them (content.js
// pinAnchor's ctx: the panel's camera, its host and the view state)
export function noteContext({ camera, view: h, page, state }) {
  const mode = state.mode === "3d" ? "3d" : "map";
  return {
    camera: { ...noteCamera(camera), ...(state.preset && { name: state.preset }) },
    view: { role: h.role, mode, size: [h.box.clientWidth, h.box.clientHeight] },
    page,
  };
}

// noteMode(anchor) → "map" or "3d": the mode a note was made in (view.mode), else its camera's (Map for an orthographic
// one), as the server's scene-shot takes it; imported notes come in with no view
export function noteMode({ view, camera }) {
  return view?.mode ?? (camera?.projection === "orthographic" ? "map" : "3d");
}

// what every note's anchor keeps of ctx
const made = ({ camera, view, page }) => ({ camera, view, ...(page && { page }) });

// the point's path place as the anchor keeps it: {path} on a scene with a path, else nothing
const placeOf = (dl, [x, y, z]) => {
  const place = pathPlace(dl, x, y, z);
  return place ? { path: place } : {};
};

// pointAnchor(dl, hit, ctx) → a pin's anchor: the hit's point, normal and target (ground, path, water or a prop), its
// path place on a scene with a path, and the prop nearest it (not the one it is on)
export function pointAnchor(dl, { point, normal, target }, ctx) {
  const near = nearestProp(dl, point[0], point[2], target?.id);
  return { kind: "scene", shape: "point", point, ...(normal && { normal }), target, ...placeOf(dl, point), ...(near && { near }), ...made(ctx) };
}

// spanAnchor(dl, a, b, side, ctx) → a span's anchor: the path from the lower of the distances a and b along it to the
// higher, on its `side` ("left", "right" or "both")
export function spanAnchor(dl, a, b, side, ctx) {
  return { kind: "scene", shape: "span", span: { from: Math.min(a, b), to: Math.max(a, b), side }, ...made(ctx) };
}

// areaAnchor(dl, corners, ctx) → an area's anchor: its corners [x, z] on the ground, in their order
export function areaAnchor(dl, corners, ctx) {
  return { kind: "scene", shape: "area", area: corners.map(([x, z]) => [x, z]), ...made(ctx) };
}

// adjustAnchor(dl, prop, {along, toward, turn}, ctx) → an Adjust's anchor of a draw list's prop: its place, its path
// place on a scene with a path, and its move (adjustMove) and its turn in degrees
export function adjustAnchor(dl, prop, change, ctx) {
  const anchor = { kind: "scene", shape: "adjust", point: prop.position, target: { kind: prop.kind, id: prop.id }, ...placeOf(dl, prop.position), adjust: { id: prop.id }, ...made(ctx) };
  return withAdjust(anchor, change);
}

// screenshotAnchor(ctx) → a Screenshot's anchor, ctx with its screenshot {image: [w, h], panels: [{label, asset,
// version, role}]}: its pins are in the comment's data
export function screenshotAnchor(ctx) {
  return { kind: "scene", shape: "screenshot", ...made(ctx), screenshot: ctx.screenshot };
}

// ---- An Adjust's change, as its fields and its gizmo give it

// An Adjust's move (internal/scene Adjust): on an anchor with a path place, in the path's frame at the prop (x across
// the path to its left, y up, z along it toward its end), so that it keeps its meaning when the path moves; its change
// is {along, toward, turn}, metres along the path and toward it, and degrees. On a scene without a path, in the scene's
// axes; its change is {along, toward, turn} too, `along` metres toward +z and `toward` metres toward +x.

// the change an Adjust's anchor holds: {along, toward, turn}
export function adjustOf({ path, adjust }) {
  const [across = 0, , ahead = 0] = adjust.move ?? [];
  if (!path) return { along: ahead, toward: across, turn: adjust.yaw ?? 0 };
  return { along: ahead, toward: path.side === "left" ? -across : across, turn: adjust.yaw ?? 0 };
}

// the Adjust's anchor with another change {along, toward, turn}
export function withAdjust(anchor, { along: ahead = 0, toward = 0, turn = 0 }) {
  const across = !anchor.path || anchor.path.side !== "left" ? toward : -toward;
  return { ...anchor, adjust: { id: anchor.adjust.id, move: [cm(across), 0, cm(ahead)], yaw: tenth(turn) } };
}

// the way the path runs at an anchor's path place, {dx, dz}; +z without a path place (the scene's own axes)
const frameOf = (dl, path) => (path && dl.path ? pathAt(dl, path.along) : { dx: 0, dz: 1 });

// worldMove(dl, anchor) → an Adjust's move in the scene's axes, [dx, dy, dz] metres (the left of the way (dx, dz) the
// path runs is (dz, -dx))
export function worldMove(dl, { path, adjust }) {
  const { dx, dz } = frameOf(dl, path);
  const [across = 0, up = 0, ahead = 0] = adjust.move ?? [];
  return [dz * across + dx * ahead, up, -dx * across + dz * ahead];
}

// moveChange(dl, anchor, [wx, wz], turn) → the change {along, toward, turn} of an Adjust whose prop moved [wx, wz]
// metres on the ground in the scene's axes, and turned `turn` degrees
export function moveChange(dl, { path }, [wx, wz], turn) {
  const { dx, dz } = frameOf(dl, path);
  const across = wx * dz - wz * dx;
  if (!path) return { along: wz, toward: wx, turn };
  return { along: wx * dx + wz * dz, toward: path.side === "left" ? -across : across, turn };
}

// ---- Where a note shows

// spotOf(dl, anchor) → the point a note's pin shows at: a pin's or an Adjust's point, a span's middle on its path edge
// (the centre line for both sides), an area's middle on the ground; null for a Screenshot, whose pins are its data's,
// for a span or an area while the panel has no draw list (dl null), and for a span on a scene without a path
export function spotOf(dl, a) {
  if (a.point) return a.point;
  if (!dl) return null;
  if (a.span) {
    if (!dl.path) return null;
    const middle = (a.span.from + a.span.to) / 2;
    return a.span.side === "both" ? pathAt(dl, middle).point : pointAt(dl, middle, a.span.side, 0);
  }
  if (a.area) {
    const [x, z] = [0, 1].map((k) => a.area.reduce((sum, c) => sum + c[k], 0) / a.area.length);
    return [x, heightAt(dl, x, z), z];
  }
  return null;
}

// scenePinPoint(t, source, {sources, onScreen, mark, draft, view}) → where a scene note's pin shows on the panel of
// `source` (viewer/content.js pinPoint), or null: on the panels of the version and draw list it was made on, and
// carried by its placement onto the version on screen's while none shows that (media.js shownAs), at the place its
// placement moved it to; a pin at its point, a span at its middle on the path edge, an area at its middle (spotOf, on
// the panel's draw list, view.drawList); a Screenshot's pins (`mark`) at their hits on its panels'. An outdated note
// never shows on the canvas, only in Conversation (ui-spec.md section 20). A draft shows at its own spot.
export function scenePinPoint(t, source, { sources, onScreen, mark, draft, view }) {
  const dl = view?.drawList ?? null;
  if (draft) return spotOf(dl, t.anchor);
  if (t.placement === "outdated") return null;
  const role = t.anchor.view?.role || t.fileRole;
  if (mark) {
    const { asset = t.asset, version = t.version, role: made = role } = t.anchor.screenshot?.panels[mark.panel] ?? {};
    return mark.pin && shownAs(t, source, { sources, onScreen }, { asset, version, role: made }) ? mark.pin.point : null;
  }
  const as = shownAs(t, source, { sources, onScreen }, { asset: t.asset, version: t.version, role });
  if (!as) return null;
  return spotOf(dl, as === "carried" && t.placement === "moved" && t.placedAnchor ? t.placedAnchor : t.anchor);
}

// how far from a pin's spot on the ground, in metres, a hit of the ground or the path is that spot's own ground: the
// drawn terrain's triangles (pick.js) may stand a few centimetres over the bilinear height a span's, an area's or a
// moved pin's spot has (drawlist.js heightAt), so a grazing look meets them up to this far off
const OWN_GROUND = 1;

// hidesNote(there, pin, nearer) → whether the scene's hit at a pin's place on the screen (pick.js hitScene) hides the
// pin (Pins.jsx; content.js hides), `nearer` whether the hit is more than a centimetre nearer than its point: what is
// nearer hides it, but never its own prop (pin.node, which stands over an Adjust's point), nor the ground or path
// under its own spot
export function hidesNote(there, pin, nearer) {
  if (!nearer) return false;
  if (pin.node && there.target?.id === pin.node) return false;
  const ground = there.target?.kind === "ground" || there.target?.kind === "path";
  return !(ground && Math.hypot(there.point[0] - pin.point[0], there.point[2] - pin.point[2]) < OWN_GROUND);
}

// ---- A note's spot in words (the composer's title, content.js describe)

const one = (v) => (Math.round(v * 10) / 10 + 0).toFixed(1);
const sideWords = (side) => (side === "both" ? "both sides" : side);

// "at 54.2 m along the path · left", "along the path 20.0–60.0 m · left", "on an area of 4 corners", "on p1 (bench)",
// "on ground near p1 (bench)", "at (12.0, 0.0, -3.5)"
export function spotWords(a) {
  if (a.shape === "span") return `along the path ${one(a.span.from)}–${one(a.span.to)} m · ${sideWords(a.span.side)}`;
  if (a.shape === "area") return `on an area of ${a.area.length} corners`;
  if (a.shape === "adjust") return `on ${a.adjust.id} (${a.target?.kind ?? "prop"})`;
  if (a.shape === "screenshot" || !a.point) return "on the scene";
  if (a.path) return `at ${one(a.path.along)} m along the path · ${a.path.side}`;
  if (a.target?.id) return `on ${a.target.id} (${a.target.kind})`;
  if (a.near) return `on ${a.target?.kind ?? "the scene"} near ${a.near.id} (${a.near.kind})`;
  return `at (${a.point.map(one).join(", ")})`;
}

// an area's size on the ground in words, its first line in the composer: "100 m²"
export function areaWords({ area }) {
  let twice = 0;
  area.forEach(([x, z], i) => {
    const [nx, nz] = area[(i + 1) % area.length];
    twice += x * nz - nx * z;
  });
  return `${Math.round(Math.abs(twice) / 2)} m²`;
}
