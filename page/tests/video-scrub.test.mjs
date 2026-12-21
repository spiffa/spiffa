// The video viewer's scrub coalescing (ui-spec.md section 33, Timeline; video/scrub.js): frames wanted faster than they
// decode run one at a time, the newest next, and those passed over are dropped:
//   node --test page/tests/video-scrub.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { latestOnly } from "../src/video/scrub.js";

// a run whose calls are recorded and each answered only when the test says: {run, calls, answer()}
function controlled() {
  const calls = [];
  const pending = [];
  const run = (n) => {
    calls.push(n);
    return new Promise((resolve, reject) => pending.push({ resolve, reject }));
  };
  const answer = async (fail = false) => {
    const p = pending.shift();
    if (fail) p.reject(new Error("no frame"));
    else p.resolve();
    // let the loop go on to its next run
    for (let i = 0; i < 5; i++) await Promise.resolve();
  };
  return { run, calls, answer };
}

test("one run at a time, and only the newest wanted waits", async () => {
  const { run, calls, answer } = controlled();
  const want = latestOnly(run);
  want(1);
  for (let n = 2; n <= 20; n++) want(n);
  assert.deepEqual(calls, [1]);
  await answer();
  assert.deepEqual(calls, [1, 20]);
  await answer();
  assert.deepEqual(calls, [1, 20]);
  await want.idle();
});

test("a failed run is no failure of the next", async () => {
  const { run, calls, answer } = controlled();
  const want = latestOnly(run);
  want(5);
  want(6);
  await answer(true);
  assert.deepEqual(calls, [5, 6]);
  await answer();
  want(7);
  assert.deepEqual(calls, [5, 6, 7]);
  await answer();
  await want.idle();
});

test("idle resolves at once when nothing runs", async () => {
  const want = latestOnly(async () => {});
  await want.idle();
  want(1);
  await want.idle();
});
