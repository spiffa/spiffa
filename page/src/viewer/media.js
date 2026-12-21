// A pin's note in the 3D viewer (ui-spec.md section 18, "Pins" and "New pin"): media coordinates, the
// note's view, the anchor a hit makes (a model anchor) and its words. No three in it.
//
// Media coordinates are the canvas's, normalised: [0, 0] its top left, [1, 1] its bottom right. A pin note's marks are
// stored in them, valid only at the note's camera and the canvas's size then (the anchor's view.size), so they draw
// only while the camera is at the note's view.

// [sx, sy] in CSS pixels of a canvas of size {width, height} in media coordinates, and back
export const toMedia = ([sx, sy], { width, height }) => [sx / width, sy / height];
export const toScreen = ([mx, my], { width, height }) => [mx * width, my * height];

// how far a camera may be from a note's and still be at its view: 1 mm for its place, its target and an orthographic
// one's height, 0.01° for its field of view (a camera the address rounds to 3 decimals stays within it)
const MM = 0.001;
const DEGREES = 0.01;
// the slack of a sum of floats on top of each bound
const EPSILON = 1e-9;
const apart = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);

// atNoteView(anchor, camera): whether `camera` ({position, target, fov, projection, height}, the viewer's) is at the
// view of the note whose anchor is `anchor`: the same projection, the place and the target each within 1 mm, and the
// field of view within 0.01° (an orthographic camera: its height within 1 mm)
export function atNoteView(anchor, camera) {
  const at = anchor?.camera;
  if (!at || !camera || (at.projection ?? "perspective") !== (camera.projection ?? "perspective")) return false;
  if (apart(at.position, camera.position) > MM + EPSILON || apart(at.target, camera.target) > MM + EPSILON) return false;
  return at.projection === "orthographic" ? Math.abs(at.height - camera.height) <= MM + EPSILON : Math.abs(at.fov - camera.fov) <= DEGREES + EPSILON;
}

// the camera a note keeps, from a panel's ({position, target, fov, projection}, panel.getCamera()): an orthographic
// one with its height, the view's height at the target, as the panel's orthographic camera shows it (draw.js aim)
export function noteCamera({ position, target, fov, projection }) {
  const camera = { position, target, fov, projection };
  if (projection === "orthographic") camera.height = 2 * apart(position, target) * Math.tan((fov * Math.PI) / 360);
  return camera;
}

// groundPicture(camera, size) → the media of a picture taken from a Map camera (a note's, as its anchor keeps it:
// orthographic, with its height, looking down with +z up the picture; viewer/camera.js) drawn at `size` ({width,
// height}, the canvas's then, the anchor's view.size): marks kept on the ground (world-xz, metres; content.js media)
// where the picture shows them, at the camera's target's height
export function groundPicture({ position, target, height }, { width, height: tall }) {
  const sub = (a, b) => a.map((v, i) => v - b[i]);
  const dot = (a, b) => a.reduce((sum, v, i) => sum + v * b[i], 0);
  const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
  const unit = (a) => a.map((v) => v / Math.hypot(...a));
  const forward = unit(sub(target, position));
  const right = unit(cross(forward, [0, 0, 1]));
  const up = cross(right, forward);
  const scale = tall / height;
  return {
    space: "world-xz",
    toScreen([x, z]) {
      const v = sub([x, target[1], z], target);
      return [width / 2 + dot(v, right) * scale, tall / 2 - dot(v, up) * scale];
    },
  };
}

// hitPin(hit, file) → the pin of a hit where panel.hit() met the surface, as a pin note's anchor and a Screenshot's pins
// keep it: `file` the file hit ('original', or 'view' for the light copy). A mesh with no name is "" (the anchor takes
// no null).
export function hitPin({ point, normal, node, mesh, triangle, barycentric }, file) {
  return { point, normal, node, mesh: mesh ?? "", triangle, barycentric, file };
}

// ---- The panels a note's pins show on (ui-spec.md section 18, "Pins")

// the placements (Thread.placement, on the version on screen) that carry a note there: its spot is there, moved, or
// changed since
const CARRIED = ["current", "moved", "outdated"];
// pinShows(pin, panel, levels) → whether a panel at an LOD level shows a pin made at `pin.level` (ui-spec.md section
// 18, "Pins"), `levels` the levels of the panel's version (api.Levels levels): a pin with no level, or whose level the
// version no longer has, shows on each level; any other on a panel that shows its level, `panel.level` the one it
// draws, or with `panel.placing` any it places (Auto, As in the game), whichever is drawn now. A panel whose level is
// not known yet shows it.
export function pinShows(pin, panel, levels) {
  if (!pin.level || !levels?.some((l) => l.key === pin.level)) return true;
  const shown = panel.placing ?? (panel.level ? [panel.level] : null);
  return !shown || shown.includes(pin.level);
}

// whether a panel (its source, {asset, version, role, roles?, level?, placing?, levels?}) shows the file a note names
// ({asset, version, role, level?}): the panel's file, or with `roles`, any of the files it shows (As in the game: every
// file its look's pickLod chooses from, whichever it draws now), at the note's level (pinShows; `levels` its version's)
const showsFile = (panel, at) =>
  panel.asset === at.asset && panel.version === at.version && (panel.roles ?? [panel.role]).includes(at.role) && pinShows(at, panel, panel.levels);

// shownAs(t, source, {sources, onScreen}, at) → how a note `t` (Thread.jsx threadOf) made on the file `at` ({asset,
// version, role}) shows on the panel of `source` ({asset, version, role, roles?}: roles the files it shows, Panels.jsx's
// host's, else its role's) among the panels' `sources`: "made" on a panel of that version and file, "carried" on the
// version on screen's (`onScreen`, {asset, version}) panels of the same file while no panel shows the one it was made
// on (its placement there, current, moved or outdated, carries it), else null: never on a panel of another version,
// file or asset
export function shownAs(t, source, { sources, onScreen }, at) {
  if (showsFile(source, at)) return "made";
  const carried = CARRIED.includes(t.placement) && source.asset === onScreen.asset && source.version === onScreen.version;
  return carried && showsFile(source, { ...at, version: source.version }) && !sources.some((s) => showsFile(s, at)) ? "carried" : null;
}

// notePoint(t, source, {sources, onScreen, mark}) → the point of a model note `t`'s pin (Thread.jsx threadOf) on the
// panel of `source` ({asset, version, role, roles?}: roles the files it shows, Panels.jsx's host's, else its role's)
// among the panels' `sources`, or null where it does not show there: a pin note's pin, or with `mark` (one of a
// Screenshot thread's pins, {n, panel, pin} of its first comment's data) that pin on the model. Each pin shows on the
// panels of the version, file and level it was made on (a pin note's version and its view's role and level, a
// Screenshot pin's panel's; pinShows), so each candidate panel shows only the notes made on its file, and a panel in As
// in the game the notes made on any file the game may draw there; while no panel shows that version and file, it is
// carried onto the version on screen's panels of the same file (shownAs).
export function notePoint(t, source, { sources, onScreen, mark }) {
  const role = t.anchor.view?.role || t.fileRole || "model";
  const shows = (at) => Boolean(shownAs(t, source, { sources, onScreen }, at));
  const { pin, screenshot } = t.anchor;
  if (!mark) return pin && shows({ asset: t.asset, version: t.version, role, level: t.anchor.view?.level }) ? pin.point : null;
  // a note with a pin of its own shows that pin alone, Screenshot or not
  if (pin || !screenshot || !mark.pin) return null;
  const { asset = t.asset, version = t.version, role: made = role, level } = screenshot.panels[mark.panel] ?? {};
  return shows({ asset, version, role: made, level }) ? mark.pin.point : null;
}

// pinsOf(t, number, pointOf, nodeOf) → the pins a note `t` (Thread.jsx threadOf) shows on a panel, as Pins.jsx takes
// them, `number` its number (Thread.jsx noteNumbers), pointOf(mark) its point on that panel as its content places it
// (viewer/content.js pinPoint; mark undefined for the note's own pin), null where it does not show there, and
// nodeOf(mark) the node it is on as its content names it (content.js pinNode; undefined for a content that names
// none): a pin note's pin, and a Screenshot thread's pins with a hit (its first comment's data), "4.1", "4.2" (note:
// 4; mark: the Screenshot's pin). A note with a pin of its own (a model anchor's `pin`) shows that pin alone, even
// when its anchor has a Screenshot too. A note whose spot moved with its content (its placement
// `moved`) says since which version: the one it was made on.
export function pinsOf(t, number, pointOf, nodeOf = () => undefined) {
  const note = { id: t.id, resolved: t.resolved, outdated: t.placement === "outdated", ...(t.placement === "moved" && { moved: t.version }) };
  if (t.anchor.pin || !t.anchor.screenshot) {
    const point = pointOf();
    return point ? [{ ...note, n: number, point, node: nodeOf() }] : [];
  }
  return (t.comments[0]?.data?.pins ?? []).flatMap((mark) => {
    const point = mark.pin && pointOf(mark);
    return point ? [{ ...note, key: `${t.id}:${mark.n}`, n: `${number}.${mark.n}`, note: number, point, node: nodeOf(mark), mark }] : [];
  });
}

// pinNode(t, mark) → the node a model note's pin is on (a pin note's own pin, or with `mark` a Screenshot pin's), which
// the content's hit names at its place for the pin to show in front of the surface (Pins.jsx; content.js pinNode)
export const pinNode = (t, mark) => (mark ? mark.pin.node : t.anchor.pin?.node);

// pinAnchor({hit, file, camera, view, page, pose}) → the model anchor of a pin placed where panel.hit() met the surface
// (hitPin): `camera` the panel's (noteCamera), `view` what the viewer showed ({role, override?, profile?, backend,
// size}), `page` the page's {asset, version} for a pin made in a compare panel (the thread goes on that panel's
// version), `pose` the pose the panel showed (notePose; null at the rest pose).
export function pinAnchor({ hit, file, camera, view, page, pose }) {
  return { kind: "model", pin: hitPin(hit, file), camera: noteCamera(camera), view, ...(page && { page }), ...(pose && { pose }) };
}

// ---- Poses (ui-spec.md section 18, Pins; section 25)

// notePose(posed) → the pose a note keeps of the one a panel shows (animation.js keeps it on the panel's host as
// `posed`, as panel.setPose took it): {clip, time (to the millisecond), shapes, morphs?}; null at the rest pose
export function notePose(posed) {
  if (!posed?.clip) return null;
  const { clip, time, shapes, morphs = {} } = posed;
  return { clip, time: Math.round(time * 1000) / 1000, shapes, ...(Object.keys(morphs).length > 0 && { morphs }) };
}

// a note's pose in words: "wave 1.24 s"
export const poseWords = ({ clip, time }) => `${clip} ${time.toFixed(2)} s`;

// whether a panel posed so (its host's `posed`) shows a note's pose: the same clip and shapes, the time within 1 ms
export const showsPose = (pose, posed) => posed?.clip === pose.clip && posed.shapes === pose.shapes && Math.abs(posed.time - pose.time) <= 0.001 + 1e-9;

// a node path's last segment, as the server's words name a node
const nodeName = (path) => path.split("/").at(-1);
// the spot of a pin on a model in words, as the composer's title and a note of marks alone name it: "on head_L", and
// with the pose it was written at, "on hand_L · wave 1.24 s"
export const pinSpot = (pin, pose) => `on ${nodeName(pin.node)}${pose ? ` · ${poseWords(pose)}` : ""}`;
// the composer's title, and the text of a note sent with marks and no words, for a spot in words (viewer/content.js
// describe): "New note on head_L", "Marks on head_L"
export const noteTitle = (spot) => `New note ${spot}`;
export const marksBody = (spot) => `Marks ${spot}`;
