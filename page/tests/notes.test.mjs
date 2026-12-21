// A pin's note in the 3D viewer (ui-spec.md section 18, "Pins" and "New pin"): media coordinates, the note's view, the
// anchor a hit makes, the pin's words, the panels a note's pins show on (src/viewer/media.js), and a freehand mark's
// outline (src/notes/freehand.js):
//   node --test page/tests/notes.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { OrthographicCamera, Vector3 } from "three/webgpu";
import { freehandPath } from "../src/notes/freehand.js";
import {
  atNoteView,
  groundPicture,
  marksBody,
  noteCamera,
  notePoint,
  notePose,
  noteTitle,
  pinAnchor,
  pinNode,
  pinSpot,
  pinsOf,
  showsPose,
  toMedia,
  toScreen,
} from "../src/viewer/media.js";

const SIZE = { width: 800, height: 400 };

test("media coordinates are the canvas's, from 0 to 1, and toScreen undoes toMedia", () => {
  assert.deepEqual(toMedia([200, 100], SIZE), [0.25, 0.25]);
  assert.deepEqual(toScreen([0.25, 0.25], SIZE), [200, 100]);
  assert.deepEqual(toScreen(toMedia([613, 17], SIZE), SIZE), [613, 17]);
});

const perspective = { position: [1, 2, 3], target: [0, 1, 0], fov: 28, projection: "perspective" };
const near = (camera) => ({ ...camera, position: camera.position.map((v, i) => (i === 0 ? v + 0.0009 : v)) });

test("a note's view is its camera, within 1 mm and 0.01°", () => {
  const anchor = { kind: "model", camera: perspective };
  assert.equal(atNoteView(anchor, perspective), true);
  assert.equal(atNoteView(anchor, near(perspective)), true);
  assert.equal(atNoteView(anchor, { ...perspective, target: [0, 1, 0.0011] }), false);
  assert.equal(atNoteView(anchor, { ...perspective, position: [1.002, 2, 3] }), false);
  assert.equal(atNoteView(anchor, { ...perspective, fov: 28.009 }), true);
  assert.equal(atNoteView(anchor, { ...perspective, fov: 28.02 }), false);
  assert.equal(atNoteView(anchor, { ...perspective, projection: "orthographic", height: 1 }), false);
  // a camera the address rounded to 3 decimals, as after a reload
  const rounded = { ...perspective, position: [1.0004, 1.9996, 3.0004], target: [0.0004, 1.0004, -0.0004], fov: 28.0004 };
  assert.equal(atNoteView(anchor, rounded), true);
  assert.equal(atNoteView({ kind: "model" }, perspective), false);
  assert.equal(atNoteView(null, perspective), false);
});

test("an orthographic note's view is its camera's place and height, within 1 mm", () => {
  const ortho = { ...perspective, projection: "orthographic", height: 1.5 };
  const anchor = { kind: "model", camera: ortho };
  assert.equal(atNoteView(anchor, { ...ortho, fov: 40 }), true);
  assert.equal(atNoteView(anchor, { ...ortho, height: 1.5009 }), true);
  assert.equal(atNoteView(anchor, { ...ortho, height: 1.502 }), false);
  assert.equal(atNoteView(anchor, perspective), false);
});

test("a note's camera is the panel's, and an orthographic one carries its height", () => {
  assert.deepEqual(noteCamera(perspective), perspective);
  // the view's height at the target: 2 × distance × tan(fov / 2)
  const ortho = noteCamera({ position: [0, 0, 2], target: [0, 0, 0], fov: 90, projection: "orthographic" });
  assert.equal(ortho.projection, "orthographic");
  assert.ok(Math.abs(ortho.height - 4) < 1e-12, `height ${ortho.height}`);
});

const hit = { model: "model", node: "figure/head", mesh: "head", triangle: 7, barycentric: [0.2, 0.3, 0.5], point: [0, 1.6, 0.11], normal: [0, 0, 1] };
const view = { role: "model", backend: "WebGL2", size: [900, 600] };

test("a hit makes a pin anchor with its camera and view", () => {
  assert.deepEqual(pinAnchor({ hit, file: "original", camera: perspective, view }), {
    kind: "model",
    pin: { point: [0, 1.6, 0.11], normal: [0, 0, 1], node: "figure/head", mesh: "head", triangle: 7, barycentric: [0.2, 0.3, 0.5], file: "original" },
    camera: perspective,
    view,
  });
});

test("a pin on a mesh without a name says so with an empty name, never null", () => {
  assert.equal(pinAnchor({ hit: { ...hit, mesh: null }, file: "view", camera: perspective, view }).pin.mesh, "");
});

test("a pin in a compare panel records the page it was made on", () => {
  const anchor = pinAnchor({ hit, file: "original", camera: perspective, view, page: { asset: "figure", version: 2 } });
  assert.deepEqual(anchor.page, { asset: "figure", version: 2 });
});

test("a pin's words name its node's last segment", () => {
  const anchor = pinAnchor({ hit, file: "original", camera: perspective, view });
  assert.equal(noteTitle(pinSpot(anchor.pin)), "New note on head");
  assert.equal(marksBody(pinSpot(anchor.pin)), "Marks on head");
});

// ---- Poses (ui-spec.md section 18, Pins)

test("a note keeps the pose its panel shows, to the millisecond, and none at the rest pose", () => {
  assert.deepEqual(notePose({ clip: "wave", time: 1.2404, morphs: {}, shapes: "manual", dt: 0.016 }), { clip: "wave", time: 1.24, shapes: "manual" });
  assert.deepEqual(notePose({ clip: "wave", time: 1, morphs: { HatOff: 1 }, shapes: "rules" }), { clip: "wave", time: 1, shapes: "rules", morphs: { HatOff: 1 } });
  assert.equal(notePose({ clip: null }), null);
  assert.equal(notePose({ clip: null, morphs: { HatOff: 1 }, shapes: "manual" }), null);
  assert.equal(notePose(undefined), null);
});

test("a pin anchor keeps its pose, and its words say it after the spot", () => {
  const pose = { clip: "wave", time: 1.24, shapes: "manual" };
  const anchor = pinAnchor({ hit, file: "original", camera: perspective, view, pose });
  assert.deepEqual(anchor.pose, pose);
  assert.equal("pose" in pinAnchor({ hit, file: "original", camera: perspective, view, pose: null }), false);
  assert.equal(noteTitle(pinSpot(anchor.pin, anchor.pose)), "New note on head · wave 1.24 s");
  assert.equal(marksBody(pinSpot(anchor.pin, { ...pose, time: 1 })), "Marks on head · wave 1.00 s");
});

test("a panel shows a note's pose at the same clip and shapes, the time within 1 ms", () => {
  const pose = { clip: "wave", time: 1, shapes: "manual" };
  assert.equal(showsPose(pose, { clip: "wave", time: 1.001, shapes: "manual", morphs: {} }), true);
  assert.equal(showsPose(pose, { clip: "wave", time: 1.0011, shapes: "manual" }), false);
  assert.equal(showsPose(pose, { clip: "wave", time: 1, shapes: "rules" }), false);
  assert.equal(showsPose(pose, { clip: "idle", time: 1, shapes: "manual" }), false);
  assert.equal(showsPose(pose, { clip: null }), false);
  assert.equal(showsPose(pose, undefined), false);
});

// ---- The panels a note's pins show on (notePoint, the model's pinPoint, as the viewer places pins with pinsOf)

// the pins a model note shows on the panel of `source` among `sources`, as the viewer makes them
const notePins = (t, number, source, sources, onScreen) =>
  pinsOf(t, number, (mark) => notePoint(t, source, { sources, onScreen, mark }), (mark) => pinNode(t, mark));

// a panel's source, and the version on screen, figure v2
const source = (version, role = "model", asset = "figure") => ({ asset, version, role, profile: "three" });
const ON_SCREEN = { asset: "figure", version: 2 };
// a note's thread as the viewer's lists hold it (Thread.jsx threadOf), placed on the version on screen: a pin note
// written on figure v1's file `role`
const pinNote = (role = "model", over = {}) => ({
  id: "t1",
  asset: "figure",
  version: 1,
  fileRole: role,
  resolved: false,
  placement: "current",
  placedOn: 2,
  anchor: { kind: "model", pin: { point: [0, 1.6, 0.11], node: "figure/head" }, camera: perspective, view: { role, size: [900, 600] } },
  comments: [{ body: "the head", data: null }],
  ...over,
});
// the pins a note shows on each of the panels `sources`, by their numbers
const shownOn = (t, sources, onScreen = ON_SCREEN) => sources.map((s) => notePins(t, 4, s, sources, onScreen).map((pin) => pin.n));

test("a pin note shows on the panel of the version and file it was written on, and on no panel of another", () => {
  assert.deepEqual(shownOn(pinNote(), [source(2), source(1)]), [[], [4]]);
  assert.deepEqual(shownOn(pinNote("lod:far"), [source(1), source(1, "lod:far")]), [[], [4]]);
  assert.deepEqual(shownOn(pinNote("lod:far"), [source(1, "lod:far"), source(1, "lod:far")]), [[4], [4]]);
  const [pin] = notePins(pinNote(), 4, source(1), [source(1)], ON_SCREEN);
  assert.deepEqual(pin, { id: "t1", resolved: false, outdated: false, n: 4, point: [0, 1.6, 0.11], node: "figure/head" });
  // a thread with no file role and no view's is on the model
  assert.deepEqual(shownOn(pinNote("model", { fileRole: "", anchor: { ...pinNote().anchor, view: undefined } }), [source(2), source(1)]), [[], [4]]);
});

test("while no panel shows its version and file, a note is carried onto the version on screen by its placement, on the panels of its file there", () => {
  assert.deepEqual(shownOn(pinNote(), [source(2), source(2, "lod:far"), source(3)]), [[4], [], []]);
  const outdated = notePins(pinNote("model", { placement: "outdated" }), 4, source(2), [source(2)], ON_SCREEN);
  assert.deepEqual(outdated.map((pin) => [pin.n, pin.outdated]), [[4, true]]);
  assert.deepEqual(shownOn(pinNote("model", { placement: "moved" }), [source(2)]), [[4]]);
  // where it stands there is not known, or it has no spot to place: it shows on no panel of another version
  assert.deepEqual(shownOn(pinNote("model", { placement: "unknown" }), [source(2)]), [[]]);
  assert.deepEqual(shownOn(pinNote("model", { placement: "none" }), [source(2)]), [[]]);
  // the version on screen is not shown: the note shows nowhere
  assert.deepEqual(shownOn(pinNote(), [source(3), source(3, "lod:far")]), [[], []]);
  // another asset's panel never shows it
  assert.deepEqual(shownOn(pinNote(), [source(2), source(1, "model", "chair")]), [[4], []]);
});

test("each candidate panel shows only the notes written on its file", () => {
  const round = ["variant:a", "variant:b", "variant:c", "variant:d"].map((role) => source(1, role));
  const onRound = { asset: "figure", version: 1 };
  assert.deepEqual(shownOn(pinNote("variant:b", { placedOn: 1 }), round, onRound), [[], [4], [], []]);
});

test("a panel in As in the game shows the notes made on any file its look's pickLod chooses from, whichever it draws", () => {
  // the panel's host names the files it shows (Panels.jsx roles): its source's and, As in the game, the version's model
  // and LOD files; a pin made there names the one the game drew (the far file from 12 m, the model near)
  const game = (version, role = "model") => ({ ...source(version, role), roles: [role, "model", "lod:far"].filter((r, i, all) => all.indexOf(r) === i) });
  assert.deepEqual(shownOn(pinNote("lod:far"), [game(1)]), [[4]]);
  assert.deepEqual(shownOn(pinNote("model"), [game(1, "lod:far")]), [[4]]);
  // As in the game off, the panel shows its own file only
  assert.deepEqual(shownOn(pinNote("lod:far"), [source(1)]), [[]]);
  // another version's panel in As in the game never shows it, and it is carried by its placement onto the version on
  // screen's panel in As in the game, which shows its file
  assert.deepEqual(shownOn(pinNote("lod:far"), [game(2), game(1)]), [[], [4]]);
  assert.deepEqual(shownOn(pinNote("lod:far"), [game(2)]), [[4]]);
  // a Screenshot's pin, whose panel names its source's file, shows on that panel in As in the game too
  const shot = {
    ...pinNote("lod:far"),
    anchor: {
      kind: "model",
      camera: perspective,
      view: { role: "lod:far", size: [900, 600] },
      screenshot: { image: [1400, 933], panels: [{ label: "A · v1", asset: "figure", version: 1, role: "model", profile: "fake:1" }] },
    },
    comments: [{ body: "from afar", data: { pins: [{ n: 1, screen: [700, 466], text: "", panel: 0, pin: { point: [0, 0, 0.5], node: "box" } }], shapes: [] } }],
  };
  assert.deepEqual(shownOn(shot, [game(1)]), [["4.1"]]);
});

test("a Screenshot's pins show by the same rule, each by its panel's version and file; data pins of any other note show nowhere", () => {
  const panels = [
    { label: "A · v2", asset: "figure", version: 2, role: "model", profile: "three" },
    { label: "B · v1", asset: "figure", version: 1, role: "model", profile: "three" },
  ];
  const pins = [
    { n: 1, screen: [10, 10], text: "", panel: 0, pin: { point: [0, 1, 0], node: "figure/head" } },
    { n: 2, screen: [800, 10], text: "", panel: 1, pin: { point: [0, 1, 0], node: "figure/head" } },
    { n: 3, screen: [900, 10], text: "", panel: 1, pin: null },
  ];
  const shot = {
    ...pinNote("model", { version: 2 }),
    anchor: { kind: "model", camera: perspective, view: { role: "model", size: [900, 600] }, screenshot: { image: [1400, 933], panels } },
    comments: [{ body: "two panels", data: { pins, shapes: [] } }],
  };
  assert.deepEqual(shownOn(shot, [source(2), source(1)]), [["4.1"], ["4.2"]]);
  const [pin] = notePins(shot, 4, source(2), [source(2), source(1)], ON_SCREEN);
  assert.deepEqual(pin, { id: "t1", resolved: false, outdated: false, key: "t1:1", n: "4.1", note: 4, point: [0, 1, 0], node: "figure/head", mark: pins[0] });
  // panel B's version not shown: its pin is carried onto the version on screen by the thread's placement
  assert.deepEqual(shownOn(shot, [source(2)]), [["4.1", "4.2"]]);
  assert.deepEqual(shownOn({ ...shot, placement: "unknown" }, [source(2)]), [["4.1"]]);
  // data pins on a note that is no Screenshot: a camera-only note's, and a pin note's beside its own pin
  const cameraOnly = { ...shot, anchor: { kind: "model", camera: perspective, view: { role: "model", size: [900, 600] } } };
  assert.deepEqual(shownOn(cameraOnly, [source(2), source(1)]), [[], []]);
  assert.deepEqual(shownOn({ ...pinNote(), comments: shot.comments }, [source(2), source(1)]), [[], [4]]);
});

test("an anchor with its own pin shows that pin alone, Screenshot or not", () => {
  const panels = [{ label: "A · v1", asset: "figure", version: 1, role: "model", profile: "three" }];
  const pins = [{ n: 1, screen: [10, 10], text: "", panel: 0, pin: { point: [0, 1, 0], node: "figure/head" } }];
  const both = {
    ...pinNote(),
    anchor: { ...pinNote().anchor, screenshot: { image: [1400, 933], panels } },
    comments: [{ body: "both", data: { pins, shapes: [] } }],
  };
  assert.deepEqual(shownOn(both, [source(2), source(1)]), [[], [4]]);
  const [pin] = notePins(both, 4, source(1), [source(1)], ON_SCREEN);
  assert.deepEqual(pin, { id: "t1", resolved: false, outdated: false, n: 4, point: [0, 1.6, 0.11], node: "figure/head" });
  // the pin's own panel aside, its Screenshot's marks show on no panel either
  assert.equal(notePoint(both, source(1), { sources: [source(1)], onScreen: ON_SCREEN, mark: pins[0] }), null);
});

test("a freehand stroke is a closed SVG path; a dot is none", () => {
  const d = freehandPath([
    [10, 10],
    [20, 14],
    [30, 22],
    [42, 30],
  ]);
  assert.match(d, /^M[\d.-]+,[\d.-]+ Q/);
  assert.match(d, /Z$/);
  assert.equal(freehandPath([]), "");
});

test("a Map note's picture shows its marks kept on the ground where its camera (orthographic, +z up the picture) put them", () => {
  // the note's camera as the anchor keeps it (noteCamera: no up), a little off straight down, and the picture's size
  const camera = noteCamera({ position: [3, 300, 31], target: [0, 0, 30], fov: 50, projection: "orthographic" });
  const size = { width: 700, height: 500 };
  const media = groundPicture(camera, size);
  assert.equal(media.space, "world-xz");
  // three's orthographic camera as a panel aims it (render/draw.js aim), with a map's way up (camera.js)
  const half = camera.height / 2;
  const aspect = size.width / size.height;
  const three = new OrthographicCamera(-half * aspect, half * aspect, half, -half, 0.1, 1000);
  three.up.set(0, 0, 1);
  three.position.set(...camera.position);
  three.lookAt(...camera.target);
  three.updateMatrixWorld();
  for (const [x, z] of [[-12, 26], [-6, 34], [0, 30], [8, 21]]) {
    const ndc = new Vector3(x, 0.4, z).project(three);
    const [sx, sy] = media.toScreen([x, z]);
    assert.ok(Math.abs(sx - ((ndc.x + 1) / 2) * size.width) < 0.05 && Math.abs(sy - ((1 - ndc.y) / 2) * size.height) < 0.05, `${x}, ${z}: ${sx}, ${sy}`);
  }
});
