// What the 2D viewer loads of a picture file (source.js, ui-spec.md section 29 States, the remote rule): the File
// Select lists only pictures the browser draws or the server tiles, and a picture without tiles loads whole only when
// it is small, or locally; remotely a large one, or one the browser cannot draw, never loads:
//   node --test page/tests/image-source.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

// api.js listens to the page's window and document for its drafts
globalThis.addEventListener = () => {};
globalThis.document = { addEventListener() {} };
const { pictureSource } = await import("../src/image/source.js");
const { picturesOf } = await import("../src/image/pictures.js");

const MB = 1 << 20;
const file = (over) => ({ role: "image", name: "a.png", hash: "h1", mime: "image/png", size: 100_000, meta: { pixels: [800, 600] }, ...over });

test("the File Select lists PNG, JPEG, GIF, WebP, AVIF, SVG and TIFF pictures, never a KTX2 texture", () => {
  const version = {
    files: [
      file({ name: "a.png" }),
      file({ role: "texture:base", name: "base.ktx2", mime: "image/ktx2" }),
      file({ role: "variant:b", name: "b.jpg", mime: "image/jpeg" }),
      file({ role: "reference", name: "c.svg", mime: "image/svg+xml" }),
      file({ role: "render:front", name: "d.tif", mime: "image/tiff" }),
      file({ role: "texture:n", name: "e.webp", mime: "image/webp" }),
      file({ role: "model", name: "m.glb", mime: "model/gltf-binary" }),
    ],
  };
  assert.deepEqual(
    picturesOf(version).map((f) => f.name),
    ["a.png", "b.jpg", "c.svg", "d.tif", "e.webp"],
  );
});

test("a small picture without tiles loads whole remotely and locally", () => {
  for (const local of [true, false, null]) {
    assert.deepEqual(pictureSource(file(), { local }), { type: "image", url: "/api/blobs/h1?name=a.png" });
  }
});

test("a picture without tiles over 4 MB, or over 2048 px on its long side, never loads remotely", () => {
  for (const over of [{ size: 4 * MB + 1 }, { meta: { pixels: [4096, 4096] } }, { meta: { pixels: [100, 2049] } }]) {
    for (const local of [false, null]) {
      const source = pictureSource(file(over), { local });
      assert.equal(source.type, "large", JSON.stringify({ over, local }));
      assert.equal(source.original, null);
      assert.equal(source.url, undefined);
    }
    assert.equal(pictureSource(file(over), { local: true }).type, "image", "locally it loads whole");
  }
  // at the bounds it is small
  assert.equal(pictureSource(file({ size: 4 * MB, meta: { pixels: [2048, 2048] } }), { local: false }).type, "image");
});

test("a picture the browser cannot draw and the server gave no tiles never loads, remotely or locally", () => {
  for (const over of [
    { role: "texture:base", name: "base.ktx2", mime: "image/ktx2", size: 22 * MB, meta: {} },
    { name: "small.tif", mime: "image/tiff", size: 30_000 },
  ]) {
    for (const local of [true, false, null]) {
      const source = pictureSource(file(over), { local });
      assert.equal(source.type, "unsupported", JSON.stringify({ over, local }));
      assert.equal(source.original, null);
      assert.equal(source.url, undefined);
    }
  }
});

test("tiles: done loads them, pending and failed offer the original locally only", () => {
  const tiled = (state) => file({ size: 19 * MB, meta: { pixels: [8000, 6000] }, tiles: { state, hash: "z1", thumb: "t1", error: "bad" } });
  assert.deepEqual(pictureSource(tiled("done"), { local: false }), { type: "dzi", url: "/api/tiles/z1/image.dzi" });
  assert.deepEqual(pictureSource(tiled("running"), { local: false }), { type: "pending", thumb: "/api/blobs/t1", original: null });
  assert.deepEqual(pictureSource(tiled("failed"), { local: true }), {
    type: "failed",
    thumb: "/api/blobs/t1",
    original: { url: "/api/blobs/h1?name=a.png", size: 19 * MB },
    error: "bad",
  });
  // a TIFF with tiles is shown from them
  assert.equal(pictureSource({ ...tiled("done"), mime: "image/tiff" }, { local: false }).type, "dzi");
});

test("a phone photo turned by its EXIF orientation never loads its original: browsers turn it or not by its type", () => {
  const turned = { mime: "image/webp", name: "photo.webp", meta: { pixels: [3000, 4000], orientation: 6 } };
  for (const state of ["queued", "running", "failed"]) {
    for (const local of [true, false, null]) {
      const source = pictureSource(file({ ...turned, tiles: { state, thumb: "t1" } }), { local });
      assert.equal(source.original, null, JSON.stringify({ state, local }));
      assert.equal(source.thumb, "/api/blobs/t1");
    }
  }
  // upright already (orientation 1): it is still offered locally
  const upright = pictureSource(file({ meta: { pixels: [3000, 4000], orientation: 1 }, tiles: { state: "queued" } }), { local: true });
  assert.notEqual(upright.original, null);
  // its tiles, upright, once they are made
  assert.deepEqual(pictureSource(file({ ...turned, tiles: { state: "done", hash: "z1" } }), { local: true }), { type: "dzi", url: "/api/tiles/z1/image.dzi" });
});
