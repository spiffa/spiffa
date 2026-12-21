// The 2D Screenshot's picture (image/composeView.js; ui-spec.md section 29, Notes): the panels' exact pixels composed by
// the compare mode with the channel applied, its size, its PNG, and a pin on it back to a point of its picture
// (viewer/content/image.js shotPin).
import assert from "node:assert/strict";
import test from "node:test";
import { composePixels, encodePng, shotScale } from "../src/image/composeView.js";
import { image } from "../src/viewer/content/image.js";
import { sharp } from "./harness.mjs";

// a w × h picture of one RGBA colour, or of the colours `at(x, y)` gives
function picture(width, height, colour) {
  const data = new Uint8ClampedArray(width * height * 4);
  for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) data.set(typeof colour === "function" ? colour(x, y) : colour, (y * width + x) * 4);
  return { data, width, height };
}
const pixel = ({ data, width }, x, y) => [...data.subarray((y * width + x) * 4, (y * width + x) * 4 + 4)];

test("difference of equal pictures is zero, opaque", () => {
  const a = picture(3, 2, (x, y) => [x * 40, y * 90, 200, 255]);
  const out = composePixels([a, picture(3, 2, (x, y) => [x * 40, y * 90, 200, 255])], "diff");
  for (let y = 0; y < 2; y++) for (let x = 0; x < 3; x++) assert.deepEqual(pixel(out, x, y), [0, 0, 0, 255]);
  // and per channel the absolute difference
  const d = composePixels([picture(1, 1, [10, 200, 30, 255]), picture(1, 1, [50, 20, 30, 128])], "diff");
  assert.deepEqual(pixel(d, 0, 0), [40, 180, 0, 255]);
});

test("onion skin at 0.5 averages A and B", () => {
  const out = composePixels([picture(2, 2, [0, 0, 0, 255]), picture(2, 2, [200, 100, 50, 255])], "onion", { onion: 0.5 });
  assert.deepEqual(pixel(out, 1, 1), [100, 50, 25, 255]);
  const quarter = composePixels([picture(1, 1, [0, 0, 0, 255]), picture(1, 1, [200, 100, 40, 255])], "onion", { onion: 0.25 });
  assert.deepEqual(pixel(quarter, 0, 0), [50, 25, 10, 255]);
});

test("a wipe at 0.25 takes A left of the divider and B's right 75 %", () => {
  const a = picture(8, 2, [255, 0, 0, 255]);
  const b = picture(8, 2, [0, 0, 255, 255]);
  const out = composePixels([a, b], "wipe", { wipe: 0.25 });
  assert.equal(out.width, 8);
  for (let x = 0; x < 8; x++) assert.deepEqual(pixel(out, x, 1), x < 2 ? [255, 0, 0, 255] : [0, 0, 255, 255]);
});

test("A/B flip shows the one shown", () => {
  const [a, b] = [picture(2, 1, [1, 2, 3, 255]), picture(2, 1, [4, 5, 6, 255])];
  assert.deepEqual(pixel(composePixels([a, b], "flip", { flipped: false }), 1, 0), [1, 2, 3, 255]);
  assert.deepEqual(pixel(composePixels([a, b], "flip", { flipped: true }), 1, 0), [4, 5, 6, 255]);
});

test("a channel shows as grey: a colour channel keeps the alpha, the alpha channel turns alpha into opaque grey", () => {
  const a = picture(1, 1, [12, 34, 56, 78]);
  assert.deepEqual(pixel(composePixels([a], "off", { channel: "a" }), 0, 0), [78, 78, 78, 255]);
  assert.deepEqual(pixel(composePixels([a], "off", { channel: "g" }), 0, 0), [34, 34, 34, 78]);
  assert.deepEqual(pixel(composePixels([a], "off", { channel: "rgb" }), 0, 0), [12, 34, 56, 78]);
});

test("side by side puts B right of A at A's height; one picture is itself, exactly", () => {
  const a = picture(2, 3, [10, 20, 30, 255]);
  const b = picture(4, 1, [40, 50, 60, 200]);
  const out = composePixels([a, b], "off");
  assert.deepEqual([out.width, out.height], [6, 3]);
  assert.deepEqual(pixel(out, 1, 2), [10, 20, 30, 255]);
  assert.deepEqual(pixel(out, 2, 0), [40, 50, 60, 200]);
  assert.deepEqual(pixel(out, 5, 0), [40, 50, 60, 200]);
  // below B, which is shorter than A, nothing
  assert.deepEqual(pixel(out, 3, 1), [0, 0, 0, 0]);
  const one = picture(3, 3, (x, y) => [x, y, x + y, 78]);
  assert.deepEqual([...composePixels([one], "off").data], [...one.data]);
});

test("the picture is scaled up by a whole number until its long side is at least 1400 px, never down", () => {
  assert.equal(shotScale(1400, 300), 1);
  assert.equal(shotScale(700, 500), 2);
  assert.equal(shotScale(500, 699), 3);
  assert.equal(shotScale(3000, 2000), 1);
});

test("the PNG holds the pixels exactly, alpha too", async () => {
  const pixels = picture(5, 3, (x, y) => [12 + x, 34 + y, 56, x === 0 ? 78 : x === 1 ? 1 : 255]);
  const png = Buffer.from(await (await encodePng(pixels)).arrayBuffer());
  const { data, info } = await sharp(png).raw().toBuffer({ resolveWithObject: true });
  assert.deepEqual([info.width, info.height, info.channels], [5, 3, 4]);
  assert.deepEqual([...data], [...pixels.data]);
});

test("a pin on a Screenshot's picture is a point of the picture of the panel under it", () => {
  const anchor = {
    screenshot: {
      image: [2000, 1000],
      panels: [
        { label: "A · v2", rect: [0, 0, 0.5, 1] },
        { label: "B · v1", rect: [0.5, 0, 0.5, 1] },
      ],
    },
  };
  // A shows its picture's [0.25, 0.25, 0.5, 0.5], B the whole of its own
  const parts = [
    { frame: [0, 0, 0.5, 1], part: [0.25, 0.25, 0.5, 0.5] },
    { frame: [0.5, 0, 0.5, 1], part: [0, 0, 1, 1] },
  ];
  assert.deepEqual(image.shotPin(anchor, parts, [500, 500]), { panel: 0, pin: { point: [0.5, 0.5] } });
  assert.deepEqual(image.shotPin(anchor, parts, [1500, 250]), { panel: 1, pin: { point: [0.5, 0.25] } });
  // stacked in Onion skin: the pin is on B, over A, and off B's picture (a picture of another shape) it has no hit
  const onion = { screenshot: { image: [1000, 1000], panels: [{ rect: [0, 0, 1, 1] }, { rect: [0, 0, 1, 1] }] } };
  const stacked = [
    { frame: [0, 0, 1, 1], part: [0, 0, 1, 1] },
    { frame: [0, 0.25, 1, 0.5], part: [0, 0, 1, 1] },
  ];
  assert.deepEqual(image.shotPin(onion, stacked, [500, 500]), { panel: 1, pin: { point: [0.5, 0.5] } });
  assert.deepEqual(image.shotPin(onion, stacked, [500, 100]), { panel: 1, pin: null });
  // a Screenshot without its parts (an agent's) has no hits
  assert.deepEqual(image.shotPin(anchor, undefined, [500, 500]), { panel: 0, pin: null });
});

// a panel's host showing `view` ([x, y, w, h] of its picture) of a picture `pixels` in a box of `box` CSS pixels, the
// picture placed in the box as OpenSeadragon places it (its width across the box's)
function host(pixels, view, box = [900, 600], file = { role: "image", name: "big.png" }) {
  const [x, y, w] = view;
  const scale = box[0] / (w * pixels[0]);
  return {
    file,
    pixels,
    box: { clientWidth: box[0], clientHeight: box[1] },
    handle: {
      getView: () => view,
      zoom: () => scale,
      imageToScreen: ([px, py]) => [(px - x) * pixels[0] * scale, (py - y) * pixels[1] * scale],
      screenToImage: ([sx, sy]) => [x + sx / scale / pixels[0], y + sy / scale / pixels[1]],
    },
  };
}
const panel = (view, label, version = 1) => ({ view, label, source: { asset: "sheet", version, role: view.file.role, name: view.file.name } });

test("a Screenshot's plan: at 1:1 or closer each panel's exact pixels, scaled up by a whole number to 1400 px", () => {
  // 1:1 on big.png: 900 × 600 pixels from (1000, 1800)
  const a = host([4096, 4096], [1000 / 4096, 1800 / 4096, 900 / 4096, 600 / 4096]);
  const plan = image.shotPlan([panel(a, "A · v1")], { panels: 1 }, { dpr: 1 });
  assert.deepEqual(plan.asks.map(({ px, long, size }) => ({ px, long, size })), [{ px: [1000, 1800, 900, 600], long: 0, size: [900, 600] }]);
  assert.deepEqual(plan.image, [1800, 1200]);
  assert.deepEqual(plan.places, [[0, 0, 1, 1]]);
  assert.deepEqual(plan.parts, [{ frame: [0, 0, 1, 1], part: [1000 / 4096, 1800 / 4096, 900 / 4096, 600 / 4096] }]);
});

test("a Screenshot's plan: zoomed out, each panel's part cut to the picture and asked at the long side wanted", () => {
  // the whole of big.png fitted in the box, with room round it
  const a = host([4096, 4096], [-0.25, 0, 1.5, 1]);
  const plan = image.shotPlan([panel(a, "A · v1")], { panels: 1 }, { dpr: 2 });
  assert.deepEqual(plan.asks.map(({ px, long, size }) => ({ px, long, size })), [{ px: [0, 0, 4096, 4096], long: 1800, size: [1800, 1800] }]);
  assert.deepEqual(plan.image, [1800, 1800]);
  assert.deepEqual(plan.parts[0].part, [0, 0, 1, 1]);
});

test("a Screenshot's plan: side by side at A's height; a wipe's panels each a side of the divider over one frame", () => {
  const a = host([4096, 4096], [0, 0, 1000 / 4096, 500 / 4096], [1000, 500]);
  const b = host([2048, 2048], [0, 0, 1000 / 4096, 500 / 4096], [1000, 500], { role: "image", name: "old.png" });
  const side = image.shotPlan([panel(a, "A · v2", 2), panel(b, "B · v1")], { panels: 2, cmp: "off" }, { dpr: 1 });
  // B's 500 × 250 pixels drawn at A's 500 px height
  assert.deepEqual(side.asks.map(({ px, long, size }) => ({ px, long, size })), [
    { px: [0, 0, 1000, 500], long: 0, size: [1000, 500] },
    { px: [0, 0, 500, 250], long: 0, size: [1000, 500] },
  ]);
  assert.deepEqual(side.image, [2000, 500]);
  assert.deepEqual(side.places, [
    [0, 0, 0.5, 1],
    [0.5, 0, 0.5, 1],
  ]);
  const wipe = image.shotPlan([panel(a, "A · v2", 2), panel(b, "B · v1")], { panels: 2, cmp: "wipe", wipe: "0.25" }, { dpr: 1 });
  assert.equal(wipe.mode, "wipe");
  assert.deepEqual(wipe.image, [2000, 1000]);
  assert.deepEqual(wipe.places, [
    [0, 0, 0.25, 1],
    [0.25, 0, 0.75, 1],
  ]);
  assert.deepEqual(
    wipe.parts.map((p) => p.frame),
    [
      [0, 0, 1, 1],
      [0, 0, 1, 1],
    ],
  );
  // B's part under A's, drawn over all of A's
  assert.deepEqual(wipe.asks[1].into, [0, 0, 1000, 500]);
});
