// A sound note's Play in Conversation (src/conversation/AudioCard.jsx watchNoteSound): the address of the note's file,
// read from its version, and read again while the read failed or the light copy is being made:
//   node --test page/tests/audio-card.test.mjs
// AudioCard.jsx is bundled with esbuild, as node reads no JSX, its api.js a stand-in whose answers each test gives
// (globalThis.answers, one per read, in order) and its other modules stood in for by nothing.
import assert from "node:assert/strict";
import { test } from "node:test";
import { build } from "esbuild";

const SRC = new URL("../src/", import.meta.url).pathname;

async function card() {
  const stand = {
    name: "stand-ins",
    setup(b) {
      b.onResolve({ filter: /^@heroui\/react$|\/(Chrome|Thread|ImageCard|ClipPreview)\.jsx$/ }, ({ path }) => ({ path, namespace: "nothing" }));
      b.onLoad({ filter: /.*/, namespace: "nothing" }, () => ({
        contents: "export const Chip = null, Skeleton = null, useLocal = null, OutdatedChip = null, usePreview = null; export default null;",
        loader: "js",
      }));
      b.onResolve({ filter: /\/api\.js$/ }, () => ({ path: "api", namespace: "api" }));
      b.onLoad({ filter: /.*/, namespace: "api" }, () => ({
        contents: `
          export const PENDING_POLL = 5000;
          export const blobUrl = (hash, name) => "/api/blobs/" + hash + (name ? "?name=" + name : "");
          export const mediaOf = (mime) => mime.split("/")[0];
          export const forGood = (e) => e.status >= 400 && e.status < 500 && e.status !== 408 && e.status !== 429;
          export const api = (method, path) => {
            globalThis.reads.push(path);
            const next = globalThis.answers.shift();
            return next instanceof Error ? Promise.reject(next) : Promise.resolve(next);
          };`,
        loader: "js",
      }));
    },
  };
  const { outputFiles } = await build({
    entryPoints: [`${SRC}conversation/AudioCard.jsx`],
    bundle: true,
    write: false,
    format: "esm",
    jsx: "automatic",
    logLevel: "silent",
    plugins: [stand],
  });
  return import(`data:text/javascript;base64,${Buffer.from(`${outputFiles[0].text}\n// ${Math.random()}`).toString("base64")}`);
}

const fail = (status) => Object.assign(new Error("no"), { status });
// a version with the note's file, near.wav of role mix:a, its light copy in `view` state
const versionWith = (view) => ({ files: [{ role: "mix:a", name: "near.wav", mime: "audio/wav", hash: "orig", size: 10, view }] });
const thread = { asset: "room-01", version: 1, fileRole: "mix:a", anchor: { name: "near.wav" } };
const settle = async () => {
  for (let i = 0; i < 5; i++) await Promise.resolve();
};

// watch the note's sound on the listener `local` (false: remotely), its answers given; answers the urls seen
async function watching(local, answers) {
  const { watchNoteSound } = await card();
  globalThis.reads = [];
  globalThis.answers = answers;
  const urls = [];
  const stop = watchNoteSound(thread, local, (url) => urls.push(url));
  await settle();
  return { urls, stop };
}

test("a read that failed is read again a while later, and Play shows once it answers", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { urls, stop } = await watching(true, [fail(503), versionWith(undefined)]);
  assert.deepEqual(urls, [null]);
  t.mock.timers.tick(5000);
  await settle();
  assert.deepEqual(urls, [null, "/api/blobs/orig?name=near.wav"]);
  assert.equal(globalThis.reads.length, 2);
  stop();
});

test("a version that is not there is not read again", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { urls, stop } = await watching(true, [fail(404)]);
  t.mock.timers.tick(20_000);
  await settle();
  assert.deepEqual(urls, [null]);
  assert.equal(globalThis.reads.length, 1);
  stop();
});

test("remotely, a light copy being made is read again until it is made, then Play plays the copy", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { urls, stop } = await watching(false, [
    versionWith({ state: "running" }),
    versionWith({ state: "running" }),
    versionWith({ state: "done", hash: "copy" }),
  ]);
  assert.deepEqual(urls, [null]);
  t.mock.timers.tick(5000);
  await settle();
  t.mock.timers.tick(5000);
  await settle();
  assert.deepEqual(urls, [null, null, "/api/blobs/copy?name=near.wav"]);
  // once it plays, the version is not read again
  t.mock.timers.tick(20_000);
  await settle();
  assert.equal(globalThis.reads.length, 3);
  stop();
});

test("a watch stopped reads no more", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { stop } = await watching(false, [versionWith({ state: "running" })]);
  stop();
  t.mock.timers.tick(20_000);
  await settle();
  assert.equal(globalThis.reads.length, 1);
});
