// The viewer host's part of the address (src/viewer/url.js): the camera's optional 8th field, the orthographic height,
// the keys a content owns (src/viewer/content.js urlKeys), every key automation.md lists, and setView's patch
// (patchView), with location and history faked:
//   node --test page/tests/viewer-url.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { patchView, readViewState, writeViewState } from "../src/viewer/url.js";

// the address the page is at, as url.js reads and writes it
function at(address) {
  const url = new URL(address, "http://127.0.0.1:7531");
  globalThis.location = { pathname: url.pathname, search: url.search, hash: url.hash };
  globalThis.history = {
    state: null,
    replaceState(state, unused, next) {
      const to = new URL(next, "http://127.0.0.1:7531");
      Object.assign(globalThis.location, { search: to.search, hash: to.hash });
    },
  };
}

// a scene's keys: the mode, the named camera, the tool and the layers shown
const SCENE_KEYS = ["mode", "preset", "tool", "layers"];

test("a camera of 8 fields keeps its orthographic height, and is written back as read", () => {
  at("/a/scene-test/v/1?cam=0.000,300.000,0.000,0.000,0.000,0.000,50.000,120.500");
  const state = readViewState(location.search);
  assert.deepEqual(state.camera, { position: [0, 300, 0], target: [0, 0, 0], fov: 50, height: 120.5 });
  writeViewState(state);
  assert.equal(location.search, "?cam=0.000,300.000,0.000,0.000,0.000,0.000,50.000,120.500");
});

test("a camera of 7 fields is read with no height", () => {
  const { camera } = readViewState("?cam=1.5,2,-3,0,0.85,0.125,28");
  assert.deepEqual(camera, { position: [1.5, 2, -3], target: [0, 0.85, 0.125], fov: 28 });
  assert.equal(camera.height, undefined);
});

test("a camera the viewer cannot use reads as none: its place on its target, a field of view outside (0, 180), a height not above 0", () => {
  for (const cam of [
    "1,2,3,1,2,3,28",
    "0,0,0,0,0,0,28",
    ",,,,,,28",
    "1,2,3,0,0,0,180",
    "1,2,3,0,0,0,200",
    "1,2,3,0,0,0,-5",
    "1,2,3,0,0,0,28,0",
    "1,2,3,0,0,0,28,-2",
    "1,2,3,0,0,0,28,far",
    "1,2,3,0,0,0,28,10,4",
  ]) {
    assert.equal(readViewState(`?cam=${cam}`).camera, null, `cam=${cam}`);
  }
  assert.deepEqual(readViewState("?cam=1,2,3,0,0,0,179.5").camera.fov, 179.5);
});

test("the keys a content owns are read and written as they are; one it does not name is left out", () => {
  at("/a/scene-test/v/2?mode=3d&preset=gate&tool=pin&layers=pins,plots#t-1a2b3c4d");
  const state = readViewState(location.search, SCENE_KEYS);
  assert.equal(state.mode, "3d");
  assert.equal(state.preset, "gate");
  assert.equal(state.tool, "pin");
  assert.equal(state.layers, "pins,plots");
  assert.equal(readViewState(location.search).mode, undefined, "a content that owns no keys reads none of them");
  writeViewState({ ...state, mode: null, preset: null, tool: "span", layers: "pins" }, SCENE_KEYS);
  assert.equal(location.search, "?tool=span&layers=pins");
  assert.equal(location.hash, "#t-1a2b3c4d");
  assert.deepEqual(
    SCENE_KEYS.map((key) => readViewState(location.search, SCENE_KEYS)[key]),
    [null, null, "span", "pins"],
  );
});

test("a key no content owns is not read into the view, and a write leaves it in the address", () => {
  at("/a/scene-test/v/1?x=1&vs=2&from=v1&mode=map");
  const state = readViewState(location.search, SCENE_KEYS);
  assert.equal("x" in state, false);
  assert.equal("from" in state, false);
  writeViewState({ ...state, mode: "3d" }, SCENE_KEYS);
  const q = new URLSearchParams(location.search);
  assert.equal(q.get("x"), "1");
  assert.equal(q.get("from"), "v1");
  assert.equal(q.get("mode"), "3d");
});

// automation.md's tables of the address's keys: each row's key and its example, `key=value`, with the keys it needs
// beside it after an & (t needs a clip); a content's keys are in a table of its own
const AUTOMATION = readFileSync(new URL("../docs/automation.md", import.meta.url), "utf8");
function tableOf(heading) {
  const section = AUTOMATION.split(/^## /m).find((s) => s.startsWith(heading));
  assert.ok(section, `automation.md has a section "${heading}"`);
  return section
    .split("\n")
    .filter((line) => /^\| `[a-z0-9]+` \|/.test(line))
    .map((line) => {
      const cells = line.split("|").map((c) => c.trim());
      return { key: cells[1].slice(1, -1), example: cells.at(-2).match(/^`(.+)`$/)?.[1] };
    });
}

test("every key in automation.md's table of the address is written as read, and read as written", () => {
  const rows = tableOf("The address");
  assert.ok(rows.length >= 30, `the table lists ${rows.length} keys`);
  for (const { key, example } of rows) {
    assert.ok(example?.startsWith(`${key}=`), `${key}'s example is ${example}`);
    at(`/a/rig/v/1?${example}`);
    const state = readViewState(location.search);
    writeViewState(state);
    const written = new URLSearchParams(location.search);
    assert.equal(written.get(key), new URLSearchParams(example).get(key), `${key} is written as read`);
    assert.deepEqual(readViewState(location.search), state, `${key} is read as written`);
  }
});

test("every key of a scene in automation.md is written as read", () => {
  for (const { key, example } of tableOf("A scene's keys")) {
    at(`/a/scene-test/v/1?${example}`);
    const state = readViewState(location.search, SCENE_KEYS);
    writeViewState(state, SCENE_KEYS);
    assert.equal(new URLSearchParams(location.search).get(key), new URLSearchParams(example).get(key), key);
  }
});

test("setView's patch: a key's text as the address writes it, or the view's own value under the key or its field", () => {
  const before = readViewState("?clip=wave&t=1&role=lod:far");
  const next = patchView(before, { preset: "front", o: "clay", t: 0.5, ps: { ground: false }, xray: true });
  assert.equal(next.preset, "front");
  assert.equal(next.override, "clay");
  assert.equal(next.t, 0.5);
  assert.deepEqual(next.settings, { ground: false });
  assert.equal(next.xray, true);
  assert.equal(next.role, "lod:far", "keys the patch does not name stay");
  assert.equal(next.clip, "wave");
  // text is read as the address reads it, so a value the viewer cannot use is the default; null takes a key out
  assert.equal(patchView(before, { o: "sepia" }).override, "none");
  assert.equal(patchView(before, { cam: "1,2,3,0,0.9,0,28" }).camera.fov, 28);
  assert.equal(patchView(before, { clip: null }).t, 0);
  assert.equal(patchView(before, { override: "matcap" }).override, "matcap");
  // a panel's source by its key
  const source = { asset: "box", version: 1, role: "model", profile: "three" };
  assert.deepEqual(patchView(before, { panels: 2, p2: source }).sources[1], source);
  assert.deepEqual(patchView(before, { panels: 2, p2: "box~1~model~three" }).sources[1], source);
  // a content's own key, and one nobody owns
  assert.equal(patchView(readViewState("", SCENE_KEYS), { mode: "3d" }, SCENE_KEYS).mode, "3d");
  assert.throws(() => patchView(before, { zoom: 2 }), /no key zoom/);
});

test("setView refuses a value the address cannot hold, so a reload of the address shows the view it set", () => {
  const before = readViewState("?clip=wave&t=1");
  for (const [patch, key] of [
    [{ t: -1 }, "t"],
    [{ concept: 3 }, "concept"],
    [{ override: "sepia" }, "override"],
    [{ o: { clay: true } }, "o"],
    [{ mo: { Smile: 2 } }, "mo"],
    [{ d: 0.2 }, "d"],
    [{ xray: 1 }, "xray"],
  ]) {
    assert.throws(() => patchView(before, patch), new RegExp(`^Error: setView: ${key} cannot be `), JSON.stringify(patch));
  }
  // within the address's rounding, the value as a reload reads it
  const next = patchView(before, { t: 0.33372, concept: 0.5, mo: { Smile: 1 } });
  assert.equal(next.t, 0.334);
  assert.deepEqual(readViewState(`?clip=wave&t=0.334&concept=0.5&mo=${btoa('{"Smile":1}').replace(/=+$/, "")}`).mo, next.mo);
});
