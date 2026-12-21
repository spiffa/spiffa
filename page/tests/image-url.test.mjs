// The 2D viewer's part of the address (ui-spec.md section 29): the keys the image content owns (viewer/content/image.js
// urlKeys), read and written by viewer/url.js as a content's own, with location and history faked:
//   node --test page/tests/image-url.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { parseSource, sourceParam } from "../src/viewer/compare.js";
import { channelOf, image, onionOf, tiledOf, toolOf, viewOf, vrWords, wipeOf } from "../src/viewer/content/image.js";
import { readViewState, writeViewState } from "../src/viewer/url.js";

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

// the address's state with `patch` on it, written back, and read again from what was written
function roundTrip(address, patch) {
  at(address);
  writeViewState({ ...readViewState(location.search, image.urlKeys, "image"), ...patch }, image.urlKeys);
  return readViewState(location.search, image.urlKeys, "image");
}

test("the image content owns file, vr, tool, ch, tile, wipe and onion", () => {
  assert.equal(image.kind, "image");
  assert.deepEqual(image.urlKeys, ["file", "vr", "tool", "ch", "tile", "wipe", "onion"]);
});

// ---- Compare: the panels' picture sources, the modes, the wipe and the onion skin

// panel A, the version on screen's picture, and the sources of `others` as panels B…
const panelsOf = (others) => ({
  panels: 1 + others.length,
  sources: [{ asset: "char-06", version: 3, role: "image", profile: "", name: "front.png" }, ...others, null, null, null].slice(0, 4),
});

test("a picture panel source names its file: <slug>~<n>~<role>~~<name>, read back as it was written", () => {
  const concept = { asset: "concept-char-06", version: 1, role: "reference", profile: "", name: "back view.png" };
  assert.equal(sourceParam(concept), "concept-char-06~1~reference~~back view.png");
  assert.deepEqual(parseSource("concept-char-06~1~reference~~back view.png"), concept);
  const read = roundTrip("/a/char-06/v/3?file=image:front.png", panelsOf([concept]));
  assert.equal(new URLSearchParams(location.search).get("p2"), "concept-char-06~1~reference~~back view.png");
  assert.equal(read.panels, 2);
  assert.deepEqual(read.sources[1], concept);
  assert.deepEqual(read.sources[0], panelsOf([]).sources[0]);
});

test("a picture's name with ~ and % is percent-encoded in its source, and read back as it was", () => {
  const odd = { asset: "char-06", version: 2, role: "texture:base", profile: "", name: "roof~tiles 100%.png" };
  assert.equal(sourceParam(odd), "char-06~2~texture:base~~roof%7Etiles 100%25.png");
  const read = roundTrip("/a/char-06/v/3", panelsOf([odd]));
  assert.deepEqual(read.sources[1], odd);
});

test("a 3D source keeps its four fields beside a picture's five: char-06~3~variant:a~paint is a look, not a file", () => {
  const model = { asset: "char-06", version: 3, role: "variant:a", profile: "paint" };
  const picture = { asset: "char-06", version: 3, role: "variant:a", profile: "", name: "paint" };
  assert.equal(sourceParam(model), "char-06~3~variant:a~paint");
  assert.equal(sourceParam(picture), "char-06~3~variant:a~~paint");
  const read = roundTrip("/a/char-06/v/3", panelsOf([model, picture]));
  assert.deepEqual(read.sources[1], model);
  assert.deepEqual(read.sources[2], picture);
  assert.equal(read.sources[1].name, undefined);
});

test("a source that is neither reads as none: an empty name, a profile with a name, six fields", () => {
  for (const value of ["char-06~3~image~~", "char-06~3~image~paint~a.png", "char-06~3~image~~a.png~b", "char-06~0~image~~a.png", "~3~image~~a.png"]) {
    assert.equal(parseSource(value), null, value);
  }
});

test("cmp: the 2D viewer's modes off, wipe, flip, onion and diff come back as written; ghost is a model's only", () => {
  for (const cmp of ["wipe", "flip", "onion", "diff"]) {
    const read = roundTrip("/a/char-06/v/3", { ...panelsOf([{ asset: "char-06", version: 2, role: "image", profile: "", name: "front.png" }]), cmp });
    assert.equal(read.cmp, cmp);
    assert.equal(new URLSearchParams(location.search).get("cmp"), cmp);
  }
  at("/a/char-06/v/3?panels=2&cmp=ghost");
  assert.equal(readViewState(location.search, image.urlKeys, "image").cmp, "off");
  at("/a/char-06/v/3?panels=2&cmp=onion");
  assert.equal(readViewState(location.search, image.urlKeys).cmp, "off");
});

test("wipe and onion: a fraction 0–1 comes back as written; any other reads as 0.5", () => {
  const read = roundTrip("/a/char-06/v/3", { wipe: "0.25", onion: "0.8" });
  assert.equal(location.search, "?wipe=0.25&onion=0.8");
  assert.equal(wipeOf(read.wipe), 0.25);
  assert.equal(onionOf(read.onion), 0.8);
  for (const v of [null, "", "x", "-0.1", "1.5"]) {
    assert.equal(wipeOf(v), 0.5, `wipe=${v}`);
    assert.equal(onionOf(v), 0.5, `onion=${v}`);
  }
  assert.equal(wipeOf("0"), 0);
  assert.equal(onionOf("1"), 1);
});

test("file: a role and a name with a space and a ~ come back as written, readable in the address", () => {
  const file = "texture:base:roof tiles~v2.png";
  const read = roundTrip("/a/char-06/v/3", { file });
  assert.equal(read.file, file);
  assert.equal(location.search, "?file=texture:base:roof%20tiles~v2.png");
});

test("vr: the view's left, top and width in picture units, 4 decimals, read back as written", () => {
  const vr = vrWords([0.12344, 0.5, 0.25]);
  assert.equal(vr, "0.1234,0.5000,0.2500");
  const read = roundTrip("/a/poster/v/1", { vr });
  assert.equal(location.search, "?vr=0.1234,0.5000,0.2500");
  assert.deepEqual(viewOf(read.vr), [0.1234, 0.5, 0.25]);
  assert.equal(vrWords([-0.00001, 1.00004, 2]), "0.0000,1.0000,2.0000");
});

test("vr: a view the viewer cannot use reads as none", () => {
  for (const vr of [null, "", "0.1,0.2", "0.1,0.2,0.3,0.4", "0.1,,0.3", "a,b,c", "0.1,0.2,0", "0.1,0.2,-1"]) {
    assert.equal(viewOf(vr), null, `vr=${vr}`);
  }
});

test("tool: pin and read come back as written; any other tool reads as none", () => {
  const read = roundTrip("/a/poster/v/1", { tool: "pin" });
  assert.equal(location.search, "?tool=pin");
  assert.equal(toolOf(read.tool), "pin");
  const reading = roundTrip("/a/poster/v/1", { tool: "read" });
  assert.equal(location.search, "?tool=read");
  assert.equal(toolOf(reading.tool), "read");
  assert.equal(toolOf("lasso"), null);
  assert.equal(toolOf(null), null);
});

test("ch: a channel r, g, b or a comes back as written; RGB is none, and any other reads as none", () => {
  for (const ch of ["r", "g", "b", "a"]) {
    const read = roundTrip("/a/poster/v/1?file=image:a.png", { ch });
    assert.equal(location.search, `?file=image:a.png&ch=${ch}`);
    assert.equal(channelOf(read.ch), ch);
  }
  for (const ch of [null, "", "rgb", "x", "A"]) assert.equal(channelOf(ch), null, `ch=${ch}`);
  roundTrip("/a/poster/v/1?ch=a", { ch: null });
  assert.equal(location.search, "");
});

test("tile: 1 comes back as written and is the 3 × 3 tiling; off is none", () => {
  const read = roundTrip("/a/poster/v/1?ch=g", { tile: "1" });
  assert.equal(location.search, "?ch=g&tile=1");
  assert.equal(tiledOf(read.tile), true);
  for (const tile of [null, "", "0", "yes"]) assert.equal(tiledOf(tile), false, `tile=${tile}`);
  roundTrip("/a/poster/v/1?tile=1&ch=g", { tile: null });
  assert.equal(location.search, "?ch=g");
});

test("a key the image content does not own stays in the address as it was, with the hash", () => {
  at("/a/poster/v/1?from=v1&mode=3d&layers=pins#t-1a2b3c4d");
  const state = readViewState(location.search, image.urlKeys);
  assert.equal(state.mode, undefined);
  writeViewState({ ...state, file: "image:poster.png", vr: "0.0000,0.0000,1.0000", tool: null }, image.urlKeys);
  assert.equal(location.search, "?from=v1&mode=3d&layers=pins&file=image:poster.png&vr=0.0000,0.0000,1.0000");
  assert.equal(location.hash, "#t-1a2b3c4d");
});

test("file, vr, tool, ch, tile, wipe and onion set to null are taken out of the address", () => {
  const read = roundTrip("/a/poster/v/1?file=image:a.png&vr=0.1000,0.1000,0.5000&tool=read&ch=a&tile=1&wipe=0.3&onion=0.2&from=v1", {
    file: null,
    vr: null,
    tool: null,
    ch: null,
    tile: null,
    wipe: null,
    onion: null,
  });
  assert.equal(location.search, "?from=v1");
  assert.deepEqual([read.file, read.vr, read.tool, read.ch, read.tile, read.wipe, read.onion], [null, null, null, null, null, null, null]);
});

test("every key of a picture in automation.md is written as read", () => {
  const section = readFileSync(new URL("../docs/automation.md", import.meta.url), "utf8")
    .split(/^## /m)
    .find((s) => s.startsWith("A picture's keys"));
  const rows = section.split("\n").filter((line) => /^\| `[a-z0-9]+` \|/.test(line));
  assert.deepEqual(
    rows.map((line) => line.split("|")[1].trim().slice(1, -1)),
    image.urlKeys,
  );
  for (const line of rows) {
    const example = line.split("|").at(-2).trim().slice(1, -1);
    const [key] = example.split("=");
    at(`/a/poster/v/1?${example}`);
    writeViewState(readViewState(location.search, image.urlKeys), image.urlKeys);
    assert.equal(new URLSearchParams(location.search).get(key), new URLSearchParams(example).get(key), key);
  }
});
