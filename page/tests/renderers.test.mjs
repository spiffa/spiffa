// A scissored group's frames (src/viewer/renderers.js groupFrames), with its panels as render/panel.js has them: each
// with a queue that runs its frames one at a time and a requestFrame that joins a frame not started yet; and display
// frames as a browser runs them, the requestAnimationFrame callbacks asked for before one, one after another, with what
// each started let run in between:
//   node --test page/tests/renderers.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { groupFrames } from "../src/viewer/renderers.js";

// the callbacks asked for, by id
let asked = new Map();
let ids = 0;
globalThis.requestAnimationFrame = (callback) => {
  asked.set(++ids, callback);
  return ids;
};
globalThis.cancelAnimationFrame = (id) => asked.delete(id);

// everything the code started, run to its end
const settle = () => new Promise((resolve) => setImmediate(resolve));

// one display frame: answers how many callbacks it ran
async function displayFrame() {
  const now = [...asked.values()];
  asked = new Map();
  for (const callback of now) {
    callback(performance.now());
    await settle();
  }
  await settle();
  return now.length;
}

// n panels of one group; each frame of a panel is noted in drawn[its index]
function panels(group, n) {
  const drawn = Array(n).fill(0);
  const list = Array.from({ length: n }, (_, i) => {
    let frames = Promise.resolve();
    let pending = null;
    const queue = (work) => {
      const done = frames.then(work);
      frames = done.catch(() => {});
      return done;
    };
    const frame = async () => {
      drawn[i]++;
      await Promise.resolve();
    };
    const requestFrame = () =>
      (pending ??= queue(() => {
        pending = null;
        return frame();
      }));
    group.add(requestFrame);
    return { requestFrame, render: () => group.redraw(requestFrame) };
  });
  return { list, drawn };
}

for (const n of [2, 4]) {
  test(`${n} animating panels draw once each a display frame, from the group's one requestAnimationFrame`, async () => {
    asked = new Map();
    const group = groupFrames();
    const { list, drawn } = panels(group, n);
    for (const p of list) group.animate(p.requestFrame, true);
    for (let frame = 0; frame < 3; frame++) {
      drawn.fill(0);
      assert.equal(asked.size, 1, "one callback asked for a frame");
      assert.equal(await displayFrame(), 1);
      assert.deepEqual(drawn, Array(n).fill(1));
    }
    group.stop();
  });
}

test("a change every panel asks a frame for before any starts draws each panel once", async () => {
  const group = groupFrames();
  const { list, drawn } = panels(group, 4);
  await Promise.all(list.map((p) => p.render()));
  assert.deepEqual(drawn, [1, 1, 1, 1]);
});

test("the group's loop runs while any panel animates, and stops once none does or the group stops", async () => {
  asked = new Map();
  const group = groupFrames();
  const { list, drawn } = panels(group, 2);
  group.animate(list[0].requestFrame, true);
  await displayFrame();
  // the panel that does not animate draws too: its box on the canvas the browser cleared
  assert.deepEqual(drawn, [1, 1]);
  // the callback asked for before goes with the last panel that animates
  group.animate(list[0].requestFrame, false);
  assert.equal(asked.size, 0);
  group.animate(list[1].requestFrame, true);
  assert.equal(asked.size, 1);
  group.stop();
  assert.equal(asked.size, 0);
  assert.equal(await displayFrame(), 0);
});

test("a panel taken out draws no more, its loop ends with it, and the others draw the box it leaves", async () => {
  asked = new Map();
  const group = groupFrames();
  const { list, drawn } = panels(group, 3);
  group.animate(list[2].requestFrame, true);
  group.remove(list[2].requestFrame);
  await settle();
  assert.deepEqual(drawn, [1, 1, 0]);
  assert.equal(asked.size, 0);
  assert.equal(await displayFrame(), 0);
});

test("a panel that stops or starts animating while the group draws a frame leaves one loop at most", async () => {
  asked = new Map();
  const group = groupFrames();
  const { list, drawn } = panels(group, 2);
  group.animate(list[0].requestFrame, true);
  const callback = [...asked.values()][0];
  asked = new Map();
  callback(performance.now());
  // while that frame draws: off, then on again
  group.animate(list[0].requestFrame, false);
  group.animate(list[1].requestFrame, true);
  assert.equal(asked.size, 0, "no second loop while one draws");
  await settle();
  assert.equal(asked.size, 1);
  drawn.fill(0);
  await displayFrame();
  assert.deepEqual(drawn, [1, 1]);
  group.stop();
});
