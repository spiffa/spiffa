// How a spot of a video is noted (ui-spec.md section 33, Notes; src/viewer/content/video.js): a pin's anchor on the
// frame shown or on the In–Out range, where a note's pin shows (only inside its frames, at placedAnchor's when it
// moved), and the timeline's thread markers and their rows:
//   node --test page/tests/video-content.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { markersOf, noteFileKey, video } from "../src/viewer/content/video.js";
import { rowsOf } from "../src/video/markers.js";

const RATE = [24, 1];
// a panel's host showing count-24.mp4 of clip-01 v1 at frame `frame`, with In–Out `range` (null: none)
const host = (frame, range = null, several = false) => ({ frame, range, rate: RATE, several, file: { role: "video", name: "count-24.mp4" } });
const source = (version, name = "count-24.mp4") => ({ asset: "clip-01", version, role: "video", name });
const thread = (anchor, extra = {}) => ({ id: "t1", asset: "clip-01", version: 1, fileRole: "video", anchor, placement: "current", resolved: false, ...extra });

test("pinAnchor: the frame shown without In–Out, the range with it; the name only when the role holds several files", () => {
  const ctx = { view: host(24), page: null };
  assert.deepEqual(video.pinAnchor({ frame: 24, point: [0.5, 0.5] }, ctx), { kind: "video", frames: [24, 24], rate: RATE, point: [0.5, 0.5] });
  const ranged = video.pinAnchor({ frame: 30, point: [0.25, 0.75] }, { view: host(30, [24, 47]), page: null });
  assert.deepEqual(ranged, { kind: "video", frames: [24, 47], rate: RATE, point: [0.25, 0.75] });
  const named = video.pinAnchor({ frame: 3, point: [0, 1] }, { view: host(3, null, true), page: { asset: "clip-01", version: 2 } });
  assert.deepEqual(named, { kind: "video", name: "count-24.mp4", frames: [3, 3], rate: RATE, point: [0, 1], page: { asset: "clip-01", version: 2 } });
  assert.equal(video.describe(video.pinAnchor({ frame: 120, point: [0, 0] }, { view: host(120) })), "on 00:05.000 · frame 120");
  assert.equal(video.describe(ranged), "on 00:01.000–00:01.958");
});

test("rectAnchor: a rectangle cut to the frame, none for one off it", () => {
  assert.deepEqual(video.rectAnchor([-0.1, 0.2, 0.5, 0.3], { view: host(5) }), { kind: "video", frames: [5, 5], rate: RATE, rect: [0, 0.2, 0.4, 0.3] });
  assert.equal(video.rectAnchor([1.2, 0, 0.2, 0.2], { view: host(5) }), null);
});

test("pinPoint: null while the frame shown is outside the note's frames; the rectangle's middle; the draft on its own frames", () => {
  const sources = [source(1)];
  const at = (t, frame, opts = {}) => video.pinPoint(t, source(1), { sources, onScreen: { asset: "clip-01", version: 1 }, view: host(frame), ...opts });
  const pin = thread({ kind: "video", frames: [24, 47], rate: RATE, point: [0.5, 0.25] });
  assert.equal(at(pin, 23), null);
  assert.deepEqual(at(pin, 24), [0.5, 0.25]);
  assert.deepEqual(at(pin, 47), [0.5, 0.25]);
  assert.equal(at(pin, 48), null);
  const rect = thread({ kind: "video", frames: [10, 10], rate: RATE, rect: [0.2, 0.2, 0.4, 0.2] });
  const [mx, my] = at(rect, 10);
  assert.ok(Math.abs(mx - 0.4) < 1e-9 && Math.abs(my - 0.3) < 1e-9, `the rectangle's middle: ${mx}, ${my}`);
  assert.equal(at(thread({ kind: "video", frames: [10, 12], rate: RATE }), 11), null, "a range alone has no pin");
  assert.equal(video.pinPoint({ anchor: pin.anchor }, source(1), { draft: true, view: host(30) })[0], 0.5);
  assert.equal(video.pinPoint({ anchor: pin.anchor }, source(1), { draft: true, view: host(50) }), null);
  assert.equal(video.pinPoint(pin, source(1), { sources, onScreen: { asset: "clip-01", version: 1 }, view: null }), null);
});

test("pinPoint: a moved note shows at its placedAnchor's frames on the version on screen, a note not placed there nowhere", () => {
  const v2 = source(2, "count-24-trim.mp4");
  const onScreen = { asset: "clip-01", version: 2 };
  const moved = thread({ kind: "video", frames: [40, 40], rate: RATE, point: [0.5, 0.5] }, { placement: "moved", placedAnchor: { kind: "video", frames: [28, 28], rate: RATE, point: [0.5, 0.5] } });
  const at = (t, frame) => video.pinPoint(t, v2, { sources: [v2], onScreen, view: host(frame) });
  assert.deepEqual(at(moved, 28), [0.5, 0.5]);
  assert.equal(at(moved, 40), null);
  const gone = thread({ kind: "video", frames: [40, 40], rate: RATE, point: [0.5, 0.5] }, { placement: "none" });
  assert.equal(at(gone, 40), null, "a note not carried there shows nowhere");
  // with v1 on a panel of its own, the note shows there as it was written, and not carried onto v2
  const both = [source(1), v2];
  assert.equal(video.pinPoint(moved, v2, { sources: both, onScreen, view: host(28) }), null);
  assert.deepEqual(video.pinPoint(moved, source(1), { sources: both, onScreen, view: host(40) }), [0.5, 0.5]);
});

test("pinPoint: a Screenshot's pins show on their panel's file at their own frame", () => {
  const panels = [{ label: "A · v1", asset: "clip-01", version: 1, role: "video", name: "count-24.mp4", rect: [0, 0, 1, 1] }];
  const t = thread({ kind: "video", frames: [12, 12], rate: RATE, screenshot: { image: [1400, 788], panels } });
  const mark = { n: 1, panel: 0, pin: { frame: 12, point: [0.1, 0.9] } };
  const ctx = (frame) => ({ sources: [source(1)], onScreen: { asset: "clip-01", version: 1 }, mark, view: host(frame) });
  assert.deepEqual(video.pinPoint(t, source(1), ctx(12)), [0.1, 0.9]);
  assert.equal(video.pinPoint(t, source(1), ctx(13)), null);
  assert.equal(video.pinPoint(t, source(1), { ...ctx(12), mark: undefined }), null);
});

test("shotPin: a pin of a Screenshot's picture on the panel there, with the frame it showed", () => {
  const anchor = {
    screenshot: {
      image: [2800, 788],
      panels: [
        { rect: [0, 0, 0.5, 1] },
        { rect: [0.5, 0, 0.5, 1] },
      ],
    },
  };
  assert.deepEqual(video.shotPin(anchor, [24, 12], [700, 394]), { panel: 0, pin: { frame: 24, point: [0.5, 0.5] } });
  assert.deepEqual(video.shotPin(anchor, [24, 12], [2100, 197]), { panel: 1, pin: { frame: 12, point: [0.5, 0.25] } });
  assert.deepEqual(video.shotPin(anchor, undefined, [10, 10]), { panel: 0, pin: null });
});

test("markersOf: each video note numbered as its pins are, its frames (placedAnchor's when moved) on the timeline's rate, its state", () => {
  const threads = [
    thread({ kind: "video", frames: [24, 47], rate: RATE, point: [0.5, 0.5] }, { id: "a" }),
    { id: "m", anchor: { kind: "model", pin: {} } },
    thread({ kind: "video", frames: [40, 40], rate: RATE, point: [0.5, 0.5] }, { id: "b", placement: "moved", placedAnchor: { kind: "video", frames: [28, 28], rate: RATE } }),
    thread({ kind: "video", frames: [30, 30], rate: RATE, rect: [0, 0, 0.5, 0.5] }, { id: "c", placement: "outdated" }),
    thread({ kind: "video", frames: [5, 6], rate: RATE, point: [0, 0] }, { id: "d", resolved: true }),
    thread({ kind: "video", frames: [48, 48], rate: [48, 1], point: [0, 0] }, { id: "e" }),
  ];
  assert.deepEqual(markersOf(threads, RATE), [
    { id: "a", n: 1, first: 24, last: 47, state: "open" },
    { id: "b", n: 2, first: 28, last: 28, state: "moved" },
    { id: "c", n: 3, first: 30, last: 30, state: "outdated" },
    { id: "d", n: 4, first: 5, last: 6, state: "resolved" },
    { id: "e", n: 5, first: 24, last: 24, state: "open" },
  ]);
});

test("the content's words, kinds and address keys", () => {
  assert.equal(video.kind, "video");
  assert.equal(video.preview, false);
  assert.deepEqual(video.noteKinds, ["pin", "rectangle"]);
  assert.deepEqual(video.urlKeys, ["file", "f", "in", "out", "loop", "cmp", "wipe", "g"]);
  assert.equal(video.words.missed, "Click on the frame to pin a note");
  const media = video.media({ view: { handle: { imageToScreen: ([x, y]) => [x * 320, y * 180], screenToImage: ([x, y]) => [x / 320, y / 180] } } });
  assert.equal(media.space, "frame");
  assert.deepEqual(media.toScreen([0.5, 0.5]), [160, 90]);
  assert.deepEqual(video.screenshotPin({ frame: 7, point: [0.1, 0.2] }), { frame: 7, point: [0.1, 0.2] });
  assert.deepEqual(video.hit({ frame: 7, handle: { screenToImage: ([x, y]) => [x / 320, y / 180] } }, 160, 90), { frame: 7, point: [0.5, 0.5] });
  assert.equal(video.hit({ frame: 7, handle: { screenToImage: ([x, y]) => [x / 320, y / 180] } }, 400, 90), null);
});

test("noteFileKey: the note's file as ?file= names it: the named file of its role, else that role's only video", () => {
  const file = (role, name, mime = "video/mp4") => ({ role, name, mime });
  const version = { files: [file("video", "main.mp4"), file("reference", "ref.mp4"), file("take", "a.mp4"), file("take", "b.mp4"), file("take", "notes.txt", "text/plain")] };
  const note = (fileRole, name) => thread({ kind: "video", frames: [1, 2], rate: RATE, point: [0.5, 0.5], ...(name && { name }) }, { fileRole });
  assert.equal(noteFileKey(note("reference"), version), "reference:ref.mp4");
  assert.equal(noteFileKey(note("video"), version), "video:main.mp4");
  assert.equal(noteFileKey(note("take", "b.mp4"), version), "take:b.mp4");
  assert.equal(noteFileKey(note("take"), version), null);
  assert.equal(noteFileKey(note("other"), version), null);
  assert.equal(noteFileKey(note(undefined), version), null);
  assert.equal(noteFileKey(note("take", "b.mp4"), null), "take:b.mp4");
  assert.equal(noteFileKey(note("reference"), null), null);
});

test("rowsOf: markers that would cover one another go in rows of their own", () => {
  const m = (n, first, last = first) => ({ n, first, last });
  // 96 frames on 480 px: 5 px a frame
  assert.deepEqual(rowsOf([m(1, 24), m(2, 10), m(3, 24, 47), m(4, 60), m(5, 30)], 96, 480), [0, 0, 1, 0, 0]);
  assert.deepEqual(rowsOf([m(1, 24, 47), m(2, 30)], 96, 480), [0, 1], "a circle on another's bar");
  assert.deepEqual(rowsOf([m(1, 24), m(2, 25)], 96, 480), [0, 1], "two circles 5 px apart");
  assert.deepEqual(rowsOf([m(1, 24), m(2, 30)], 96, 480), [0, 0], "two circles 30 px apart");
});
