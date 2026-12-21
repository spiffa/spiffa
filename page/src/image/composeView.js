// The 2D viewer's Screenshot picture (ui-spec.md section 29, Notes): the panels' exact pixels as the server cut them
// from their masters (POST …/versions/{n}/regions), composed as the compare mode shows them, with the channel applied,
// scaled up by a whole number to at least 1400 px on its long side, and its PNG. composePixels and encodePng touch no
// DOM, so node --test runs them; composeView draws on canvases that keep exact 8-bit values with any alpha (EXACT).
import { burnLabels, PICTURE_LEAST } from "../notes/compose.js";

// a canvas context that keeps each pixel's colour as it is put, alpha too: a float16 one (an 8-bit one stores colours
// premultiplied by their alpha, so a pixel of alpha 78 comes back off by one); a browser without it gives an 8-bit one
export const EXACT = { colorType: "float16" };

// shotScale(width, height) → the whole number a picture of that size is scaled up by for its long side to be at least
// 1400 px; 1 for one that is
export const shotScale = (width, height) => Math.max(1, Math.ceil(PICTURE_LEAST / Math.max(width, height)));

// composePixels(regions, mode, {wipe, onion, channel, flipped}) → {data, width, height}: the panels' pixels (each
// {data: RGBA Uint8ClampedArray, width, height}) composed by the compare mode (compare.js MODES_OF.image): `off` side
// by side, each from the top at its own size, as high as A, nothing (0) where a panel is shorter; `wipe` A left of the
// divider at `wipe` (0–1 of the width) and B right of it; `flip` the one shown (B while `flipped`); `onion` B over A at
// opacity `onion`, every channel blended; `diff` the absolute difference of each colour channel, opaque. Stacked modes
// take two regions of one size. Then the channel (`r`, `g`, `b` or `a`; `rgb` or none: as it is) shows as grey: a
// colour channel keeps the alpha, the alpha channel shows opaque, as the viewer's filters (channels.jsx) show them.
export function composePixels(regions, mode = "off", { wipe = 0.5, onion = 0.5, channel = "rgb", flipped = false } = {}) {
  const [a, b] = regions;
  let out;
  if (mode === "off" || !b) out = sideBySide(regions);
  else if (mode === "flip") out = sideBySide([flipped ? b : a]);
  else {
    if (a.width !== b.width || a.height !== b.height) throw new Error(`${mode} composes two pictures of one size, not ${a.width} × ${a.height} and ${b.width} × ${b.height}`);
    out = { data: new Uint8ClampedArray(a.data.length), width: a.width, height: a.height };
    const [x, y, d] = [a.data, b.data, out.data];
    if (mode === "wipe") {
      const cut = Math.round(Math.min(1, Math.max(0, wipe)) * a.width) * 4;
      const row = a.width * 4;
      for (let at = 0; at < d.length; at += row) {
        d.set(x.subarray(at, at + cut), at);
        d.set(y.subarray(at + cut, at + row), at + cut);
      }
    } else if (mode === "onion") {
      for (let i = 0; i < d.length; i++) d[i] = x[i] + (y[i] - x[i]) * onion;
    } else if (mode === "diff") {
      for (let i = 0; i < d.length; i += 4) {
        d[i] = Math.abs(x[i] - y[i]);
        d[i + 1] = Math.abs(x[i + 1] - y[i + 1]);
        d[i + 2] = Math.abs(x[i + 2] - y[i + 2]);
        d[i + 3] = 255;
      }
    } else throw new Error(`no compare mode ${mode}`);
  }
  return channelOf(out, channel);
}

// the regions side by side from the top, as high as the first
function sideBySide(regions) {
  const width = regions.reduce((sum, r) => sum + r.width, 0);
  const height = regions[0].height;
  const data = new Uint8ClampedArray(width * height * 4);
  let left = 0;
  for (const r of regions) {
    for (let y = 0; y < Math.min(height, r.height); y++) data.set(r.data.subarray(y * r.width * 4, (y + 1) * r.width * 4), (y * width + left) * 4);
    left += r.width;
  }
  return { data, width, height };
}

const CHANNEL_AT = { r: 0, g: 1, b: 2, a: 3 };
// the pixels with `channel` shown as grey, in place
function channelOf(pixels, channel) {
  const c = CHANNEL_AT[channel];
  if (c === undefined) return pixels;
  const { data } = pixels;
  for (let i = 0; i < data.length; i += 4) {
    const v = data[i + c];
    data[i] = data[i + 1] = data[i + 2] = v;
    if (c === 3) data[i + 3] = 255;
  }
  return pixels;
}

// the pixels scaled up k times, each pixel a k × k square of it
function scaledUp({ data, width, height }, k) {
  const out = new Uint8ClampedArray(width * k * height * k * 4);
  const row = new Uint8ClampedArray(width * k * 4);
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) for (let i = 0; i < k; i++) row.set(data.subarray((y * width + x) * 4, (y * width + x) * 4 + 4), (x * k + i) * 4);
    for (let i = 0; i < k; i++) out.set(row, (y * k + i) * row.length);
  }
  return { data: out, width: width * k, height: height * k };
}

// composeView(regions, mode, {wipe, onion, channel, flipped, across}) → HTMLCanvasElement: the panels' canvases
// (regions, [{canvas, label}], each as drawn in an EXACT context) read and composed (composePixels), scaled up by
// shotScale, on a canvas of its own; side by side with more than one panel each with its label at its top left, as
// notes/compose.js composePanels burns them, at the size the panels' labels show over `across` CSS pixels
export function composeView(regions, mode, { across, ...opts } = {}) {
  const pixels = regions.map(({ canvas }) => {
    const { data, width, height } = canvas.getContext("2d", EXACT).getImageData(0, 0, canvas.width, canvas.height);
    return { data, width, height };
  });
  const composed = composePixels(pixels, mode, opts);
  const k = shotScale(composed.width, composed.height);
  const { data, width, height } = k > 1 ? scaledUp(composed, k) : composed;
  const canvas = document.createElement("canvas");
  canvas.width = width;
  canvas.height = height;
  const ctx = canvas.getContext("2d", EXACT);
  ctx.putImageData(new ImageData(data, width, height), 0, 0);
  if (mode === "off" && regions.length > 1) {
    const lefts = [];
    let left = 0;
    for (const p of pixels) {
      lefts.push(left);
      left += p.width * k;
    }
    burnLabels(
      ctx,
      regions.map((r) => r.label),
      lefts,
      across ? width / across : 1,
    );
  }
  return canvas;
}

// ---- PNG: 8-bit RGBA, each row filtered by Sub, deflated by the browser's own CompressionStream (a float16 canvas's
// toBlob writes 16 bits a sample, twice the bytes)

const SIGNATURE = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]);
const CRC_TABLE = Uint32Array.from({ length: 256 }, (_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c >>> 0;
});
function crc32(bytes) {
  let c = 0xffffffff;
  for (let i = 0; i < bytes.length; i++) c = CRC_TABLE[(c ^ bytes[i]) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}
// a PNG chunk: its length, type, body and CRC
function chunk(type, body) {
  const out = new Uint8Array(body.length + 12);
  const view = new DataView(out.buffer);
  view.setUint32(0, body.length);
  for (let i = 0; i < 4; i++) out[4 + i] = type.charCodeAt(i);
  out.set(body, 8);
  view.setUint32(body.length + 8, crc32(out.subarray(4, body.length + 8)));
  return out;
}

// encodePng({data, width, height}) → Promise<Blob>: the RGBA pixels as a PNG, every value as it is
export async function encodePng({ data, width, height }) {
  const stride = width * 4;
  const rows = new Uint8Array((stride + 1) * height);
  for (let y = 0; y < height; y++) {
    const at = y * (stride + 1);
    const from = y * stride;
    rows[at] = 1;
    for (let i = 0; i < stride; i++) rows[at + 1 + i] = data[from + i] - (i >= 4 ? data[from + i - 4] : 0);
  }
  const deflated = new Uint8Array(await new Response(new Blob([rows]).stream().pipeThrough(new CompressionStream("deflate"))).arrayBuffer());
  const header = new Uint8Array(13);
  const view = new DataView(header.buffer);
  view.setUint32(0, width);
  view.setUint32(4, height);
  header.set([8, 6, 0, 0, 0], 8);
  return new Blob([SIGNATURE, chunk("IHDR", header), chunk("IDAT", deflated), chunk("IEND", new Uint8Array(0))], { type: "image/png" });
}
