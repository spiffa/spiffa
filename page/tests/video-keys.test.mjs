// The video viewer's keys and address (ui-spec.md section 33, Keys; docs/automation.md "A video's keys"): videoKey's
// table, each key as viewer/viewer-keys.js keyName names it, and video/address.js read and written with location and
// history faked:
//   node --test page/tests/video-keys.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { readVideoAddress, writeVideoAddress } from "../src/video/address.js";
import { videoKey } from "../src/video/keys.js";
import { keyName } from "../src/viewer/viewer-keys.js";

// a keydown as the browser sends it: `key` and `code`, Shift held or not
const press = (key, code, shiftKey = false) => ({ key, code, shiftKey });
// the action of a key pressed in the viewer's state (`cmp` its compare mode)
const act = (e, state = { cmp: null }) => videoKey(keyName(e), e, state);

const KEYS = {
  Space: press(" ", "Space"),
  K: press("k", "KeyK"),
  L: press("l", "KeyL"),
  J: press("j", "KeyJ"),
  "←": press("ArrowLeft", "ArrowLeft"),
  "→": press("ArrowRight", "ArrowRight"),
  "Shift+←": press("ArrowLeft", "ArrowLeft", true),
  "Shift+→": press("ArrowRight", "ArrowRight", true),
  Home: press("Home", "Home"),
  End: press("End", "End"),
  I: press("i", "KeyI"),
  O: press("o", "KeyO"),
  "Shift+X": press("X", "KeyX", true),
  "Shift+L": press("L", "KeyL", true),
  N: press("n", "KeyN"),
  Esc: press("Escape", "Escape"),
};

// the keys of ui-spec.md section 33's Keys table, as its first column writes them
function specKeys() {
  const spec = readFileSync(new URL("../docs/ui-spec.md", import.meta.url), "utf8");
  const section = spec.slice(spec.indexOf("## 33. Video viewer"), spec.indexOf("## 34."));
  const table = section.slice(section.indexOf("### Keys"), section.indexOf("### Touch"));
  return table
    .split("\n")
    .filter((line) => line.startsWith("| ") && !/^\| (Key|---)/.test(line))
    .flatMap((line) => line.split("|")[1].split(","))
    .map((key) => key.trim());
}

test("every key of ui-spec 33's Keys table maps to an action", () => {
  const keys = specKeys();
  assert.ok(keys.length >= 16, `the table's keys: ${keys}`);
  for (const key of keys) {
    assert.ok(KEYS[key], `${key} is in the table but not in this test`);
    assert.notEqual(act(KEYS[key]), null, `${key} maps to nothing`);
  }
});

test("each key's action", () => {
  assert.deepEqual(act(KEYS.K), { type: "play" });
  assert.deepEqual(act(KEYS.L), { type: "forward" });
  assert.deepEqual(act(KEYS.J), { type: "back" });
  assert.deepEqual(act(KEYS["←"]), { type: "step", by: -1 });
  assert.deepEqual(act(KEYS["→"]), { type: "step", by: 1 });
  assert.deepEqual(act(KEYS["Shift+←"]), { type: "step", by: -10 });
  assert.deepEqual(act(KEYS["Shift+→"]), { type: "step", by: 10 });
  assert.deepEqual(act(KEYS.Home), { type: "first" });
  assert.deepEqual(act(KEYS.End), { type: "last" });
  assert.deepEqual(act(KEYS.I), { type: "in" });
  assert.deepEqual(act(KEYS.O), { type: "out" });
  assert.deepEqual(act(KEYS["Shift+L"]), { type: "loop" });
  assert.deepEqual(act(KEYS.N), { type: "pin" });
  assert.deepEqual(act(KEYS.Esc), { type: "away" });
});

test("Shift+X clears In and Out, and X alone does nothing", () => {
  assert.deepEqual(act(KEYS["Shift+X"]), { type: "clear" });
  assert.equal(act(press("x", "KeyX")), null);
});

test("Space is flip in A/B flip and play otherwise", () => {
  assert.deepEqual(act(KEYS.Space, { cmp: "flip" }), { type: "flip" });
  for (const cmp of [null, "off", "wipe", "diff"]) assert.deepEqual(act(KEYS.Space, { cmp }), { type: "play" }, `cmp ${cmp}`);
  // K plays in every mode
  assert.deepEqual(act(KEYS.K, { cmp: "flip" }), { type: "play" });
});

test("F, digits and other keys map to null", () => {
  for (const e of [press("f", "KeyF"), press("F", "KeyF", true), press("1", "Digit1"), press("0", "Numpad0"), press("ArrowUp", "ArrowUp"), press("t", "KeyT")]) {
    assert.equal(act(e), null, `${e.key} (${e.code})`);
  }
});

// ---- the address

// the address the page is at, as address.js reads and writes it
function at(address) {
  const url = new URL(address, "http://127.0.0.1:7531");
  globalThis.location = { pathname: url.pathname, search: url.search, hash: url.hash };
  globalThis.history = {
    state: null,
    replaceState(state, unused, next) {
      const to = new URL(next, "http://127.0.0.1:7531");
      Object.assign(globalThis.location, { pathname: to.pathname, search: to.search, hash: to.hash });
    },
  };
}

// the address's defaults: no file, frame 0, no In or Out, no loop, Side by side, the wipe in the middle, no guides
const NONE = { file: null, f: 0, in: null, out: null, loop: false, cmp: "off", wipe: 0.5, g: [] };

test("the address reads file, f, in, out, loop, cmp, wipe and g, and defaults without them", () => {
  assert.deepEqual(readVideoAddress(""), NONE);
  assert.deepEqual(readVideoAddress(`?file=video:portrait.mp4&f=120&in=120&out=179&loop=1&cmp=wipe&wipe=0.25&g=${encodeURIComponent("title,crop,zone:captions")}`), {
    file: "video:portrait.mp4",
    f: 120,
    in: 120,
    out: 179,
    loop: true,
    cmp: "wipe",
    wipe: 0.25,
    g: ["title", "crop", "zone:captions"],
  });
});

test("cmp is read against the video's modes, wipe as a fraction 0–1, g's names as the guides it knows", () => {
  for (const cmp of ["off", "wipe", "flip", "diff"]) assert.equal(readVideoAddress(`?cmp=${cmp}`).cmp, cmp);
  for (const cmp of ["ghost", "onion", "side", ""]) assert.equal(readVideoAddress(`?cmp=${cmp}`).cmp, "off", `cmp=${cmp}`);
  for (const wipe of ["-0.1", "1.5", "x", ""]) assert.equal(readVideoAddress(`?wipe=${wipe}`).wipe, 0.5, `wipe=${wipe}`);
  assert.equal(readVideoAddress("?wipe=0").wipe, 0);
  assert.equal(readVideoAddress("?wipe=1").wipe, 1);
  assert.deepEqual(readVideoAddress("?g=action,grid,zone:,title,action").g, ["action", "title"]);
});

test("a zone's name is percent-encoded within g, so a comma or a % in it survives", () => {
  at("/a/clip-01/v/1");
  writeVideoAddress({ g: ["zone:top, left", "zone:50%", "title"] });
  assert.deepEqual(readVideoAddress(location.search).g, ["zone:top, left", "zone:50%", "title"]);
  assert.equal(new URLSearchParams(location.search).get("g"), "zone:top%2C%20left,zone:50%25,title");
});

test("the address drops what is not a frame: negative or broken numbers, an Out before In, a loop not 1", () => {
  assert.deepEqual(readVideoAddress("?f=-3&in=x&out=2.5&loop=yes"), NONE);
  assert.deepEqual(readVideoAddress("?in=50&out=20"), { ...NONE, in: 50 });
});

test("the address round-trips, every other key and the hash kept", () => {
  at("/a/clip-01/v/2?vs=1&p1=x#t-1a2b3c4d");
  const state = { file: "variant:a:cut 9×16.mp4", f: 120, in: 100, out: 179, loop: true, cmp: "flip", wipe: 0.25, g: ["action", "zone:captions"] };
  writeVideoAddress(state);
  assert.deepEqual(readVideoAddress(location.search), state);
  const q = new URLSearchParams(location.search);
  assert.deepEqual([q.get("vs"), q.get("p1"), q.get("cmp"), q.get("wipe"), q.get("g")], ["1", "x", "flip", "0.25", "action,zone:captions"]);
  assert.equal(location.hash, "#t-1a2b3c4d");
  assert.equal(location.pathname, "/a/clip-01/v/2");
});

test("writing a patch changes only its keys; null, 0 frames and an off loop leave the address", () => {
  at("/a/clip-01?file=video:a.mp4&f=12&in=4&out=40&loop=1&vs=3");
  writeVideoAddress({ f: 20 });
  assert.deepEqual(readVideoAddress(location.search), { ...NONE, file: "video:a.mp4", f: 20, in: 4, out: 40, loop: true });
  writeVideoAddress({ f: 0, in: null, out: null, loop: false });
  assert.equal(location.search, "?file=video%3Aa.mp4&vs=3");
  writeVideoAddress({ file: null });
  assert.equal(location.search, "?vs=3");
  writeVideoAddress({ cmp: "wipe", wipe: 0.333, g: ["title"] });
  assert.equal(location.search, "?vs=3&cmp=wipe&wipe=0.33&g=title");
  writeVideoAddress({ cmp: "off", wipe: 0.5, g: [] });
  assert.equal(location.search, "?vs=3", "Side by side, the middle and no guides leave the address");
  writeVideoAddress({ vs: "9", p2: "x" });
  assert.equal(location.search, "?vs=3", "a key the video does not own is never written");
});
