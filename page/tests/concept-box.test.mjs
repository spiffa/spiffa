// The concept picture's figure box and the pictures a linked concept gives (ui-spec.md section 26,
// src/viewer/concept.js):
//   node --test page/tests/concept-box.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { fixtures, sharp } from "./harness.mjs";

// api.js listens for the page leaving; fetch answers the versions asked for
globalThis.addEventListener = () => {};
globalThis.document = { addEventListener() {} };
const VERSIONS = {};
globalThis.fetch = async (url) => {
  const body = VERSIONS[url];
  return { ok: Boolean(body), status: body ? 200 : 404, headers: new Headers({ "content-type": "application/json" }), text: async () => JSON.stringify(body ?? { error: "not found" }) };
};
const { conceptPictures, figureBox } = await import("../src/viewer/concept.js");

const pixelsOf = async (png) => {
  const { data, info } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  return [new Uint8ClampedArray(data.buffer, data.byteOffset, data.length), info.width, info.height];
};
const near = (box, expected) => box && box.every((v, i) => Math.abs(v - expected[i]) <= 1);

test("the fixture concept_front.png's figure stands in [156, 150, 356, 950]; its mirrored back in the same box", async () => {
  for (const name of ["concept_front.png", "concept_back.png"]) {
    const box = figureBox(...(await pixelsOf(readFileSync(join(fixtures(), name)))));
    assert.ok(near(box, [156, 150, 356, 950]), `${name}: ${JSON.stringify(box)}`);
  }
});

test("a transparent picture's figure is what is not clear, whatever the corners' colour", () => {
  const [width, height] = [100, 200];
  const rgba = new Uint8ClampedArray(width * height * 4);
  // clear white everywhere (alpha 8), then an opaque white figure from (30, 20) to (70, 180): the corners' colour
  for (let i = 0; i < rgba.length; i += 4) rgba.set([255, 255, 255, 8], i);
  for (let y = 20; y < 180; y++) for (let x = 30; x < 70; x++) rgba.set([255, 255, 255, 255], (y * width + x) * 4);
  assert.equal(figureBox(rgba, width, height), null, "an opaque figure in the corners' colour is ground");
  // the figure in its own colour
  for (let y = 20; y < 180; y++) for (let x = 30; x < 70; x++) rgba.set([90, 60, 30, 255], (y * width + x) * 4);
  assert.deepEqual(figureBox(rgba, width, height), [30, 20, 70, 180]);
});

test("a blank picture, or one whose figure is under 1 % of its pixels, has no box", () => {
  const [width, height] = [100, 100];
  const rgba = new Uint8ClampedArray(width * height * 4).fill(200);
  assert.equal(figureBox(rgba, width, height), null);
  // 99 pixels of 10,000
  for (let x = 0; x < 99; x++) rgba.set([0, 0, 0, 255], (50 * width + x) * 4);
  assert.equal(figureBox(rgba, width, height), null);
  rgba.set([0, 0, 0, 255], (51 * width) * 4);
  assert.deepEqual(figureBox(rgba, width, height), [0, 50, 99, 52]);
});

test("conceptPictures: the first image asset's newest non-draft version; the first front and the first back by name", async () => {
  const file = (name, hash, mime = "image/png") => ({ name, hash, mime });
  VERSIONS["/api/assets/concept/-/versions/2"] = {
    files: [file("notes.txt", "t0", "text/plain"), file("concept_front.png", "f1"), file("hero_front.png", "f2"), file("hero_back.png", "b1"), file("d1_front.png", "f3")],
  };
  const linked = [
    { slug: "other-model", kind: "model", versions: [{ number: 1, draft: false }] },
    { slug: "concept", kind: "image", versions: [{ number: 3, draft: true }, { number: 2, draft: false }, { number: 1, draft: false }] },
  ];
  assert.deepEqual(await conceptPictures(linked), { front: "/api/blobs/f1", back: "/api/blobs/b1" });

  VERSIONS["/api/assets/plain/-/versions/1"] = { files: [file("sheet.png", "p1"), file("back.png", "p2")] };
  assert.deepEqual(await conceptPictures([{ slug: "plain", kind: "image", versions: [{ number: 1, draft: false }] }]), { front: "/api/blobs/p1" });
  assert.deepEqual(await conceptPictures([{ slug: "drafts", kind: "image", versions: [{ number: 1, draft: true }] }]), {});
  assert.deepEqual(await conceptPictures([]), {});
});
