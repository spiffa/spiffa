// window.spiffaViewer.ready() (src/viewer/automation.js waitReady): it waits for every panel on screen to give
// its host, for ON_SCREEN at most from the moment one is missing, then for each panel's model to be in and drawn, and
// fails with words, never a TypeError:
//   node --test page/tests/ready.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { ON_SCREEN, waitReady } from "../src/viewer/automation.js";

// a test's bound in place of ON_SCREEN's 10 s, and a moment well inside it
const BOUND = 300;
const SOON = 50;
const NOT_ON_SCREEN = "The 3D viewer is not on screen.";
const later = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// the viewer's hosts by index, as the panels give them (a slot may give its host before the one before it), and the
// cameras drawn, which the viewer's subscribe tells of: each change of the hosts tells too, as ctx.host does
function viewer(count) {
  const slots = [];
  const listeners = new Set();
  return {
    hosts: () => Array.from({ length: count }, (_, i) => slots[i]),
    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    give(index, h) {
      slots[index] = h;
      for (const fn of listeners) fn(true);
    },
    stopped: [],
  };
}

// a host whose panel's model is in once `shown` resolves; settled counts its panel's settle() calls
function host({ shown = Promise.resolve(), panel = true } = {}) {
  const h = { shown, settled: 0, stopped: undefined };
  h.panel = panel
    ? {
        settle: async () => {
          h.settled++;
        },
      }
    : null;
  return h;
}

const ready = (v, bound = BOUND) => waitReady({ hosts: v.hosts, subscribe: v.subscribe, stop: (h, e) => v.stopped.push(e), bound });

test("ON_SCREEN is 10 s", () => {
  assert.equal(ON_SCREEN, 10_000);
});

test("a panel that never gives its host: ready() fails with 'not on screen' once the bound is over, not before", async () => {
  const v = viewer(2);
  v.give(0, host());
  const from = performance.now();
  await assert.rejects(ready(v)(), { message: NOT_ON_SCREEN });
  const took = performance.now() - from;
  assert.ok(took >= BOUND - 5 && took < BOUND + 250, `it failed after ${took.toFixed(0)} ms`);
});

test("the bound starts when a host is first seen missing: a ready() that waited longer on a heavy model still waits for a host that goes and comes back", async () => {
  const v = viewer(1);
  let loaded;
  v.give(0, host({ shown: new Promise((resolve) => (loaded = resolve)) }));
  const answer = ready(v)();
  // the model takes longer than the bound; then the panel is made anew, its host given a moment after the old one left
  await later(BOUND + SOON);
  v.give(0, undefined);
  loaded();
  await later(SOON);
  const again = host();
  v.give(0, again);
  await answer;
  assert.equal(again.settled, 1);
});

test("an early ready() with 2 panels whose hosts come out of order waits for both, reading no hole", async () => {
  const v = viewer(2);
  const answer = ready(v)();
  await later(SOON);
  const b = host();
  v.give(1, b);
  await later(SOON);
  const a = host();
  v.give(0, a);
  await answer;
  assert.deepEqual([a.settled, b.settled], [1, 1]);
});

test("a host whose panel never opened (its slot left while ready() waited) is a panel gone: 'not on screen' after the bound, never a TypeError", async () => {
  const v = viewer(1);
  let left;
  v.give(0, host({ shown: new Promise((resolve) => (left = resolve)), panel: false }));
  const answer = ready(v)();
  await later(SOON);
  // the viewer unmounts: the slot's cleanup lets its host's shown go, its panel still null
  left();
  await assert.rejects(answer, { message: NOT_ON_SCREEN });
});

test("a panel that comes on screen in a host's place, after one whose panel never opened, is waited for", async () => {
  const v = viewer(1);
  v.give(0, host({ panel: false }));
  const answer = ready(v)();
  await later(SOON);
  const next = host();
  v.give(0, next);
  await answer;
  assert.equal(next.settled, 1);
});

test("a panel whose settle fails stops the view with that error, and ready() fails with it", async () => {
  const v = viewer(1);
  const h = host();
  h.panel.settle = async () => {
    throw new Error("the frame failed");
  };
  v.give(0, h);
  await assert.rejects(ready(v)(), { message: "the frame failed" });
  assert.deepEqual(
    v.stopped.map((e) => e.message),
    ["the frame failed"],
  );
});

test("a panel that shows a picture (a linked image's version) is ready once its picture is shown, beside a model's panel that settles", async () => {
  const v = viewer(2);
  let decoded;
  const a = host();
  const picture = { shown: new Promise((resolve) => (decoded = resolve)), picture: true, panel: null, stopped: undefined };
  v.give(0, a);
  v.give(1, picture);
  let answered = false;
  const answer = ready(v)().then(() => (answered = true));
  await later(SOON);
  assert.equal(answered, false);
  decoded();
  await answer;
  assert.equal(a.settled, 1);
});

test("a panel still drawing a layer of its view (a host's `drawing`, the concept picture) is ready once that is drawn, then settled", async () => {
  const v = viewer(1);
  const h = host();
  let drawn;
  h.drawing = new Promise((resolve) => (drawn = resolve));
  v.give(0, h);
  let answered = false;
  const answer = ready(v)().then(() => (answered = true));
  await later(SOON);
  assert.equal(answered, false);
  // the opacity changed while it was drawn: the layer is drawn anew, which ready() waits for too
  let again;
  h.drawing = new Promise((resolve) => (again = resolve));
  drawn();
  await later(SOON);
  assert.equal(answered, false);
  h.drawing = null;
  again();
  await answer;
  assert.equal(h.settled, 1);
});

test("a layer that stopped its panel: ready() fails with the panel's error once the layer gives up", async () => {
  const v = viewer(1);
  const h = host();
  let gaveUp;
  h.drawing = new Promise((resolve) => (gaveUp = resolve));
  v.give(0, h);
  const answer = ready(v)();
  await later(SOON);
  h.stopped = new Error("the picture could not be drawn");
  gaveUp();
  await assert.rejects(answer, { message: "the picture could not be drawn" });
});

test("a panel that stopped before its layer could be drawn: ready() fails with its error, not waiting on the layer", async () => {
  const v = viewer(1);
  const h = host();
  // the concept picture waits for bounds a panel that stopped on its load never measured: its layer is never drawn
  h.drawing = new Promise(() => {});
  h.stopped = new Error("Spiffa couldn't show the view");
  v.give(0, h);
  await assert.rejects(ready(v)(), { message: "Spiffa couldn't show the view" });
});

test("a panel that stops while its layer is drawn: ready() fails with its error at the next change, not waiting on the layer", async () => {
  const v = viewer(1);
  const h = host();
  h.drawing = new Promise(() => {});
  v.give(0, h);
  const answer = ready(v)();
  await later(SOON);
  h.stopped = new Error("Spiffa couldn't draw a frame");
  v.give(0, h);
  await assert.rejects(answer, { message: "Spiffa couldn't draw a frame" });
});
