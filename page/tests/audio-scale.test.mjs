// The audio viewer's frequency scale and spectrogram tiles (ui-spec.md section 34): scale.js against Go's
// internal/media scale.go on the table both read, internal/media/testdata/hzscale.json, and tiles.js's choice of tiles:
//   node --test page/tests/audio-scale.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { AXIS_HZ, hzLabel, hzToY, scaleOf, yToHz } from "../src/audio/scale.js";
import { TileCache, TileQueue, spectrogramRev, tileFor, tileSeconds, visibleTiles } from "../src/audio/tiles.js";

const table = JSON.parse(readFileSync(new URL("../../internal/media/testdata/hzscale.json", import.meta.url)));

test("hzToY and yToHz are Go's on every row of the shared table", () => {
  assert.ok(table.length >= 10, `the table has ${table.length} rows`);
  for (const { h, low, high, hz, y } of table) {
    assert.ok(Math.abs(hzToY(hz, h, { low, high }) - y) <= 1e-6, `hzToY(${hz}, ${h}, ${low}–${high}) = ${hzToY(hz, h, { low, high })}, want ${y}`);
    assert.ok(Math.abs(yToHz(y, h, { low, high }) - hz) <= 1e-6 * hz, `yToHz(${y}, ${h}, ${low}–${high}) = ${yToHz(y, h, { low, high })}, want ${hz}`);
  }
});

test("a sound's scale runs from 20 Hz to 20 kHz, or to its Nyquist frequency when that is lower", () => {
  assert.deepEqual(scaleOf(48000), { low: 20, high: 20000 });
  assert.deepEqual(scaleOf(44100), { low: 20, high: 20000 });
  assert.deepEqual(scaleOf(22050), { low: 20, high: 11025 });
  assert.deepEqual(AXIS_HZ.map(hzLabel), ["50", "100", "200", "500", "1k", "2k", "5k", "10k"]);
});

test("the tile is the longest of 0.5–64 s with a tile pixel per screen pixel, else the shortest", () => {
  assert.deepEqual(tileFor(10, 100), { s: 4, index: 2 });
  assert.deepEqual(tileFor(0, 5), { s: 64, index: 0 });
  assert.deepEqual(tileFor(0, 2000), { s: 0.5, index: 0 });
  // exactly one tile pixel per screen pixel still serves
  assert.equal(tileSeconds(8), 64);
  assert.equal(tileSeconds(8.01), 32);
  assert.equal(tileSeconds(1024), 0.5);
  assert.deepEqual(tileFor(130, 0.5), { s: 64, index: 2 });
});

test("the visible tiles, from the left, within the sound", () => {
  assert.deepEqual(visibleTiles(0, 8, 4, 8), [0, 1]);
  assert.deepEqual(visibleTiles(5, 13, 4, 20), [1, 2, 3]);
  assert.deepEqual(visibleTiles(0, 200, 64, 180), [0, 1, 2]);
  assert.deepEqual(visibleTiles(0, 0.4, 0.5, 0.4), [0]);
});

test("the tiles' address carries the spectrogram recipe's rev, as Go's recipe list has it", () => {
  const recipes = readFileSync(new URL("../../internal/derive/recipes.go", import.meta.url), "utf8");
  const rev = Number(recipes.match(/Name: SpectrogramRecipe, Rev: (\d+)/)?.[1]);
  assert.ok(rev >= 1, "SpectrogramRecipe's Rev in recipes.go");
  assert.equal(spectrogramRev, rev);
});

// a decoded tile stand-in that records its close()
const bitmap = () => ({ closed: false, close() { this.closed = true; } });
const settle = () => new Promise((r) => setTimeout(r, 0));

test("the tile cache keeps at most its budget of tiles, the least recently drawn closed first, never one in view", () => {
  const cache = new TileCache(3);
  const [a, b, c, d, e] = [bitmap(), bitmap(), bitmap(), bitmap(), bitmap()];
  cache.set("1/0", { bitmap: a });
  cache.set("1/1", { bitmap: b });
  cache.set("1/2", { bitmap: c });
  cache.get("1/0"); // drawn again: now the most recent
  cache.set("1/3", { bitmap: d });
  assert.equal(cache.size, 3);
  assert.ok(b.closed && !cache.has("1/1"), "the least recently drawn tile goes, closed");
  assert.ok(!a.closed && !c.closed && !d.closed);
  // tiles in view stay even past the budget
  cache.keep(["1/2", "1/0", "1/3", "1/4"]);
  cache.set("1/4", { bitmap: e });
  assert.ok(!a.closed && !c.closed && !d.closed && !e.closed && cache.size === 4);
  cache.clear();
  assert.ok([a, c, d, e].every((x) => x.closed) && cache.size === 0, "clear closes every tile");
});

test("a request finished after the view moved still asks for the new view's tiles", async () => {
  const pending = [];
  const asked = [];
  const queue = new TileQueue({
    fetchTile: (s, index) => {
      asked.push(`${s}/${index}`);
      return new Promise((resolve) => pending.push(resolve));
    },
    onTile: () => {},
  });
  queue.want(1, [0, 1, 2, 3]);
  assert.deepEqual(asked, ["1/0", "1/1", "1/2", "1/3"]);
  // the view zooms while all four are in flight: no room yet
  queue.want(0.5, [0, 1]);
  assert.equal(asked.length, 4);
  // the old requests answer: their slots go to the new view's tiles
  for (const resolve of pending.splice(0)) resolve({ bitmap: bitmap() });
  await settle();
  assert.deepEqual(asked.slice(4), ["0.5/0", "0.5/1"]);
  queue.close();
});

test("a tile still being made is asked for again; a closed queue closes what comes after", async () => {
  const answers = [null, { bitmap: bitmap() }];
  const late = bitmap();
  let release;
  const asked = [];
  let tilesSeen = 0;
  const queue = new TileQueue({
    again: 5,
    fetchTile: (s, index) => {
      asked.push(`${s}/${index}`);
      if (index === 1) return new Promise((r) => (release = r));
      return Promise.resolve(answers.shift());
    },
    onTile: () => tilesSeen++,
  });
  queue.want(1, [0, 1]);
  await new Promise((r) => setTimeout(r, 30));
  assert.deepEqual(asked, ["1/0", "1/1", "1/0"]);
  assert.equal(tilesSeen, 1);
  assert.ok(queue.cache.get("1/0")?.bitmap);
  const kept = queue.cache.get("1/0").bitmap;
  queue.close();
  assert.ok(kept.closed, "closing the queue closes its tiles");
  release({ bitmap: late });
  await settle();
  assert.ok(late.closed, "a tile that comes after the queue closed is closed, not kept");
  assert.equal(tilesSeen, 1);
});
