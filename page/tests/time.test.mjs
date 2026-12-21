// A video's and a sound's time in the page (src/media/time.js; ui-spec.md sections 33 and 34): when a frame starts, the
// frame on screen at a time, a rate's label and a time's words, each the same as Go's internal/media (rate.go) on the
// table both read, internal/media/testdata/time.json:
//   node --test page/tests/time.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { formatTime, frameAt, frameSeconds, rateLabel } from "../src/media/time.js";

const table = JSON.parse(readFileSync(new URL("../../internal/media/testdata/time.json", import.meta.url)));

test("a frame starts at Go's time, and the frame on screen at that time is the frame: every row of the frames table", () => {
  assert.ok(table.frames.some((r) => r.rate[0] === 24 && r.frame === 89397 && r.seconds === 3724.875));
  for (const { rate, frame, seconds } of table.frames) {
    assert.ok(Math.abs(frameSeconds(frame, rate) - seconds) <= 1e-9, `${rate}: frameSeconds(${frame}) = ${frameSeconds(frame, rate)}, want ${seconds}`);
    assert.equal(frameAt(seconds, rate), frame, `${rate}: frameAt(${seconds})`);
  }
});

test("every frame of the first million at each standard rate is the frame on screen at its own start", () => {
  for (const rate of [
    [24000, 1001],
    [24, 1],
    [25, 1],
    [30000, 1001],
    [30, 1],
    [48, 1],
    [50, 1],
    [60000, 1001],
    [60, 1],
  ]) {
    for (let n = 0; n <= 1_000_000; n++) if (frameAt(frameSeconds(n, rate), rate) !== n) assert.fail(`${rate}: frameAt(frameSeconds(${n}))`);
  }
});

test("a rate's label is Go's: frames per second to 3 decimals, trailing zeros dropped", () => {
  assert.ok(table.labels.length > 0);
  for (const { rate, label } of table.labels) assert.equal(rateLabel(rate), label, `${rate}`);
});

test("a time reads as Go's timecode, [h:]mm:ss.mmm", () => {
  assert.ok(table.timecodes.length > 0);
  for (const { seconds, timecode } of table.timecodes) assert.equal(formatTime(seconds), timecode, `${seconds}`);
});
