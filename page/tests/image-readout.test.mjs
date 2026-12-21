// The 2D viewer's exact colour readout (ui-spec.md section 29, Readout): the raw cells the regions route cuts (derive's
// SPIFPX1 format, derive/tool.mjs rawCell) read byte for byte, the card's words for each kind of picture, and the
// reading itself against a faked server:
//   node --test page/tests/image-readout.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

// api.js listens to the page's window and document for its drafts
globalThis.addEventListener = () => {};
globalThis.document = { addEventListener() {} };
const { hexOf, parseCell, pixelAt, pointWords, readPixel, sampleAt, valueWords } = await import("../src/image/readout.js");

// a raw cell as derive/tool.mjs rawCell writes it: the 16-byte header, then `samples` row by row, 1 or 2 bytes each
function cell(width, height, channels, depth, samples) {
  const bytes = depth === 16 ? 2 : 1;
  const out = new Uint8Array(16 + samples.length * bytes);
  out.set(new TextEncoder().encode("SPIFPX1\0"));
  const view = new DataView(out.buffer);
  view.setUint16(8, width, true);
  view.setUint16(10, height, true);
  view.setUint8(12, channels);
  view.setUint8(13, bytes);
  samples.forEach((s, i) => (depth === 16 ? view.setUint16(16 + i * 2, s, true) : view.setUint8(16 + i, s)));
  return out.buffer;
}

// a 2 × 2 cell whose pixel (1, 1), the last, is `last` and the others 0
const twoByTwo = (channels, depth, last) => cell(2, 2, channels, depth, [...new Array(3 * channels).fill(0), ...last]);

test("a cell's header gives its size, channels and depth, and each pixel its samples", () => {
  for (const [channels, depth, last] of [
    [1, 8, [77]],
    [2, 8, [77, 255]],
    [3, 8, [82, 99, 57]],
    [4, 8, [12, 34, 56, 78]],
    [1, 16, [40000]],
    [2, 16, [40000, 65535]],
    [3, 16, [1000, 2000, 3000]],
    [4, 16, [1000, 2000, 3000, 65535]],
  ]) {
    const parsed = parseCell(twoByTwo(channels, depth, last));
    assert.deepEqual([parsed.width, parsed.height, parsed.channels, parsed.depth], [2, 2, channels, depth]);
    assert.deepEqual(sampleAt(parsed, 1, 1), last, `${channels} channels, ${depth} bit`);
    assert.deepEqual(sampleAt(parsed, 0, 1), new Array(channels).fill(0));
  }
});

test("a cell read from a view into a larger buffer, at an odd offset, reads the same", () => {
  const raw = new Uint8Array(cell(1, 1, 3, 16, [1000, 2000, 3000]));
  const larger = new Uint8Array(raw.length + 3);
  larger.set(raw, 3);
  assert.deepEqual(sampleAt(parseCell(larger.subarray(3)), 0, 0), [1000, 2000, 3000]);
});

test("anything but a whole SPIFPX1 cell is refused", () => {
  assert.throws(() => parseCell(new Uint8Array(8).buffer), /cell/);
  const wrong = new Uint8Array(cell(1, 1, 1, 8, [1]));
  wrong[0] = 0x58;
  assert.throws(() => parseCell(wrong.buffer), /cell/);
  assert.throws(() => parseCell(cell(2, 2, 3, 8, [1, 2, 3])), /cell/);
});

test("the card's words: R · G · B (· A) for colour, Grey (· A) for grey, and the hex for 8-bit pictures", () => {
  const cases = [
    [3, 8, [82, 99, 57], "R 82 · G 99 · B 57", "#526339"],
    [4, 8, [82, 99, 57, 255], "R 82 · G 99 · B 57 · A 255", "#526339"],
    [4, 8, [12, 34, 56, 78], "R 12 · G 34 · B 56 · A 78", "#0c2238"],
    [1, 8, [77], "Grey 77", "#4d4d4d"],
    [2, 8, [77, 255], "Grey 77 · A 255", "#4d4d4d"],
    [3, 16, [1000, 2000, 3000], "R 1000 · G 2000 · B 3000", null],
    [4, 16, [1000, 2000, 3000, 65535], "R 1000 · G 2000 · B 3000 · A 65535", null],
    [1, 16, [40000], "Grey 40000", null],
  ];
  for (const [channels, depth, values, words, hex] of cases) {
    assert.equal(valueWords({ channels, values }), words);
    assert.equal(hexOf({ channels, values, depth }), hex, words);
  }
  assert.equal(pointWords({ px: 1203, py: 880 }), "x 1203 · y 880");
});

test("a point of the picture (0–1) is the pixel under it; off the picture none, or on a 3 × 3 tiling the same pixel of a copy", () => {
  assert.deepEqual(pixelAt([0.5, 0.25], [4096, 4096], false), [2048, 1024]);
  assert.deepEqual(pixelAt([0, 0], [800, 600], false), [0, 0]);
  assert.deepEqual(pixelAt([0.99999, 0.99999], [800, 600], false), [799, 599]);
  assert.equal(pixelAt([1, 0.5], [800, 600], false), null);
  assert.equal(pixelAt([-0.01, 0.5], [800, 600], false), null);
  assert.deepEqual(pixelAt([1.5, -0.5], [800, 600], true), [400, 300]);
  assert.deepEqual(pixelAt([-1, 1.99999], [800, 600], true), [0, 599]);
  assert.equal(pixelAt([2, 0.5], [800, 600], true), null);
  assert.equal(pixelAt([0.5, -1.01], [800, 600], true), null);
});

// the server faked: POST …/regions answers each of `answers` in turn (the last again), and GET /api/blobs/<hash> the
// cell; `asked` keeps what was asked
function fakeServer(answers, cellBytes) {
  const asked = [];
  globalThis.fetch = async (url, init = {}) => {
    asked.push({ url, method: init.method, body: init.body && JSON.parse(init.body) });
    if (init.signal?.aborted) throw new DOMException("aborted", "AbortError");
    const json = (value) => new Response(JSON.stringify(value), { status: 200, headers: { "Content-Type": "application/json" } });
    if (url.endsWith("/regions")) return json(answers[Math.min(asked.filter((a) => a.url.endsWith("/regions")).length - 1, answers.length - 1)]);
    if (url.startsWith("/api/blobs/")) return new Response(cellBytes, { status: 200 });
    return new Response("{}", { status: 404 });
  };
  return asked;
}

const done = { state: "done", hash: "c".repeat(64), px: [256, 0, 256, 256], size: [1024, 1024] };

test("readPixel asks for the 256 px cell round the pixel, raw at native size, and reads the pixel from it", async () => {
  const samples = new Array(256 * 256 * 4).fill(0);
  samples.splice((10 * 256 + 44) * 4, 4, 12, 34, 56, 78);
  const asked = fakeServer([done], cell(256, 256, 4, 8, samples));
  const file = { role: "image", name: "sheet.png", hash: "a".repeat(64) };
  const value = await readPixel("sheet", 3, file, [300, 10], { signal: new AbortController().signal });
  assert.deepEqual(value, { px: 300, py: 10, channels: 4, values: [12, 34, 56, 78], depth: 8, hex: "#0c2238" });
  assert.equal(asked[0].url, "/api/assets/sheet/-/versions/3/regions");
  assert.deepEqual(asked[0].body, { role: "image", name: "sheet.png", px: [256, 0, 256, 256], long: 0, format: "raw" });
  assert.equal(asked[1].url, `/api/blobs/${done.hash}`);

  // the same cell again comes from memory
  const again = await readPixel("sheet", 3, file, [301, 10], { signal: new AbortController().signal });
  assert.deepEqual(again.values, [0, 0, 0, 0]);
  assert.equal(asked.length, 2);
});

test("readPixel posts again while the cell is queued or running, and fails when it failed", async () => {
  const file = { role: "image", name: "deep.png", hash: "b".repeat(64) };
  const asked = fakeServer([{ state: "queued" }, { state: "running" }, done], cell(256, 256, 1, 16, new Array(256 * 256).fill(40000)));
  const value = await readPixel("deep", 1, file, [256, 5], { signal: new AbortController().signal });
  assert.deepEqual([value.values, value.depth, value.hex], [[40000], 16, null]);
  assert.equal(asked.filter((a) => a.url.endsWith("/regions")).length, 3);

  fakeServer([{ state: "running" }, { state: "failed" }], new ArrayBuffer(0));
  const other = { ...file, hash: "d".repeat(64) };
  await assert.rejects(readPixel("deep", 1, other, [0, 0], { signal: new AbortController().signal }), /Couldn't read/);
});

test("a newer click aborts the reading before it, which rejects as aborted", async () => {
  fakeServer([{ state: "running" }], new ArrayBuffer(0));
  const ac = new AbortController();
  const reading = readPixel("deep", 1, { role: "image", name: "x.png", hash: "e".repeat(64) }, [0, 0], { signal: ac.signal });
  ac.abort();
  await assert.rejects(reading, { name: "AbortError" });
});
