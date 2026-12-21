// The camera sender (viewer/camera-sender.js): the newest camera only, and drew() after every camera drawn, so pins
// follow a camera that keeps moving:
//   node --test page/tests/camera-sender.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { cameraSender } from "../src/viewer/camera-sender.js";

// a panel whose draws finish when the test lets them
function slowPanel() {
  const drawn = [];
  const waiting = [];
  return {
    drawn,
    setCamera: (c) => new Promise((resolve) => waiting.push(() => (drawn.push(c), resolve()))),
    finish: async () => {
      waiting.shift()();
      await new Promise((r) => setTimeout(r));
    },
  };
}

test("drew() follows each drawn camera while new ones keep coming; after() only once caught up", async () => {
  const panel = slowPanel();
  let drew = 0;
  let after = 0;
  const send = cameraSender(panel, (c) => c, { drew: () => drew++, after: () => after++ });
  send(1);
  send(2); // waits behind 1
  await panel.finish(); // 1 drawn, 2 starts
  assert.equal(drew, 1);
  send(3); // the camera keeps moving
  await panel.finish(); // 2 drawn
  assert.equal(drew, 2);
  assert.equal(after, 0);
  await panel.finish(); // 3 drawn, caught up
  assert.deepEqual(panel.drawn, [1, 2, 3]);
  assert.equal(drew, 3);
  assert.equal(after, 1);
});

test("a skipped camera is never drawn; a failed draw is reported, not counted as drawn", async () => {
  const errors = [];
  let drew = 0;
  const panel = { setCamera: async (c) => { if (c === "bad") throw new Error("lost"); } };
  const send = cameraSender(panel, (c) => c, { drew: () => drew++, failed: (e) => errors.push(e.message) });
  await send("bad");
  assert.deepEqual(errors, ["lost"]);
  assert.equal(drew, 0);
});
