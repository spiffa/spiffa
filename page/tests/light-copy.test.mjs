// The file the 3D viewer loads for a version's file, the original or its light copy (src/viewer/light-copy.js,
// ui-spec.md section 18, "Light copy"):
//   node --test page/tests/light-copy.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

// api.js listens to the page's window and document for its drafts
globalThis.addEventListener = () => {};
globalThis.document = { addEventListener() {} };
const { fileToLoad, fileWord, isPicture } = await import("../src/viewer/light-copy.js");

const ORIGINAL = "a".repeat(64);
const COPY = "b".repeat(64);
const model = (view) => ({ role: "model", name: "figure.glb", hash: ORIGINAL, size: 256_400_000, ...(view && { view }) });
const done = { state: "done", hash: COPY, size: 31_000_000, error: "" };
const original = { url: `/api/blobs/${ORIGINAL}?name=figure.glb`, state: "original", originalSize: 256_400_000, error: null };
const copied = { url: `/api/blobs/${COPY}?name=figure.glb`, state: "copy", originalSize: 256_400_000, error: null };
const none = (state, error = null) => ({ url: null, state, originalSize: 256_400_000, error });

test("locally the original loads, whatever its copy's state", () => {
  for (const view of [undefined, done, { state: "queued" }, { state: "running" }, { state: "failed", error: "timed out" }]) {
    assert.deepEqual(fileToLoad(model(view), true), original);
  }
});

test("remotely a file without a light copy loads as it is", () => {
  assert.deepEqual(fileToLoad(model(), false), original);
  assert.deepEqual(fileToLoad(model(), null), original);
});

test("remotely a heavy file loads its done copy, and nothing while the copy is made or after it failed", () => {
  assert.deepEqual(fileToLoad(model(done), false), copied);
  assert.deepEqual(fileToLoad(model({ state: "queued", hash: "", size: 0, error: "" }), false), none("copy-pending"));
  assert.deepEqual(fileToLoad(model({ state: "running", hash: "", size: 0, error: "" }), false), none("copy-pending"));
  const failed = { state: "failed", hash: "", size: 0, error: "Draco-compressed GLBs are not supported" };
  assert.deepEqual(fileToLoad(model(failed), false), none("copy-failed", "Draco-compressed GLBs are not supported"));
});

test("Load original is the only way the original loads remotely", () => {
  for (const view of [done, { state: "queued" }, { state: "failed", error: "timed out" }]) {
    assert.deepEqual(fileToLoad(model(view), false, { original: true }), original);
  }
});

test("a heavy file waits while the listener is not known yet, unless its done copy is asked for", () => {
  assert.deepEqual(fileToLoad(model({ state: "queued" }), null), none("waiting"));
  assert.deepEqual(fileToLoad(model(done), null), none("waiting"));
  assert.deepEqual(fileToLoad(model(done), null, { copy: true }), copied);
});

test("copy=1 loads a done copy on any listener, and changes nothing while there is none", () => {
  assert.deepEqual(fileToLoad(model(done), true, { copy: true }), copied);
  assert.deepEqual(fileToLoad(model(done), false, { copy: true }), copied);
  assert.deepEqual(fileToLoad(model({ state: "queued" }), true, { copy: true }), original);
  assert.deepEqual(fileToLoad(model({ state: "queued" }), false, { copy: true }), none("copy-pending"));
  assert.deepEqual(fileToLoad(model(), false, { copy: true }), original);
});

test("a missing file loads nothing, on any listener, whatever is asked", () => {
  const missing = { role: "model", name: "figure.glb", hash: "", size: 0, missing: "not found when it was imported" };
  for (const local of [true, false, null]) {
    for (const options of [{}, { copy: true }, { original: true }]) {
      assert.deepEqual(fileToLoad(missing, local, options), { url: null, state: "missing", originalSize: 0, error: null });
    }
  }
});

test("a missing picture is no picture to load but a file with its card, named as a picture", () => {
  const png = { role: "image", name: "concept.png", mime: "image/png", hash: ORIGINAL, size: 1200 };
  const gone = { ...png, hash: "", size: 0, missing: "not found when it was imported" };
  assert.equal(isPicture(png), true);
  assert.equal(isPicture(gone), false);
  assert.equal(isPicture(null), false);
  const glb = { ...model(), mime: "model/gltf-binary" };
  assert.equal(isPicture(glb), false);
  assert.equal(fileToLoad(gone, true).state, "missing");
  assert.equal(fileWord(gone), "picture");
  assert.equal(fileWord(glb), "model file");
});
