// The listening room's engine, levels and rooms (ui-spec.md section 34, Listening room), as pure
// functions: the equal-power crossfade, the playhead on one clock, the LRU of decoded audio, the level match and the
// rooms of a version. The engine's sound is the browser smoke test's (audio.smoke.mjs).
//   node --test page/tests/audio-engine.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { equalPowerGains, planEvictions, positionAt, replayFrom, startOffset } from "../src/audio/engine.js";
import { matchGains } from "../src/audio/levels.js";
import { cellAt, gridOf, roomOf } from "../src/audio/room.js";

// ---- the engine's arithmetic

test("an equal-power crossfade keeps the power: cos and sin of progress · π/2", () => {
  assert.deepEqual(
    equalPowerGains(0.5).map((g) => g.toFixed(4)),
    ["0.7071", "0.7071"],
  );
  assert.deepEqual(equalPowerGains(0), [1, 0]);
  const [a, b] = equalPowerGains(1);
  assert.ok(Math.abs(a) < 1e-12 && b === 1);
  for (const p of [0.1, 0.3, 0.9]) {
    const [x, y] = equalPowerGains(p);
    assert.ok(Math.abs(x * x + y * y - 1) < 1e-12, `the power at ${p}`);
  }
});

test("the playhead runs on the clock from where it started, and wraps within a loop", () => {
  const started = { at: 10, offset: 2 };
  assert.equal(positionAt(started, 10.5), 2.5);
  assert.equal(positionAt(started, 9.99), 2, "before its start it waits at its offset");
  // a loop from 1 to 3 s: 2.5 s on from 2 s is 4.5, one loop of 2 s back: 2.5
  assert.equal(positionAt(started, 12.5, [1, 3]), 2.5);
  // started before In, it plays on to Out, then wraps to In
  assert.equal(positionAt({ at: 0, offset: 0 }, 3.5, [1, 3]), 1.5);
  // started after Out, a loop does not take it back
  assert.equal(positionAt({ at: 0, offset: 4 }, 1, [1, 3]), 5);
});

test("a cell shorter than the playhead starts 10 ms before its end", () => {
  assert.equal(startOffset(2, 8), 2);
  assert.equal(startOffset(9, 8), 7.99);
  assert.equal(startOffset(0.005, 0.004), 0);
});

test("a play from the end starts again from 0, unless a loop is on", () => {
  // played to the end of the longest sound playing (8 s): again from 0
  assert.equal(replayFrom(8, 8), 0);
  assert.equal(replayFrom(7.995, 8), 0);
  // a sound shorter than the playhead is no end while a longer one plays with it
  assert.equal(replayFrom(6, 8), 6);
  assert.equal(replayFrom(0, 8), 0);
  // a loop takes the play back to In itself
  assert.equal(replayFrom(8, 8, [1, 3]), 8);
});

test("the LRU keeps what plays and evicts the least recently heard until the rest fits", () => {
  const entries = [
    { id: "a", bytes: 40, lastHeard: 1, playing: false },
    { id: "b", bytes: 40, lastHeard: 5, playing: true },
    { id: "c", bytes: 40, lastHeard: 3, playing: false },
    { id: "d", bytes: 40, lastHeard: 4, playing: false },
  ];
  assert.deepEqual(planEvictions(entries, 160), []);
  assert.deepEqual(planEvictions(entries, 100), ["a", "c"]);
  assert.deepEqual(planEvictions(entries, 50), ["a", "c", "d"]);
  // what plays stays even past the budget
  assert.deepEqual(planEvictions(entries, 10), ["a", "c", "d"]);
  assert.deepEqual(planEvictions([], 0), []);
});

// ---- levels

test("level match turns each source down to the quietest; unmeasured gets 0 dB", () => {
  assert.deepEqual(
    matchGains([
      { id: "loud", integrated: -14, truePeak: -1, short: false },
      { id: "quiet", integrated: -17.2, truePeak: -3, short: false },
    ]),
    new Map([
      ["loud", -3.2],
      ["quiet", 0],
    ]),
  );
  assert.deepEqual(matchGains([{ id: "silent", integrated: null, truePeak: null, short: false }]), new Map([["silent", 0]]));
  assert.deepEqual(
    matchGains([
      { id: "a", integrated: -20, truePeak: -5, short: false },
      { id: "silent", integrated: null, truePeak: null, short: false },
    ]),
    new Map([
      ["a", 0],
      ["silent", 0],
    ]),
  );
});

test("a sound too short for LUFS is matched by its true peak − 10 dB", () => {
  assert.deepEqual(
    matchGains([
      { id: "long", integrated: -20, truePeak: -6, short: false },
      { id: "blip", integrated: null, truePeak: -4, short: true },
    ]),
    new Map([
      ["long", 0],
      ["blip", -6],
    ]),
  );
});

// ---- rooms

let ids = 0;
const sound = (role, name) => ({ id: ++ids, role, name, mime: "audio/wav", hash: `h${ids}`, size: 1000 });
const version = (number, files) => ({ number, files });

// the room/ fixture as the test server holds it (media-fixtures.mjs)
const ROOM = version(1, [
  sound("mix:today", "near.wav"),
  sound("mix:today", "far.wav"),
  sound("mix:a", "near.wav"),
  sound("mix:a", "far.wav"),
  sound("situation:near", "ref-near.wav"),
]);

test("a version of mix:* files is a room of situations by mixes, with each row's Reference", () => {
  const room = roomOf(ROOM);
  assert.deepEqual([room.rows, room.cols], [
    ["near", "far"],
    ["today", "a"],
  ]);
  assert.equal(room.cell("near", "today"), ROOM.files[0]);
  assert.equal(room.cell("far", "a"), ROOM.files[3]);
  assert.equal(room.reference("near"), ROOM.files[4]);
  assert.equal(room.reference("far"), null);
  const grid = gridOf(room);
  assert.deepEqual(grid.cols, ["today", "a", "Reference"]);
  assert.deepEqual(
    grid.cells.map((row) => row.map((f) => f?.id ?? null)),
    [
      [ROOM.files[0].id, ROOM.files[2].id, ROOM.files[4].id],
      [ROOM.files[1].id, ROOM.files[3].id, null],
    ],
  );
  assert.equal(cellAt(grid, ROOM.files[2].id).key, "a~near");
  assert.equal(cellAt(grid, ROOM.files[4].id).key, null, "a Reference is named by file");
});

test("a comparison is one column per version, the same file of each a row", () => {
  const a = version(3, [sound("audio", "theme.wav")]);
  const b = version(4, [sound("audio", "theme.wav")]);
  const room = roomOf(a, b);
  assert.deepEqual([room.rows, room.cols], [["theme.wav"], ["A · v3", "B · v4"]]);
  assert.equal(room.cell("theme.wav", "A · v3"), a.files[0]);
  assert.equal(room.cell("theme.wav", "B · v4"), b.files[0]);
  assert.equal(cellAt(gridOf(room), b.files[0].id).key, "vs~audio:theme.wav");
  assert.equal(cellAt(gridOf(room), a.files[0].id).key, null);
});

test("candidates without mixes are one row: variants A–D, then the Reference", () => {
  const v = version(1, [sound("variant:a", "tone-1k.wav"), sound("variant:b", "noise.wav"), sound("reference", "sweep.wav")]);
  const room = roomOf(v);
  assert.deepEqual([room.rows, room.cols], [["Candidates"], ["A", "B", "Reference"]]);
  assert.equal(room.cell("Candidates", "B"), v.files[1]);
  assert.equal(room.cell("Candidates", "Reference"), v.files[2]);
});

test("an audio file and its reference are a room of two; one audio file alone is none", () => {
  const v = version(1, [sound("reference", "ref.wav"), sound("audio", "render.wav")]);
  assert.deepEqual(roomOf(v).cols, ["render.wav", "Reference"]);
  assert.equal(roomOf(version(1, [sound("audio", "render.wav")])), null);
  assert.equal(roomOf(version(1, [sound("audio", "render.wav"), { ...sound("preview", "p.png"), mime: "image/png" }])), null);
});
