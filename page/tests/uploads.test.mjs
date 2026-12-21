// How the owner's files go to Spiffa through tus (src/uploads.js, ui-spec.md section 35): the piece size locally and
// remotely, the one wording for a file over the server's uploadMax, which failures ask to pair again, and that an
// upload whose earlier uploads cannot be read fails instead of hanging:
//   node --test page/tests/uploads.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

globalThis.addEventListener = () => {};
globalThis.document = { visibilityState: "visible", addEventListener() {} };
const { bytes } = await import("../src/api.js");
const { planUpload, uploadFailure, uploadFile } = await import("../src/uploads.js");
const { Upload } = await import("tus-js-client");

const UPLOAD_MAX = 4000000000;
const LOCAL = { ok: true, local: true, uploadMax: UPLOAD_MAX };
// remote health says little, and never local: whether the remote address stays, as a quick tunnel's does not
const MOVING = { ok: true, uploadMax: UPLOAD_MAX, remote: { mode: "quick-tunnel", stable: false } };
const STABLE = { ok: true, uploadMax: UPLOAD_MAX, remote: { mode: "direct", stable: true } };

test("a file goes in 50 MiB pieces locally and 16 MiB pieces remotely", () => {
  assert.deepEqual(planUpload({ name: "a.png", size: 10 }, LOCAL), { chunkSize: 52428800 });
  for (const health of [MOVING, STABLE]) assert.deepEqual(planUpload({ name: "a.png", size: 10 }, health), { chunkSize: 16777216 });
});

test("a file of exactly uploadMax is taken, and an empty file too", () => {
  assert.deepEqual(planUpload({ name: "edge.bin", size: 1000 }, { local: true, uploadMax: 1000 }), { chunkSize: 52428800 });
  assert.deepEqual(planUpload({ name: "empty.txt", size: 0 }, MOVING), { chunkSize: 16777216 });
});

test("a file one byte over uploadMax is refused, sizes in bytes()' words", () => {
  const size = 134217729;
  const uploadMax = 134217728;
  assert.deepEqual(planUpload({ name: "big.bin", size }, { local: true, uploadMax }), {
    refuse: `big.bin is ${bytes(size)}; Spiffa takes files up to ${bytes(uploadMax)}`,
  });
});

test("with the default uploadMax a 5.2 GB file is refused in the ui-spec's words", () => {
  assert.deepEqual(planUpload({ name: "big.mov", size: 5200000000 }, MOVING), { refuse: "big.mov is 5.2 GB; Spiffa takes files up to 4.0 GB" });
});

// a tus-js-client error after its request: with the answer's status, or with no answer (status 0)
const failed = (status) => ({ originalRequest: {}, originalResponse: status ? { getStatus: () => status } : null });

test("a 401 asks to pair again, wherever the page is", () => {
  for (const health of [LOCAL, MOVING, STABLE]) assert.equal(uploadFailure(failed(401), health), "pair-again");
});

test("no answer or an edge's 5xx after the retries asks to pair again where the remote address moves, and fails where it stays and locally", () => {
  for (const status of [0, 502, 503, 504, 520, 524, 530]) {
    assert.equal(uploadFailure(failed(status), MOVING), "pair-again", `status ${status} on a quick tunnel`);
    assert.equal(uploadFailure(failed(status), STABLE), "failed", `status ${status} at a stable address`);
    assert.equal(uploadFailure(failed(status), LOCAL), "failed", `status ${status} locally`);
  }
});

test("a refusal fails, locally and remotely", () => {
  for (const status of [403, 409, 413]) {
    assert.equal(uploadFailure(failed(status), MOVING), "failed", `status ${status} remotely`);
    assert.equal(uploadFailure(failed(status), LOCAL), "failed", `status ${status} locally`);
  }
});

test("Spiffa's own 500 and other 5xx fail, locally and remotely: pairing again would not mend them", () => {
  for (const status of [500, 501, 505, 507, 531]) {
    assert.equal(uploadFailure(failed(status), MOVING), "failed", `status ${status} remotely`);
    assert.equal(uploadFailure(failed(status), LOCAL), "failed", `status ${status} locally`);
  }
});

test("an upload whose earlier uploads cannot be read fails with that error, not hangs", async (t) => {
  const broken = new Error("the URL storage is broken");
  t.mock.method(Upload.prototype, "findPreviousUploads", () => Promise.reject(broken));
  const start = t.mock.method(Upload.prototype, "start", () => {});
  const states = [];
  await assert.rejects(
    uploadFile({ name: "a.bin", size: 10 }, { health: LOCAL, onState: (s) => states.push(s), signal: new AbortController().signal }),
    (error) => error === broken,
  );
  assert.deepEqual(states, ["uploading"]);
  assert.equal(start.mock.callCount(), 0);
});
