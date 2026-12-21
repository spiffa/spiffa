// The 3D viewer's state in the page's address (src/viewer/url.js), with location and history faked:
//   node --test page/tests/url.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { parseVs, vsParam } from "../src/viewer/compare.js";
import { distanceMax, readViewState, writeViewState } from "../src/viewer/url.js";

// the address the page is at, and the addresses replaceState wrote
const written = [];
function at(address) {
  const url = new URL(address, "http://127.0.0.1:7531");
  globalThis.location = { pathname: url.pathname, search: url.search, hash: url.hash };
  globalThis.history = {
    state: { kept: true },
    replaceState(state, unused, next) {
      written.push({ state, next });
      const to = new URL(next, "http://127.0.0.1:7531");
      Object.assign(globalThis.location, { search: to.search, hash: to.hash });
    },
  };
}

// the panels' part of the default view
const ONE_PANEL = { panels: 1, cmp: "off", sources: [null, null, null, null] };
// the animation's part of the default view: the rest pose
const REST_POSE = { clip: null, t: 0, play: false, speed: 1, loop: true, shapes: null, mo: {} };
// the Show popover's part of the default view: every layer off; and no named view, lineup or stand
const NOTHING_SHOWN = { xray: false, concept: null, figure: false, fit: null };
const NO_PRESET = { preset: null, line: null, stand: null };

test("an address without the viewer's keys is the default view", () => {
  assert.deepEqual(readViewState(""), {
    role: "model",
    profile: null,
    settings: {},
    override: "none",
    ortho: false,
    camera: null,
    uv: false,
    copy: false,
    lod: null,
    distance: null,
    cut: null,
    turn: false,
    ...ONE_PANEL,
    ...REST_POSE,
    ...NOTHING_SHOWN,
    ...NO_PRESET,
  });
});

test("every key of the view is read", () => {
  const ps = Buffer.from(JSON.stringify({ tint: "red", vignette: 0.5 })).toString("base64url");
  const state = readViewState(`?role=lod:far&profile=fake:abc123&ps=${ps}&o=normals&ortho=1&cam=1.5,2,-3,0,0.85,0.125,28&uv=1&copy=1&lod=game&d=12.5&cut=y:-0.120:flip:caps&turn=1`);
  assert.deepEqual(state, {
    role: "lod:far",
    profile: "fake:abc123",
    settings: { tint: "red", vignette: 0.5 },
    override: "normals",
    ortho: true,
    camera: { position: [1.5, 2, -3], target: [0, 0.85, 0.125], fov: 28 },
    uv: true,
    copy: true,
    lod: "game",
    distance: 12.5,
    cut: { axis: "y", offset: -0.12, flip: true, caps: true },
    turn: true,
    ...ONE_PANEL,
    ...REST_POSE,
    ...NOTHING_SHOWN,
    ...NO_PRESET,
  });
});

test("the animation's keys are read, written with t to 3 decimals, and a value it cannot use is its default", () => {
  const mo = Buffer.from(JSON.stringify({ "Grip.R": 0.5, HatOff: 1 })).toString("base64url");
  at(`/a/rig/v/1?clip=wave&t=1.24&play=1&speed=0.5&loop=0&shapes=manual&mo=${mo}`);
  const state = readViewState(location.search);
  assert.deepEqual(
    { clip: state.clip, t: state.t, play: state.play, speed: state.speed, loop: state.loop, shapes: state.shapes, mo: state.mo },
    { clip: "wave", t: 1.24, play: true, speed: 0.5, loop: false, shapes: "manual", mo: { "Grip.R": 0.5, HatOff: 1 } },
  );
  writeViewState(state);
  assert.equal(new URLSearchParams(location.search).get("t"), "1.240");
  assert.deepEqual(readViewState(location.search), state);
  const bad = Buffer.from(JSON.stringify({ a: 2, b: "x", c: 0.25 })).toString("base64url");
  const odd = readViewState(`?t=1&play=1&speed=2&loop=no&shapes=rules&mo=${bad}`);
  assert.deepEqual({ clip: odd.clip, t: odd.t, play: odd.play, speed: odd.speed, loop: odd.loop, shapes: odd.shapes, mo: odd.mo }, { ...REST_POSE, mo: { c: 0.25 } });
  at("/a/rig/v/1?clip=wave&t=1&play=1");
  writeViewState({ ...readViewState(location.search), clip: null, t: 0, play: false });
  assert.equal(location.search, "");
});

test("the Rig X-ray is xray=1, left out while it is off", () => {
  at("/a/rig/v/1?xray=1");
  const state = readViewState(location.search);
  assert.equal(state.xray, true);
  writeViewState(state);
  assert.equal(location.search, "?xray=1");
  writeViewState({ ...state, xray: false });
  assert.equal(location.search, "");
  for (const bad of ["0", "yes", ""]) assert.equal(readViewState(`?xray=${bad}`).xray, false, `xray=${bad}`);
});

test("the concept picture is concept=<opacity>, 0 to 1 in steps of 0.05, left out while it is off", () => {
  at("/a/rig/v/1?concept=0.5");
  const state = readViewState(location.search);
  assert.equal(state.concept, 0.5);
  writeViewState({ ...state, concept: 0.2 });
  assert.equal(location.search, "?concept=0.2");
  writeViewState({ ...state, concept: 1 });
  assert.equal(location.search, "?concept=1");
  writeViewState({ ...state, concept: null });
  assert.equal(location.search, "");
  assert.equal(readViewState("?concept=0.33").concept, 0.35);
  assert.equal(readViewState("?concept=0").concept, 0);
  for (const bad of ["", "on", "-0.1", "1.5"]) assert.equal(readViewState(`?concept=${bad}`).concept, null, `concept=${bad}`);
});

test("the figure is figure=1 and Size fit=figure or fit=unit, each left out while off or as published", () => {
  at("/a/box/v/1?figure=1&fit=unit");
  const state = readViewState(location.search);
  assert.equal(state.figure, true);
  assert.equal(state.fit, "unit");
  writeViewState({ ...state, fit: "figure" });
  assert.equal(location.search, "?figure=1&fit=figure");
  writeViewState({ ...state, figure: false, fit: null });
  assert.equal(location.search, "");
  for (const bad of ["", "cap", "bust", "toString"]) assert.equal(readViewState(`?fit=${bad}`).fit, null, `fit=${bad}`);
  for (const bad of ["0", "yes", ""]) assert.equal(readViewState(`?figure=${bad}`).figure, false, `figure=${bad}`);
});

test("the named view is the host's preset=<name>, for every content, left out while none is chosen", () => {
  at("/a/rig/v/1?preset=throat");
  const state = readViewState(location.search);
  assert.equal(state.preset, "throat");
  writeViewState({ ...state, preset: "entry" });
  assert.equal(location.search, "?preset=entry");
  writeViewState({ ...state, preset: null });
  assert.equal(location.search, "");
  assert.equal(readViewState("?preset=").preset, null);
  // a content's own keys never take it
  assert.equal(readViewState("?preset=map", ["mode"]).preset, "map");
});

test("a lineup is line=<base64url JSON of its members>, left out while there is none", () => {
  const members = [
    { asset: "chair-03", version: 12, yaw: 90 },
    { asset: "prop", version: 2, role: "lod:far", label: "Prop" },
  ];
  at("/a/chair-03/v/12");
  writeViewState({ ...readViewState(location.search), line: members });
  const line = new URLSearchParams(location.search).get("line");
  assert.equal(line, Buffer.from(JSON.stringify(members)).toString("base64url"));
  assert.deepEqual(readViewState(location.search).line, members);
  writeViewState({ ...readViewState(location.search), line: null });
  assert.equal(location.search, "");
  for (const bad of ["", "x", Buffer.from("[]").toString("base64url"), Buffer.from('[{"asset":"a"}]').toString("base64url")]) {
    assert.equal(readViewState(`?line=${bad}`).line, null, `line=${bad}`);
  }
});

test("a stand is stand=<base64url JSON of {count, from, seed, sway}>, each field it cannot use at its default", () => {
  const stand = { count: 12, from: [30, 60], seed: 3, sway: false };
  at("/a/tree/v/1");
  writeViewState({ ...readViewState(location.search), stand });
  assert.equal(new URLSearchParams(location.search).get("stand"), Buffer.from(JSON.stringify(stand)).toString("base64url"));
  assert.deepEqual(readViewState(location.search).stand, stand);
  writeViewState({ ...readViewState(location.search), stand: null });
  assert.equal(location.search, "");
  const read = (v) => readViewState(`?stand=${Buffer.from(JSON.stringify(v)).toString("base64url")}`).stand;
  assert.deepEqual(read({}), { count: 160, from: [], seed: 7, sway: true });
  assert.deepEqual(read({ count: 5000, from: [-1], seed: 1.5, sway: "no" }), { count: 400, from: [], seed: 7, sway: true });
  for (const bad of ["", "x", Buffer.from("[]").toString("base64url"), Buffer.from("7").toString("base64url")]) {
    assert.equal(readViewState(`?stand=${bad}`).stand, null, `stand=${bad}`);
  }
});

test("a value the viewer cannot use reads as the default", () => {
  const state = readViewState("?o=sepia&cam=1,2,3,4,5,6&ps=%%%&ortho=yes&uv=0&copy=yes&role=&lod=1&d=0.5&cut=w:0&turn=yes");
  assert.deepEqual(state, readViewState(""));
  for (const d of ["", "far", "0.9", "1000.5", "-3", "Infinity"]) assert.equal(readViewState(`?d=${d}`).distance, null, `d=${d}`);
  for (const cut of ["x", "x:", "x:far", "x:1:caps:caps", "x:1:mirror", "xy:1", "X:1", ":1:caps"]) assert.equal(readViewState(`?cut=${cut}`).cut, null, `cut=${cut}`);
  assert.equal(readViewState("?cam=1,2,3,0,0,0,0").camera, null, "a camera needs a field of view");
  assert.deepEqual(readViewState(`?ps=${Buffer.from("[1]").toString("base64url")}`).settings, {}, "settings are an object");
});

test("writing keeps the hash, the history entry's state and every key the viewer does not own, and leaves defaults out", () => {
  at("/a/char-06/v/3?from=v1&o=clay&ortho=1#t-1a2b3c4d");
  written.length = 0;
  writeViewState({ ...readViewState(location.search), override: "none", ortho: false, role: "lod:far" });
  assert.equal(written.length, 1);
  assert.deepEqual(written[0].state, { kept: true });
  assert.equal(written[0].next, "/a/char-06/v/3?from=v1&role=lod:far#t-1a2b3c4d");
});

test("panels, the compare mode and each panel's source are read; a source is <slug>~<n>~<role>~<profile>", () => {
  const state = readViewState("?panels=3&cmp=wipe&p1=figure~1~model~three&p2=char-06/head~2~lod:far~fake:abc123&p3=figure~4~variant:nohat~reviewed");
  assert.equal(state.panels, 3);
  assert.equal(state.cmp, "wipe");
  assert.deepEqual(state.sources, [
    { asset: "figure", version: 1, role: "model", profile: "three" },
    { asset: "char-06/head", version: 2, role: "lod:far", profile: "fake:abc123" },
    { asset: "figure", version: 4, role: "variant:nohat", profile: "reviewed" },
    null,
  ]);
  for (const bad of ["?panels=5", "?panels=0", "?panels=two"]) assert.equal(readViewState(bad).panels, 1, bad);
  assert.equal(readViewState("?cmp=blend").cmp, "off");
  for (const bad of ["figure~1~model", "figure~0~model~three", "~1~model~three", "figure~1~~three", "figure~x~model~three", "a~1~b~c~d"]) {
    assert.equal(readViewState(`?panels=2&p2=${bad}`).sources[1], null, bad);
  }
});

test("the older `vs` key, read only while p2 is absent, is panel B: that version's model in Three.js, of this asset or another", () => {
  assert.deepEqual(readViewState("?vs=1"), { ...readViewState(""), panels: 2, sources: [null, { asset: null, version: 1, role: "model", profile: "three" }, null, null] });
  assert.deepEqual(readViewState("?vs=char-07@2").sources[1], { asset: "char-07", version: 2, role: "model", profile: "three" });
  assert.deepEqual(readViewState("?vs=1&panels=2&p2=figure~3~lod:far~three").sources[1], { asset: "figure", version: 3, role: "lod:far", profile: "three" });
  assert.equal(readViewState("?vs=v1").panels, 1, "a vs that names no version is no panel");
});

test("vs is one grammar, which the viewer and Asset.jsx read and write: <n> on this asset, <slug>@<n> on another", () => {
  assert.deepEqual(parseVs("3"), { asset: null, version: 3 });
  assert.deepEqual(parseVs("char-07@2"), { asset: "char-07", version: 2 });
  assert.deepEqual(parseVs("props/chair@12"), { asset: "props/chair", version: 12 });
  for (const value of ["v1", "char-07", "@2", "char-07@", "", null, undefined]) assert.equal(parseVs(value), null, `vs=${value}`);
  assert.equal(vsParam("figure", "figure", 3), "3");
  assert.equal(vsParam("figure", "char-07", 2), "char-07@2");
});

test("panels write their sources up to their number and drop vs; one panel writes none of them", () => {
  at("/a/figure/v/1?vs=1&o=clay");
  const sources = [
    { asset: "figure", version: 1, role: "model", profile: "three" },
    { asset: "figure", version: 1, role: "lod:far", profile: "three" },
    { asset: "figure", version: 2, role: "model", profile: "three" },
    null,
  ];
  writeViewState({ ...readViewState(location.search), panels: 2, cmp: "flip", sources });
  assert.equal(location.search, "?o=clay&panels=2&cmp=flip&p1=figure~1~model~three&p2=figure~1~lod:far~three");
  assert.deepEqual(readViewState(location.search).sources.slice(0, 2), sources.slice(0, 2), "lod:far round-trips");
  writeViewState({ ...readViewState(location.search), panels: 1 });
  assert.equal(location.search, "?o=clay");
});

test("a source whose look is not known yet (profile null) is not written, and vs stays until panel B's is", () => {
  at("/a/figure/v/1?vs=1");
  const sources = [
    { asset: "figure", version: 1, role: "model", profile: null },
    { asset: "figure", version: 1, role: "variant:b", profile: null },
    null,
    null,
  ];
  writeViewState({ ...readViewState(location.search), panels: 2, sources });
  assert.equal(location.search, "?vs=1&panels=2");
  sources[1] = { ...sources[1], profile: "fake:abc123" };
  writeViewState({ ...readViewState(location.search), panels: 2, sources });
  assert.equal(location.search, "?panels=2&p2=figure~1~variant:b~fake:abc123");
});

test("the camera is written to 3 decimals and the settings as base64url JSON, and read back as written", () => {
  at("/a/figure/v/1");
  const state = {
    ...readViewState(""),
    camera: { position: [1.23456, -0.0000004, 2], target: [0, 0.8504, -0.1], fov: 28 },
    settings: { tint: "green" },
    profile: "fake:0123abcd",
  };
  writeViewState(state);
  const { search } = location;
  assert.match(search, /[?&]cam=1\.235,0\.000,2\.000,0\.000,0\.850,-0\.100,28\.000(&|$)/);
  assert.match(search, /[?&]profile=fake:0123abcd(&|$)/);
  assert.deepEqual(readViewState(search).settings, { tint: "green" });
  assert.deepEqual(readViewState(search).camera, { position: [1.235, 0, 2], target: [0, 0.85, -0.1], fov: 28 });
  writeViewState(readViewState(search));
  assert.equal(location.search, search, "what is read back writes the same address");
});

test("the viewing distance reaches 1000 m and keeps to steps of 0.5; the section's flags come in any order", () => {
  assert.equal(readViewState("?d=1").distance, 1);
  assert.equal(readViewState("?d=1000").distance, 1000);
  assert.equal(readViewState("?d=152.3").distance, 152.5);
  assert.equal(readViewState("?d=12.2").distance, 12);
  assert.deepEqual(readViewState("?cut=z:3").cut, { axis: "z", offset: 3, flip: false, caps: false });
  assert.deepEqual(readViewState("?cut=x:0.120:caps:flip").cut, { axis: "x", offset: 0.12, flip: true, caps: true });
});

test("As in the game, the distance, the section and the turntable are written as the address shows them, defaults left out", () => {
  at("/a/figure/v/1?role=lod:far");
  const shown = { ...readViewState(location.search), lod: "game", distance: 12.5, cut: { axis: "x", offset: 0.12, flip: false, caps: true }, turn: true };
  writeViewState(shown);
  // role stays while As in the game is on, for when it is turned off
  assert.equal(location.search, "?role=lod:far&lod=game&d=12.5&cut=x:0.120:caps&turn=1");
  assert.deepEqual(readViewState(location.search), shown);
  writeViewState({ ...shown, distance: 10, cut: { axis: "z", offset: -1.23456, flip: true, caps: false } });
  assert.match(location.search, /[?&]d=10(&|$)/);
  assert.match(location.search, /[?&]cut=z:-1\.235:flip(&|$)/);
  writeViewState({ ...shown, lod: null, distance: null, cut: null, turn: false });
  assert.equal(location.search, "?role=lod:far");
});

test("the Distance slider reaches 30 m, or 1.2 times where the game's choice changes, and never past 1000 m", () => {
  assert.equal(distanceMax(null), 30);
  assert.equal(distanceMax(10), 30);
  assert.equal(distanceMax(25), 30);
  assert.equal(distanceMax(25.1), 31);
  assert.equal(distanceMax(151.6), 182);
  assert.equal(distanceMax(900), 1000);
});
