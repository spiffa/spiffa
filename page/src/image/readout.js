// The 2D viewer's exact colour readout (ui-spec.md section 29, Readout): a pixel's value read from the master picture,
// never from what the browser drew (no colour management, no premultiplied alpha, no tiles' WebP). The server cuts the
// 256 px cell round the pixel as raw samples (POST …/versions/{n}/regions, derive's image-region, SPIFPX1: derive/tool.mjs
// rawCell); the page reads it byte for byte and keeps the last cells in memory, so later reads in a cell are instant.
import { api, blobUrl } from "../api.js";

// a cell's side, the grid the cells are cut on
const CELL = 256;
// the cells kept in memory, the oldest read dropped first
const KEPT = 32;
// how long a cut (a reading's cell, a Screenshot's part) is waited for: the recipe's 60 s plus queueing behind other cuts
const PATIENCE = 2 * 60 * 1000;
// the least time between two posts while a cut is queued or running (the server itself waits up to 20 s)
const AGAIN = 500;
const HEADER = 16;
const MAGIC = "SPIFPX1\0";

// parseCell(bytes) → {width, height, channels, depth: 8 | 16, data}: a cell in the raw format (an ArrayBuffer or a view
// of one): the 16-byte header, "SPIFPX1" and a zero byte, little-endian uint16 width and height, uint8 channels,
// uint8 bytes per sample, then the samples row by row; `data` a DataView of them. Anything else fails.
export function parseCell(bytes) {
  const all = ArrayBuffer.isView(bytes) ? new Uint8Array(bytes.buffer, bytes.byteOffset, bytes.byteLength) : new Uint8Array(bytes);
  const head = new DataView(all.buffer, all.byteOffset, Math.min(all.byteLength, HEADER));
  const magic = String.fromCharCode(...all.subarray(0, MAGIC.length));
  if (all.byteLength < HEADER || magic !== MAGIC) throw new Error("This is not a raw cell of a picture");
  const [width, height, channels, size] = [head.getUint16(8, true), head.getUint16(10, true), head.getUint8(12), head.getUint8(13)];
  if (channels < 1 || channels > 4 || (size !== 1 && size !== 2) || all.byteLength !== HEADER + width * height * channels * size) {
    throw new Error("The raw cell of the picture is cut short or malformed");
  }
  return { width, height, channels, depth: size * 8, data: new DataView(all.buffer, all.byteOffset + HEADER) };
}

// sampleAt(cell, x, y) → the samples of the cell's pixel (x, y), from its top left: one per channel
export function sampleAt({ width, channels, depth, data }, x, y) {
  const at = (y * width + x) * channels;
  return Array.from({ length: channels }, (_, i) => (depth === 16 ? data.getUint16((at + i) * 2, true) : data.getUint8(at + i)));
}

const hex2 = (v) => v.toString(16).padStart(2, "0");

// the colour's hex for an 8-bit picture, its RGB ("#526339"; alpha is in the words), a grey one's grey ("#4d4d4d" for
// 77); null for a 16-bit picture, whose values are past what a hex says
export function hexOf({ channels, values, depth }) {
  if (depth !== 8) return null;
  const rgb = channels <= 2 ? [values[0], values[0], values[0]] : values.slice(0, 3);
  return `#${rgb.map(hex2).join("")}`;
}

// the card's value words: "R 82 · G 99 · B 57 · A 255" for 3 or 4 channels, "Grey 77" and "Grey 77 · A 255" for 1 and 2
export function valueWords({ channels, values }) {
  const names = channels <= 2 ? ["Grey", "A"] : ["R", "G", "B", "A"];
  return values.map((v, i) => `${names[i]} ${v}`).join(" · ");
}

// the card's place words: "x 1203 · y 880"
export const pointWords = ({ px, py }) => `x ${px} · y ${py}`;

// pixelAt([x, y], [w, h], tiled) → [px, py] | null: the pixel of a w × h picture under its point (x, y) in picture units
// (0–1, osd.js screenToImage); null off the picture, or, on a 3 × 3 tiling (tiled), off the nine copies, where a point
// on a copy is the same pixel of the picture
export function pixelAt([x, y], [w, h], tiled) {
  const [from, to] = tiled ? [-1, 2] : [0, 1];
  if (!(x >= from && x < to && y >= from && y < to)) return null;
  const wrap = (v, n) => Math.min(Math.floor((v - Math.floor(v)) * n), n - 1);
  return [wrap(x, w), wrap(y, h)];
}

// the cells read, by their picture's hash and place, the most recently used last
const cells = new Map();
const keep = (key, cell) => {
  cells.delete(key);
  cells.set(key, cell);
  if (cells.size > KEPT) cells.delete(cells.keys().next().value);
};

const pause = (ms, signal) =>
  new Promise((resolve, reject) => {
    const timer = setTimeout(resolve, ms);
    signal.addEventListener("abort", () => (clearTimeout(timer), reject(signal.reason)), { once: true });
  });

// cutRegion(slug, n, ask, {signal, what}) → Promise<{state: "done", hash, px, size}>: a part of a picture of version n
// of `slug` cut by the server (`ask`, the regions route's {role, name, px, long, format}), posted again while it is
// queued or running, for at most PATIENCE, until `signal` (none: never) aborts; it fails when the cut failed or took
// longer, in words of `what` it is for
export async function cutRegion(slug, n, ask, { signal = new AbortController().signal, what = "read the value" } = {}) {
  const until = Date.now() + PATIENCE;
  const slow = `Couldn't ${what} yet: the server is still cutting it`;
  for (;;) {
    const left = until - Date.now();
    if (left <= 0) throw new Error(slow);
    const asked = Date.now();
    const timed = AbortSignal.any([signal, AbortSignal.timeout(left)]);
    let region;
    try {
      region = await api("POST", `/api/assets/${slug}/-/versions/${n}/regions`, ask, { signal: timed });
    } catch (e) {
      signal.throwIfAborted();
      throw timed.aborted ? new Error(slow) : e;
    }
    signal.throwIfAborted();
    if (region.state === "done") return region;
    if (region.state !== "queued" && region.state !== "running") throw new Error(`Couldn't ${what}: the server could not cut it`);
    await pause(Math.max(0, AGAIN - (Date.now() - asked)), signal);
  }
}

// the cell of `file` at `origin` ([x, y] on the grid), from memory or cut by the server (cutRegion)
async function cellOf(slug, n, file, origin, signal) {
  const key = `${file.hash}:${origin}`;
  const kept = cells.get(key);
  if (kept) {
    keep(key, kept);
    return kept;
  }
  const region = await cutRegion(slug, n, { role: file.role, name: file.name, px: [...origin, CELL, CELL], long: 0, format: "raw" }, { signal });
  const res = await fetch(blobUrl(region.hash), { signal });
  if (!res.ok) throw new Error(`Couldn't read the value: the cell answered ${res.status}`);
  const cell = { ...parseCell(await res.arrayBuffer()), at: region.px };
  keep(key, cell);
  return cell;
}

// readPixel(slug, n, file, [px, py], {signal}) → Promise<{px, py, channels: 1 | 2 | 3 | 4, values, depth: 8 | 16, hex}>:
// the exact value of the pixel (px, py) of the picture `file` ({role, name, hash}) of version n of `slug`, from its
// cell (cellOf). A newer click aborts it through `signal`, and it then fails with the signal's AbortError.
export async function readPixel(slug, n, file, [px, py], { signal }) {
  const origin = [Math.floor(px / CELL) * CELL, Math.floor(py / CELL) * CELL];
  const cell = await cellOf(slug, n, file, origin, signal);
  const [x0, y0] = cell.at;
  const values = sampleAt(cell, px - x0, py - y0);
  const value = { px, py, channels: cell.channels, values, depth: cell.depth };
  return { ...value, hex: hexOf(value) };
}
