// detect(): what Spiffa finds in a profile module, by export names only, calling nothing. Each fixture in
// tests/profiles/ is a recorded shape that must keep being detected as it is today: every folder there has an entry in
// EXPECTED.
import assert from "node:assert/strict";
import { readdirSync } from "node:fs";
import { test } from "node:test";
import { HOOKS, PROBE_SIZE, WORDS, clippingProbe, cutShares, cutSide, describe, detect, hookStates, planFor, runProbes } from "../src/render/detect.js";

// The instance fixture makes its renderer when it is imported, which needs a document to make its canvas from: a
// stand-in with what three's createCanvasElement touches.
globalThis.document ??= { createElementNS: () => ({ style: {}, width: 300, height: 150 }) };

const fixture = (name) => import(`./profiles/${name}/index.js`);
// the keys detect found, the rest being null
const foundKeys = ({ found }) => Object.keys(found).filter((k) => found[k] !== null).sort();

const EXPECTED = {
  "factory-min": { usable: true, keys: ["factory", "revision", "three"], revision: "187" },
  "factory-classic": { usable: true, keys: ["factory", "revision", "three"], revision: "187" },
  instance: { usable: true, keys: ["instance", "revision", "three"], revision: "187" },
  pixels: { usable: true, keys: ["pixels", "revision", "three"], revision: "187" },
  "no-three": { usable: true, keys: ["factory", "revision"], revision: "187" },
  "other-revision": { usable: true, keys: ["factory", "revision", "three"], revision: "186" },
  fake: { usable: true, keys: ["factory", "frame", "lod", "materials", "meta", "pose", "revision", "ruled", "schema", "settings", "stage", "stand", "three"], revision: "187" },
  grain: { usable: true, keys: ["factory", "frame", "revision", "settings", "three"], revision: "187" },
  worker: { usable: true, keys: ["factory", "revision", "three"], revision: "187" },
  "gpu-error": { usable: true, keys: ["factory", "revision", "stage", "three"], revision: "187" },
  // usable only through the export map (its own test, below)
  "default-export": { usable: false, keys: ["revision", "three"], revision: "187" },
};

const FIXTURES = readdirSync(new URL("./profiles/", import.meta.url), { withFileTypes: true })
  .filter((entry) => entry.isDirectory())
  .map((entry) => entry.name);

test("every fixture in tests/profiles/ has its expected table here", () => {
  assert.deepEqual(FIXTURES.filter((name) => !EXPECTED[name]), []);
});

for (const name of FIXTURES) {
  const want = EXPECTED[name] ?? { keys: [] };
  test(`${name}: ${want.keys.join(", ")}`, async () => {
    const mod = await fixture(name);
    const got = detect(mod);
    assert.equal(got.usable, want.usable);
    assert.deepEqual(foundKeys(got), want.keys);
    assert.equal(got.found.revision, want.revision);
    if (got.found.three) assert.equal(got.found.three, mod.THREE);
  });
}

test("fake-profile-older, an older build's stand-in, is the fake profile without its stand and ruled shapes", async () => {
  const fake = detect(await fixture("fake"));
  const older = detect(await import("./fixtures/fake-profile-older/index.js"));
  assert.deepEqual(foundKeys(older), EXPECTED.fake.keys.filter((key) => key !== "stand" && key !== "ruled"));
  assert.equal(older.found.pose, fake.found.pose);
});

test("ruledMorphs is found as a list of names or a function, else not", () => {
  const ruled = (ruledMorphs) => detect({ render() {}, ruledMorphs }).found.ruled;
  assert.deepEqual(ruled(["Grip.L", "Grip.R"]), ["Grip.L", "Grip.R"]);
  const named = () => ["Grip.L"];
  assert.equal(ruled(named), named);
  for (const notOne of [[1, 2], "Grip.L", { "Grip.L": true }, null]) assert.equal(ruled(notOne), null);
});

test("the hooks a panel uses, as spiffaViewer.info() reports them: the profile's, Spiffa's own in place of one it lacks, or off", async () => {
  const { found } = detect(await fixture("fake"));
  const fake = hookStates(found, { drawsIn: "profile", probes: {} });
  assert.deepEqual(Object.keys(fake), HOOKS.map(([key]) => key));
  assert.equal(fake.stand, "profile");
  assert.equal(fake.ruled, "profile");
  assert.equal(fake.factory, "profile");
  assert.equal(fake.instance, "off");
  // a hook a module lacks is Spiffa's own where Spiffa has one, else off
  const older = hookStates(detect(await import("./fixtures/fake-profile-older/index.js")).found, { drawsIn: "profile", probes: {} });
  assert.equal(older.stand, "off");
  assert.equal(older.ruled, "off");
  const plain = hookStates(detect({ createRenderer() {} }).found, { drawsIn: "profile", probes: {} });
  assert.deepEqual([plain.stage, plain.frame, plain.materials, plain.pose, plain.capture, plain.lod], ["spiffa", "spiffa", "spiffa", "spiffa", "spiffa", "off"]);
  // a capture the probe failed is Spiffa's readback; a panel that draws in Three.js uses none of the module's hooks
  const captures = detect({ createRenderer() {}, capture() {} }).found;
  assert.equal(hookStates(captures, { drawsIn: "profile", probes: {} }).capture, "profile");
  assert.equal(hookStates(captures, { drawsIn: "profile", probes: { capture: { ok: false } } }).capture, "spiffa");
  const three = hookStates(found, { drawsIn: "three" });
  assert.ok(Object.values(three).every((v) => v !== "profile"));
  assert.deepEqual(hookStates(null, { drawsIn: "three" }), three);
});

test("default-export is unusable alone and usable when the export map names it createRenderer", async () => {
  const mod = await fixture("default-export");
  const alone = detect(mod);
  assert.equal(alone.usable, false);
  assert.equal(alone.why, "No createRenderer, renderer or render export in this module");
  const mapped = detect(mod, { createRenderer: "default" });
  assert.equal(mapped.usable, true);
  assert.equal(mapped.found.factory, mod.default);
  assert.deepEqual(foundKeys(mapped), ["factory", "revision", "three"]);
});

test("a module with none of the three drawing exports is unusable, with its words", () => {
  const got = detect({ setupScene() {}, THREE: { REVISION: "187", Scene: class {} }, default: () => {} });
  assert.deepEqual([got.usable, got.why], [false, "No createRenderer, renderer or render export in this module"]);
  assert.equal(typeof got.found.stage, "function");
});

test("detection calls nothing: a factory that throws when called is still found", () => {
  let called = 0;
  const createRenderer = () => {
    called++;
    throw new Error("no device here");
  };
  const got = detect({ createRenderer, renderFrame() {}, settings: { tint: "none" } });
  assert.equal(got.usable, true);
  assert.equal(got.found.factory, createRenderer);
  assert.equal(called, 0);
});

test("a renderer export without three's flags is found by render, setSize and domElement", () => {
  const renderer = { render() {}, setSize() {}, domElement: {} };
  assert.equal(detect({ renderer }).found.instance, renderer);
  for (const notOne of [{ render() {}, setSize() {} }, "renderer", null]) {
    assert.equal(detect({ renderer: notOne }).found.instance, null);
  }
});

test("every optional hook is found by its name, and the export map renames them", () => {
  const hooks = {
    createRenderer() {},
    setupScene() {},
    renderFrame() {},
    prepareModel() {},
    settings: { a: 1 },
    settingsSchema: { type: "object" },
    poseModel() {},
    ruledMorphs: ["Grip.L"],
    createStand() {},
    pickLod() {},
    capture() {},
    meta: { title: "Mine" },
  };
  assert.deepEqual(foundKeys(detect(hooks)), ["capture", "factory", "frame", "lod", "materials", "meta", "pose", "ruled", "schema", "settings", "stage", "stand"]);
  const renamed = detect({ makeIt() {}, buildStage() {}, setupScene: "not this" }, { createRenderer: "makeIt", setupScene: "buildStage" });
  assert.deepEqual(foundKeys(renamed), ["factory", "stage"]);
});

test("a namespace counts as three only with REVISION and Scene, under THREE or three", () => {
  const three = { REVISION: "185", Scene: class {} };
  assert.equal(detect({ render() {}, three }).found.three, three);
  assert.equal(detect({ render() {}, THREE: { REVISION: "187" } }).found.three, null);
});

test("the frame probe runs before the draw probe, and the look gets its answer", async () => {
  const calls = [];
  const renderer = { isWebGPURenderer: true, render() {}, setSize() {}, domElement: {} };
  const pixels = (v) => new Uint8Array(16).fill(v);
  const probes = await runProbes(
    { factory() {}, frame() {} },
    {
      renderer,
      // renderFrame left the output target blank: it draws the canvas whatever it is given
      frameReadings: async () => {
        calls.push("frame");
        return { canvas: pixels(200), target: pixels(0) };
      },
      look: async (withModels, frame) => {
        calls.push(`look ${withModels} ${frame.ok}`);
        return pixels(withModels ? 200 : 0);
      },
    },
  );
  assert.deepEqual(calls, ["frame", "look true false", "look false false", "look false false"]);
  assert.deepEqual(probes.frame, { ok: false, words: WORDS.frame });
  assert.deepEqual(probes.draw, { ok: true, words: null });
});

test("after a failed frame probe, a look that throws or leaves the picture as it was fails the draw probe", async () => {
  const renderer = { isWebGPURenderer: true, render() {}, setSize() {}, domElement: {} };
  const failed = async () => {
    throw new Error("the post pass did not compile");
  };
  // the panel's look draws renderFrame on its canvas once the frame probe failed: it throws, or draws nothing
  const warned = quietly();
  try {
    for (const [look, error] of [
      [failed, "the post pass did not compile"],
      [async () => new Uint8Array(16), undefined],
    ]) {
      const probes = await runProbes({ factory() {}, frame() {} }, { renderer, frameReadings: failed, look });
      assert.deepEqual(probes.frame, { ok: false, words: WORDS.frame, error: "the post pass did not compile" });
      assert.deepEqual(probes.draw, error ? { ok: false, words: WORDS.draw, error } : { ok: false, words: WORDS.draw });
    }
  } finally {
    warned.restore();
  }
});

// console.warn held for a test: what it was called with, one line per call
function quietly() {
  const warn = console.warn;
  const lines = [];
  console.warn = (...args) => lines.push(args.join(" "));
  return { lines, restore: () => (console.warn = warn) };
}

test("a probe that throws answers its words and the error, and warns of it: Spiffa's own errors are not hidden as the profile's", async () => {
  const renderer = { isWebGPURenderer: true, render() {}, setSize() {}, domElement: {} };
  const pixels = (v) => new Uint8Array(16).fill(v);
  const warned = quietly();
  let probes;
  try {
    probes = await runProbes(
      { factory() {} },
      {
        renderer,
        look: async (withModels) => pixels(withModels ? 200 : 0),
        cut: {
          column: 1,
          read: async () => {
            throw new TypeError("Cannot read properties of undefined (reading 'center')");
          },
        },
      },
    );
  } finally {
    warned.restore();
  }
  assert.deepEqual(probes.clipping, { ok: false, words: WORDS.clipping, error: "Cannot read properties of undefined (reading 'center')" });
  assert.deepEqual(warned.lines, ["Spiffa's clipping probe threw: Cannot read properties of undefined (reading 'center')"]);
});

test("how a profile draws: rehomed into its THREE at any revision; Spiffa's objects as they are on r187 alone; else Three.js with words", () => {
  const module = {};
  const three = (REVISION) => ({ REVISION, Scene: class {} });
  const plan = (found) => {
    const { drawsIn, rehomed = false, words } = planFor({ module, found: { factory() {}, three: null, ...found } });
    return { drawsIn, rehomed, words };
  };
  assert.deepEqual(plan({ three: three("186"), revision: "186" }), { drawsIn: "profile", rehomed: true, words: [] });
  assert.deepEqual(plan({ revision: "187" }), { drawsIn: "profile", rehomed: false, words: [] });
  assert.deepEqual(plan({ revision: "186" }), { drawsIn: "three", rehomed: false, words: [WORDS.revision("186")] });
  assert.deepEqual(plan({ revision: null }), { drawsIn: "three", rehomed: false, words: [WORDS.unknownRevision] });
  assert.equal(WORDS.revision("186"), "Spiffa has three r187; this profile uses r186: export its THREE to use it");
  assert.equal(WORDS.unknownRevision, "Spiffa has three r187 and cannot tell which three this profile uses: export its THREE to use it");
  // a module Spiffa could not load or use draws in Three.js with why
  assert.deepEqual(planFor({ found: null, why: WORDS.notLoaded("no such file") }), { drawsIn: "three", words: ["This profile could not be loaded: no such file"] });
});

test("a pixels-only module's picture is its look: its frame and its captures are its pictures, a capture export or not", () => {
  const THREE = { REVISION: "187", Scene: class {} };
  for (const hooks of [{}, { capture() {} }, { renderFrame() {} }]) {
    const rows = describe(detect({ render() {}, THREE, ...hooks }).found, { probes: {}, drawsIn: "profile", rehomed: true, revision: "187" });
    const words = (key) => rows.find((row) => row.key === key).words;
    assert.equal(words("frame"), "Frame: the profile's pictures (render)");
    assert.equal(words("capture"), "Capture: the profile's pictures (render)");
    // and it keeps its render call to itself: the kit's layers are off
    assert.equal(words("layers"), `Ghost and wireframe over the look: off (${WORDS.pictures})`);
  }
  const factory = describe(detect({ createRenderer() {} }).found, { probes: {}, drawsIn: "profile", revision: "187" });
  assert.equal(factory.find((row) => row.key === "frame").words, "Frame: the plain render");
  assert.equal(factory.find((row) => row.key === "capture").words, "Capture: Spiffa's readback, post pass not in captures");
});

test("the capture probe runs for a renderer the panel borrowed, never for pictures: readback never calls their capture", async () => {
  let called = 0;
  const capture = async () => {
    called++;
    return { width: 1, height: 1 };
  };
  const look = async (withModels) => new Uint8Array(16).fill(withModels ? 200 : 0);
  const pictures = await runProbes({ pixels() {}, capture() {} }, { renderer: null, look, capture });
  assert.deepEqual([pictures.capture, called], [{ ok: null, words: null }, 0]);
  const renderer = { isWebGPURenderer: true, render() {}, setSize() {}, domElement: {} };
  const borrowed = await runProbes({ factory() {}, capture() {} }, { renderer, look, cut: null, capture });
  assert.deepEqual([borrowed.capture, called], [{ ok: false, words: WORDS.capture }, 1]);
});

// ---- The clipping probe: three readings of one row of PROBE_SIZE.width pixels, the model on the given columns

const BACKGROUND = [0, 0, 0, 0];
const MODEL = [200, 180, 160, 255];
// a row of pixels: `colour(x)` for each column x
const row = (colour) => new Uint8Array(Array.from({ length: PROBE_SIZE.width }, (_, x) => colour(x)).flat());
// the model across columns 8-55, the cut line at the middle
const COLUMN = PROBE_SIZE.width / 2;
const whole = row((x) => (x >= 8 && x < 56 ? MODEL : BACKGROUND));
const empty = row(() => BACKGROUND);

test("the clipping probe's shares: the cut side's model pixels that show the frame without the model, the other side's that still show it", () => {
  // honoured: left of the line the frame without the model, right of it the model
  const honoured = row((x) => (x >= COLUMN && x < 56 ? MODEL : BACKGROUND));
  assert.deepEqual(cutShares({ whole, empty, cut: honoured }, COLUMN, -1), { cleared: 1, kept: 1 });
  // ignored: the model on both sides
  assert.deepEqual(cutShares({ whole, empty, cut: whole }, COLUMN, -1), { cleared: 0, kept: 1 });
  // a pixel goes to whichever frame it is nearer: grain on the model leaves it the model's
  const grained = row((x) => (x >= COLUMN && x < 56 ? MODEL.map((v, c) => (c < 3 ? v - 40 : v)) : BACKGROUND));
  assert.deepEqual(cutShares({ whole, empty, cut: grained }, COLUMN, -1), { cleared: 1, kept: 1 });
  // the columns next to the line are left out (antialiasing blends both sides there)
  const blended = row((x) => (x >= COLUMN - 1 && x < 56 ? MODEL : BACKGROUND));
  assert.deepEqual(cutShares({ whole, empty, cut: blended }, COLUMN, -1), { cleared: 1, kept: 1 });
  // a side without any of the model's pixels has no share
  assert.deepEqual(cutShares({ whole, empty, cut: whole }, 4, -1), { cleared: null, kept: 1 });
});

test("the clipping probe cuts away the side with more of the model", () => {
  const right = row((x) => (x >= 20 && x < 60 ? MODEL : BACKGROUND));
  assert.equal(cutSide(whole, empty, COLUMN), -1);
  assert.equal(cutSide(right, empty, COLUMN), 1);
});

test("the clipping probe: a look that clears the cut side passes, one that ignores the cut fails with its words, and it runs after the draw probe", async () => {
  const renderer = { isWebGPURenderer: true, render() {}, setSize() {}, domElement: {} };
  for (const [what, cutOf, ok] of [
    ["honours", (side) => row((x) => (Math.sign(x + 0.5 - COLUMN) === side || x < 8 || x >= 56 ? BACKGROUND : MODEL)), true],
    ["ignores", () => whole, false],
  ]) {
    const calls = [];
    const probes = await runProbes(
      { factory() {} },
      {
        renderer,
        look: async (withModels) => {
          calls.push(`look ${withModels}`);
          return withModels ? whole : empty;
        },
        cut: {
          column: COLUMN,
          read: async (side, frame) => {
            calls.push(`cut ${side} ${frame.ok}`);
            return cutOf(side);
          },
        },
      },
    );
    assert.deepEqual(calls, ["look true", "look false", "look false", "cut -1 null"], what);
    assert.deepEqual(probes.clipping, ok ? { ok: true, words: null } : { ok: false, words: WORDS.clipping }, what);
  }
});

test("a clipping probe that cannot measure (no model pixel outside the line's band) cannot tell: ok null, and it probes again on new readings", async () => {
  const renderer = { isWebGPURenderer: true, render() {}, setSize() {}, domElement: {} };
  // a thin model, seen edge-on: its only pixels lie within CUT_EDGE of the line
  const thin = row((x) => (x >= COLUMN - 1 && x <= COLUMN ? MODEL : BACKGROUND));
  assert.deepEqual(cutShares({ whole: thin, empty, cut: empty }, COLUMN, -1), { cleared: null, kept: null });
  // a look that honours the cut: the side cut away shows the background, the other side the model
  const ctx = (model) => ({
    renderer,
    look: async (withModels) => (withModels ? model : empty),
    cut: { column: COLUMN, read: async (side) => row((x) => (Math.sign(x + 0.5 - COLUMN) === side ? BACKGROUND : [...model.subarray(x * 4, x * 4 + 4)])) },
  });
  const probes = await runProbes({ factory() {} }, ctx(thin));
  assert.deepEqual([probes.draw.ok, probes.clipping], [true, { ok: null, words: null }]);
  // the next model gives it something to measure
  assert.deepEqual(await clippingProbe(ctx(whole), probes.frame), { ok: true, words: null });
  assert.deepEqual(await clippingProbe(ctx(thin), probes.frame), { ok: null, words: null });
  assert.deepEqual(await clippingProbe({ ...ctx(whole), cut: null }, probes.frame), { ok: false, words: WORDS.clipping });
});

test("the clipping probe fails where the panel cannot cut the look, and does not run for pictures or a look that cannot draw", async () => {
  const renderer = { isWebGPURenderer: true, render() {}, setSize() {}, domElement: {} };
  const look = async (withModels) => (withModels ? whole : empty);
  assert.deepEqual((await runProbes({ factory() {} }, { renderer, look, cut: null })).clipping, { ok: false, words: WORDS.clipping });
  assert.deepEqual((await runProbes({ pixels() {} }, { renderer: null, look, cut: null })).clipping, { ok: null, words: null });
  const blind = await runProbes({ factory() {} }, { renderer, look: async () => empty, cut: { column: COLUMN, read: async () => empty } });
  assert.deepEqual([blind.draw.ok, blind.clipping], [false, { ok: null, words: null }]);
});

test("where a section draws, as the clipping probe found: in the look, in the look unchecked for its noise, or on clay", () => {
  const section = (found, probes = {}, cuts = "group") => describe(detect(found).found, { probes, drawsIn: "profile", revision: "187", cuts }).find((r) => r.key === "section").words;
  assert.equal(section({ createRenderer() {} }, { clipping: { ok: true } }), "Sections: in the look");
  // not probed yet, or a model the probe could not measure: the look keeps the section
  assert.equal(section({ createRenderer() {} }), "Sections: in the look");
  assert.equal(section({ createRenderer() {} }, { clipping: { ok: null, words: null } }), "Sections: in the look");
  assert.equal(section({ createRenderer() {} }, { clipping: { ok: null, words: WORDS.noisy } }), "Sections: in the look (not checked: the look's picture changes on its own)");
  assert.equal(section({ createRenderer() {} }, { clipping: { ok: false } }), "Sections: drawn on clay");
  // no way to cut the look (a renderer neither WebGPU nor classic WebGL), whatever the probes say, and pictures
  assert.equal(section({ createRenderer() {} }, { clipping: { ok: true } }, null), "Sections: drawn on clay");
  assert.equal(section({ render() {} }, {}, null), "Sections: drawn on clay");
  assert.equal(WORDS.clipping, "This look ignores clipping: the section shows clay");
});

test("a browser that lets Spiffa read no canvas of the look says so, once the frame probe has found it", () => {
  const canvas = (canvasShows) => describe(detect({ createRenderer() {}, renderFrame() {} }).found, { drawsIn: "profile", revision: "187", cuts: "group", canvasShows }).filter((r) => r.key === "canvas");
  assert.deepEqual(canvas(false), [{ key: "canvas", words: "This browser does not let Spiffa read the look's canvas: captures use the plain render" }]);
  assert.deepEqual(canvas(true), []);
  assert.deepEqual(canvas(undefined), []);
});

// ---- The look's noise floor: whole pictures of the probe's size with fresh grain on every one, backdrop and all, as
// a film-look post pass seeds its grain from a count of its pictures

// a reproducible stream of numbers in [0, 1) (mulberry32)
function numbers(seed) {
  let t = seed >>> 0;
  return () => {
    t = (t + 0x6d2b79f5) >>> 0;
    let r = Math.imul(t ^ (t >>> 15), 1 | t);
    r ^= r + Math.imul(r ^ (r >>> 7), 61 | r);
    return ((r ^ (r >>> 14)) >>> 0) / 4294967296;
  };
}

// a picture of the probe's size, colour(x, y) at each pixel, its R, G and B moved together by fresh grain of up to
// `grain` levels either way
function grained(colour, grain, random) {
  const out = new Uint8ClampedArray(PROBE_SIZE.width * PROBE_SIZE.height * 4);
  for (let y = 0; y < PROBE_SIZE.height; y++) {
    for (let x = 0; x < PROBE_SIZE.width; x++) {
      const [r, g, b, a] = colour(x, y);
      const n = Math.round((random() * 2 - 1) * grain);
      out.set([r + n, g + n, b + n, a], (y * PROBE_SIZE.width + x) * 4);
    }
  }
  return out;
}

// an opaque backdrop, and the model over a fifth of the picture around the cut line (a game's character covers about a
// tenth of it). Grain of up to 16 levels either way puts two pictures up to 32 apart (a real film-look pass measured:
// 33), and moves about five in six of the backdrop's pixels by more than 8 (summed over RGBA): before the noise floor,
// the probes took them for the model. Loud grain puts two pictures up to 80 apart, over the floor's limit.
const SKY = [90, 110, 130, 255];
const GRAIN = 16;
const LOUD = 40;
const inModel = (x, y) => x >= 20 && x < 44 && y >= 16 && y < 48;
const sky = () => SKY;
const scene = (x, y) => (inModel(x, y) ? MODEL : SKY);
// the cut of a look that honours it: the side cut away shows the backdrop, the other side the model
const honoured = (side) => (x, y) => (Math.sign(x + 0.5 - COLUMN) === side ? SKY : scene(x, y));
const gpu = { isWebGPURenderer: true, render() {}, setSize() {}, domElement: {} };

test("the draw and clipping probes judge above the look's noise floor: its grain is not the model, and they read the look without the models twice", async () => {
  for (const [what, cutOf, clipping] of [
    ["honours", honoured, { ok: true, words: null }],
    ["ignores", () => scene, { ok: false, words: WORDS.clipping }],
  ]) {
    const random = numbers(1);
    const calls = [];
    const probes = await runProbes(
      { factory() {} },
      {
        renderer: gpu,
        look: async (withModels) => {
          calls.push(`look ${withModels}`);
          return grained(withModels ? scene : sky, GRAIN, random);
        },
        cut: { column: COLUMN, read: async (side) => grained(cutOf(side), GRAIN, random) },
      },
    );
    assert.deepEqual(calls, ["look true", "look false", "look false"], what);
    assert.deepEqual([probes.draw, probes.clipping], [{ ok: true, words: null }, clipping], what);
  }
});

test("the grain alone is not a model: a grain look that draws no models fails the draw probe", async () => {
  const random = numbers(2);
  const probes = await runProbes({ factory() {} }, { renderer: gpu, look: async () => grained(sky, GRAIN, random), cut: null });
  assert.deepEqual([probes.draw, probes.clipping], [{ ok: false, words: WORDS.draw }, { ok: null, words: null }]);
});

// a faint model: 12 levels brighter than its dark backdrop in R, G and B (a dark model in a night mood, under the same
// grain). At no pixel does it differ from the frame without it by more than one and a half times the grain's floor.
const NIGHT = [40, 40, 50, 255];
const night = () => NIGHT;
const faint = (x, y) => (inModel(x, y) ? NIGHT.map((v, c) => (c < 3 ? v + 12 : v)) : NIGHT);
const faintCut = (side) => (x, y) => (Math.sign(x + 0.5 - COLUMN) === side ? NIGHT : faint(x, y));

test("a faint model under the grain passes the draw probe on its blocks' means, and the grain alone still fails it, on every seed", async () => {
  const tally = { faint: {}, blind: {}, clipping: {} };
  const count = (counts, what) => (counts[what] = (counts[what] ?? 0) + 1);
  for (let seed = 1; seed <= 100; seed++) {
    const random = numbers(1000 + seed);
    const faintly = await runProbes(
      { factory() {} },
      {
        renderer: gpu,
        look: async (withModels) => grained(withModels ? faint : night, GRAIN, random),
        cut: { column: COLUMN, read: async (side) => grained(faintCut(side), GRAIN, random) },
      },
    );
    count(tally.faint, String(faintly.draw.ok));
    // no pixel of the model shows above the grain for the clipping probe to measure: it cannot tell, and never fails
    count(tally.clipping, String(faintly.clipping.ok));
    const blind = await runProbes({ factory() {} }, { renderer: gpu, look: async () => grained(night, GRAIN, random), cut: null });
    count(tally.blind, String(blind.draw.ok));
  }
  assert.deepEqual(tally, { faint: { true: 100 }, blind: { false: 100 }, clipping: { null: 100 } });
});

// a picture as grained() makes it, under a frame-wide change of brightness that is new on every picture (a film look's
// exposure flicker): R, G and B scaled by up to `gain` either way (a fraction), moved by up to `offset` levels, and
// raised to a power up to `bend` either way from 1 (a curve in brightness, as exposure through a tone curve gives)
function flickering(colour, grain, random, { gain = 0, offset = 0, bend = 0 }) {
  const scale = 1 + (random() * 2 - 1) * gain;
  const shift = Math.round((random() * 2 - 1) * offset);
  const power = 1 + (random() * 2 - 1) * bend;
  const changed = (v) => 255 * (v / 255) ** power * scale + shift;
  return grained((x, y) => colour(x, y).map((v, c) => (c < 3 ? changed(v) : v)), grain, random);
}
// the sky over dark ground: flicker that scales the picture moves the sky's blocks further than the ground's
const GROUND = [40, 45, 30, 255];
const dusk = (x, y) => (y < 32 ? SKY : GROUND);
// a picture from dark to bright, down its rows
const ramp = (x, y) => [20, 18, 16].map((v) => v + 3.3 * y).concat(255);
// a sun at 250 in the sky: a flicker that brightens it clips it at white
const sunny = (x, y) => ((x - 48) ** 2 + (y - 14) ** 2 < 64 ? [250, 240, 200, 255] : dusk(x, y));
// Before the probe took the change of the whole picture out, each of these looks passed the draw probe on 11 to 28 of
// its 100 seeds (on its blocks' means, and under ±4 grain on its pixels too), and the faint model failed on 51.

test("exposure flicker is not a model: a flickering grain look that draws no models fails the draw probe, and a faint model under the flicker still passes, on every seed", async () => {
  const tally = {};
  const count = (what, ok) => ((tally[what] ??= {})[ok] = (tally[what][ok] ?? 0) + 1);
  for (const [what, backdrop, grain, flicker] of [
    ["±8 levels, ±16 grain", sky, GRAIN, { offset: 8 }],
    ["±5 %, ±16 grain", sky, GRAIN, { gain: 0.05 }],
    ["±3 %, ±4 grain", sky, 4, { gain: 0.03 }],
    ["±5 %, ±4 grain, the sky over dark ground", dusk, 4, { gain: 0.05 }],
    ["a power of 1 ± 0.05, ±4 grain, from dark to bright", ramp, 4, { bend: 0.05 }],
    ["±5 %, ±4 grain, a sun that clips", sunny, 4, { gain: 0.05 }],
  ]) {
    for (let seed = 1; seed <= 100; seed++) {
      const random = numbers(2000 + seed);
      const look = async () => flickering(backdrop, grain, random, flicker);
      count(what, String((await runProbes({ factory() {} }, { renderer: gpu, look, cut: null })).draw.ok));
    }
  }
  for (let seed = 1; seed <= 100; seed++) {
    const random = numbers(3000 + seed);
    const look = async (withModels) => flickering(withModels ? faint : night, GRAIN, random, { offset: 8 });
    count("a faint model, ±8 levels, ±16 grain", String((await runProbes({ factory() {} }, { renderer: gpu, look, cut: null })).draw.ok));
  }
  assert.deepEqual(tally, {
    "±8 levels, ±16 grain": { false: 100 },
    "±5 %, ±16 grain": { false: 100 },
    "±3 %, ±4 grain": { false: 100 },
    "±5 %, ±4 grain, the sky over dark ground": { false: 100 },
    "a power of 1 ± 0.05, ±4 grain, from dark to bright": { false: 100 },
    "±5 %, ±4 grain, a sun that clips": { false: 100 },
    "a faint model, ±8 levels, ±16 grain": { true: 100 },
  });
});

// faint models over a large part of the picture, as a boxy model framed to fill the panel covers 40 to 55 % of it: each
// moves the medians the change of the whole picture is fitted with, so what is left of it is shared between its blocks
// and the backdrop's, each under the block floor. Before the probe judged the blocks' spread, each failed on 2 to 64 of
// its 100 seeds.
const square = (from, to) => (x, y) => x >= from && x < to && y >= from && y < to;
const brighter = (backdrop, inside, levels) => (x, y) => (inside(x, y) ? backdrop(x, y).map((v, c) => (c < 3 ? v + levels(x, y) : v)) : backdrop(x, y));

test("a faint model over a large part of the picture passes the draw probe: it moves the change taken out, and the blocks' spread still shows it, on every seed", async () => {
  const tally = {};
  for (const [what, backdrop, model] of [
    // lit from above: 12 levels at its top, 6 at its bottom
    ["47 % at night, 12 levels at its top to 6 at its bottom", night, brighter(night, square(10, 54), (x, y) => 12 - (6 * (y - 10)) / 44)],
    ["39 % at night, 12 levels", night, brighter(night, square(12, 52), () => 12)],
    ["77 % of the sky, 12 levels", sky, brighter(sky, square(4, 60), () => 12)],
    ["a band across the bottom quarter, 12 levels, the sky over dark ground", dusk, brighter(dusk, (x, y) => y >= 48, () => 12)],
  ]) {
    for (let seed = 1; seed <= 100; seed++) {
      const random = numbers(4000 + seed);
      const look = async (withModels) => grained(withModels ? model : backdrop, GRAIN, random);
      const { draw } = await runProbes({ factory() {} }, { renderer: gpu, look, cut: null });
      (tally[what] ??= {})[draw.ok] = (tally[what][draw.ok] ?? 0) + 1;
    }
  }
  assert.deepEqual(tally, {
    "47 % at night, 12 levels at its top to 6 at its bottom": { true: 100 },
    "39 % at night, 12 levels": { true: 100 },
    "77 % of the sky, 12 levels": { true: 100 },
    "a band across the bottom quarter, 12 levels, the sky over dark ground": { true: 100 },
  });
});

test("the frame probe judges above the noise floor of two output targets: a canvas and target that differ by their grain alone pass, a target in other colours fails", async () => {
  // linear, un-tone-mapped colours: what a renderFrame that skips the output transform leaves in the target
  const linear = (x, y) => scene(x, y).map((v, c) => (c < 3 ? Math.round(255 * (v / 255) ** 2.2) : v));
  for (const [what, targetOf, frame] of [
    ["grain alone", scene, { ok: true, words: null }],
    ["linear colours", linear, { ok: false, words: WORDS.frame }],
  ]) {
    const random = numbers(3);
    const probes = await runProbes(
      { factory() {}, frame() {} },
      {
        renderer: gpu,
        frameReadings: async () => ({
          canvas: grained(scene, GRAIN, random),
          target: grained(targetOf, GRAIN, random),
          again: grained(targetOf, GRAIN, random),
        }),
        look: async (withModels) => grained(withModels ? scene : sky, GRAIN, random),
        cut: { column: COLUMN, read: async (side) => grained(honoured(side), GRAIN, random) },
      },
    );
    assert.deepEqual(probes.frame, frame, what);
  }
});

test("the frame probe fails on a canvas Spiffa cannot read, a canvas that reads blank, and a blank target or second target, before it measures the noise", async () => {
  // loud grain in what can be read: above the floor's limit the probe could not tell, but these fail first
  const loud = (random) => grained(scene, LOUD, random);
  const flat = () => grained(sky, 0, numbers(0));
  for (const [what, readings] of [
    // the frame waited for a later task, or the browser lets Spiffa read no canvas
    ["no canvas", (random) => ({ canvas: null, target: loud(random), again: loud(random) })],
    // the headless shell reads a WebGPU canvas as transparent black
    ["a blank canvas", (random) => ({ canvas: new Uint8ClampedArray(PROBE_SIZE.width * PROBE_SIZE.height * 4), target: loud(random), again: loud(random) })],
    ["a blank target", (random) => ({ canvas: loud(random), target: flat(), again: loud(random) })],
    // a second draw into an output target in one frame that leaves it unfilled: it must not raise the floor past its limit
    ["a blank second target", (random) => ({ canvas: grained(scene, GRAIN, random), target: grained(scene, GRAIN, random), again: flat() })],
  ]) {
    const random = numbers(5);
    const probes = await runProbes(
      { factory() {}, frame() {} },
      {
        renderer: gpu,
        frameReadings: async () => readings(random),
        look: async (withModels) => grained(withModels ? scene : sky, GRAIN, random),
        cut: { column: COLUMN, read: async (side) => grained(honoured(side), GRAIN, random) },
      },
    );
    assert.deepEqual(probes.frame, { ok: false, words: WORDS.frame }, what);
  }
});

test("a look too noisy to see through: the frame, draw and clipping probes cannot tell (ok null, with words), a section draws in the look, and the clipping probe reads no cut", async () => {
  const random = numbers(4);
  let cuts = 0;
  const probes = await runProbes(
    { factory() {}, frame() {} },
    {
      renderer: gpu,
      frameReadings: async () => ({
        canvas: grained(scene, LOUD, random),
        target: grained(scene, LOUD, random),
        again: grained(scene, LOUD, random),
      }),
      look: async (withModels) => grained(withModels ? scene : sky, LOUD, random),
      cut: {
        column: COLUMN,
        read: async (side) => {
          cuts++;
          return grained(honoured(side), LOUD, random);
        },
      },
    },
  );
  const untold = { ok: null, words: WORDS.noisy };
  assert.deepEqual([probes.frame, probes.draw, probes.clipping, cuts], [untold, untold, untold, 0]);
  assert.equal(WORDS.noisy, "This look changes too much from picture to picture for Spiffa to check it: Spiffa keeps the look");
  // a section draws in the look, not on clay (the panel draws in Three.js only when the draw probe fails)
  const section = describe(detect({ createRenderer() {} }).found, { probes, drawsIn: "profile", revision: "187", cuts: "group" }).find((r) => r.key === "section").words;
  assert.equal(section, "Sections: in the look (not checked: the look's picture changes on its own)");
});

test("a clipping probe on new readings measures their noise floor too: it passes above moderate grain and cannot tell under loud grain", async () => {
  const ctx = (grain, random) => ({
    renderer: gpu,
    look: async (withModels) => grained(withModels ? scene : sky, grain, random),
    cut: { column: COLUMN, read: async (side) => grained(honoured(side), grain, random) },
  });
  const frame = { ok: null, words: null };
  assert.deepEqual(await clippingProbe(ctx(GRAIN, numbers(5)), frame), { ok: true, words: null });
  assert.deepEqual(await clippingProbe(ctx(LOUD, numbers(6)), frame), { ok: null, words: WORDS.noisy });
});
