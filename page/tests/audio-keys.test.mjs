// The audio viewer's keys and address (ui-spec.md section 34, Keys; docs/automation.md "A sound's keys"): audioKey's
// table, each key as viewer/viewer-keys.js keyName names it, and audio/address.js read and written with location and
// history faked:
//   node --test page/tests/audio-keys.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { readAudioAddress, writeAudioAddress } from "../src/audio/address.js";
import { audioKey } from "../src/audio/keys.js";
import { keyName } from "../src/viewer/viewer-keys.js";

// a keydown as the browser sends it: `key` and `code`, Shift held or not
const press = (key, code, shiftKey = false) => ({ key, code, shiftKey });
// the action of a key pressed in the viewer's state (`room`: the listening room shows)
const act = (e, state = { room: false }) => audioKey(keyName(e), e, state);

const KEYS = {
  Space: press(" ", "Space"),
  "←": press("ArrowLeft", "ArrowLeft"),
  "→": press("ArrowRight", "ArrowRight"),
  "Shift+←": press("ArrowLeft", "ArrowLeft", true),
  "Shift+→": press("ArrowRight", "ArrowRight", true),
  I: press("i", "KeyI"),
  O: press("o", "KeyO"),
  "Shift+X": press("X", "KeyX", true),
  "Shift+L": press("L", "KeyL", true),
  S: press("s", "KeyS"),
  N: press("n", "KeyN"),
  "1–9": press("3", "Digit3"),
  "↑": press("ArrowUp", "ArrowUp"),
  "↓": press("ArrowDown", "ArrowDown"),
  X: press("x", "KeyX"),
};

// the keys of ui-spec.md section 34's Keys table, as its first column writes them
function specKeys() {
  const spec = readFileSync(new URL("../docs/ui-spec.md", import.meta.url), "utf8");
  const section = spec.slice(spec.indexOf("## 34. Audio viewer"));
  const table = section.slice(section.indexOf("### Keys"), section.indexOf("### Listening room"));
  return table
    .split("\n")
    .filter((line) => line.startsWith("| ") && !/^\| (Key|---)/.test(line))
    .flatMap((line) => line.split("|")[1].split(","))
    .map((key) => key.trim());
}

test("every key of ui-spec 34's Keys table maps to an action while the listening room shows", () => {
  const keys = specKeys();
  assert.ok(keys.length >= 15, `the table's keys: ${keys}`);
  for (const key of keys) {
    assert.ok(KEYS[key], `${key} is in the table but not in this test`);
    assert.notEqual(act(KEYS[key], { room: true }), null, `${key} maps to nothing`);
  }
});

test("each key's action", () => {
  assert.deepEqual(act(KEYS.Space), { type: "play" });
  assert.deepEqual(act(KEYS["←"]), { type: "skip", by: -1 });
  assert.deepEqual(act(KEYS["→"]), { type: "skip", by: 1 });
  assert.deepEqual(act(KEYS["Shift+←"]), { type: "skip", by: -10 });
  assert.deepEqual(act(KEYS["Shift+→"]), { type: "skip", by: 10 });
  assert.deepEqual(act(KEYS.I), { type: "in" });
  assert.deepEqual(act(KEYS.O), { type: "out" });
  assert.deepEqual(act(KEYS["Shift+L"]), { type: "loop" });
  assert.deepEqual(act(KEYS.S), { type: "spectrogram" });
  assert.deepEqual(act(KEYS.N), { type: "pin" });
});

test("Shift+X clears In and Out, with or without the listening room", () => {
  assert.deepEqual(act(KEYS["Shift+X"]), { type: "clear" });
  assert.deepEqual(act(KEYS["Shift+X"], { room: true }), { type: "clear" });
});

test("the listening room's keys act only while it shows", () => {
  const room = { room: true };
  for (const [digit, index] of [["1", 0], ["5", 4], ["9", 8]]) {
    assert.deepEqual(act(press(digit, `Digit${digit}`), room), { type: "mix", index });
    assert.deepEqual(act(press(digit, `Numpad${digit}`), room), { type: "mix", index });
    assert.equal(act(press(digit, `Digit${digit}`)), null, `${digit} without the room`);
  }
  assert.deepEqual(act(KEYS["↑"], room), { type: "situation", by: -1 });
  assert.deepEqual(act(KEYS["↓"], room), { type: "situation", by: 1 });
  assert.deepEqual(act(KEYS.X, room), { type: "swap" });
  for (const key of ["↑", "↓", "X"]) assert.equal(act(KEYS[key]), null, `${key} without the room`);
});

test("L alone, 0, F and other keys map to null", () => {
  for (const e of [press("l", "KeyL"), press("0", "Digit0"), press("f", "KeyF"), press("k", "KeyK"), press("Home", "Home"), press("Escape", "Escape")]) {
    assert.equal(act(e, { room: true }), null, `${e.key} (${e.code})`);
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

// the address's defaults: the first sound, the start, no In or Out, no loop, fitted, the spectrogram shown
const NONE = { file: null, t: 0, in: null, out: null, loop: false, zoom: null, spec: true, cell: null, raw: false };

test("the address reads file, t, in, out, loop, zoom, spec, cell and raw, and defaults without them", () => {
  assert.deepEqual(readAudioAddress(""), NONE);
  assert.deepEqual(readAudioAddress("?file=mix:a:near.wav&t=12.345&in=12.000&out=14.500&loop=1&zoom=200&spec=0&cell=a~near&raw=1"), {
    file: "mix:a:near.wav",
    t: 12.345,
    in: 12,
    out: 14.5,
    loop: true,
    zoom: 200,
    spec: false,
    cell: "a~near",
    raw: true,
  });
});

test("the address drops what is not a time: negative or broken numbers, an Out not after In, a zero zoom", () => {
  assert.deepEqual(readAudioAddress("?t=-3&in=x&out=&loop=yes&zoom=0&spec=no&cell=&raw=yes"), NONE);
  assert.deepEqual(readAudioAddress("?in=5&out=2"), { ...NONE, in: 5 });
  assert.deepEqual(readAudioAddress("?in=5&out=5"), { ...NONE, in: 5 });
});

test("the address round-trips, every other key and the hash kept", () => {
  at("/a/sound-01/v/2?vs=1&cell=a~near#t-1a2b3c4d");
  const state = { file: "audio:theme.flac", t: 12.345, in: 12, out: 14.5, loop: true, zoom: 200, spec: false, cell: "vs~audio:theme.flac", raw: true };
  writeAudioAddress(state);
  assert.deepEqual(readAudioAddress(location.search), state);
  const q = new URLSearchParams(location.search);
  assert.deepEqual([q.get("vs"), q.get("cell"), q.get("raw"), q.get("t"), q.get("in"), q.get("out"), q.get("zoom")], ["1", "vs~audio:theme.flac", "1", "12.345", "12.000", "14.500", "200"]);
  assert.equal(location.hash, "#t-1a2b3c4d");
  assert.equal(location.pathname, "/a/sound-01/v/2");
});

test("writing a patch changes only its keys; the defaults leave the address", () => {
  at("/a/sound-01?file=audio:a.wav&t=2&in=1&out=3&loop=1&vs=3");
  writeAudioAddress({ t: 2.5 });
  assert.deepEqual(readAudioAddress(location.search), { ...NONE, file: "audio:a.wav", t: 2.5, in: 1, out: 3, loop: true });
  writeAudioAddress({ t: 0, in: null, out: null, loop: false, zoom: null, spec: true });
  assert.equal(location.search, "?file=audio%3Aa.wav&vs=3");
  writeAudioAddress({ file: null });
  assert.equal(location.search, "?vs=3");
  writeAudioAddress({ vs: "9" });
  assert.equal(location.search, "?vs=3", "a key the sound viewer does not own is never written");
  writeAudioAddress({ cell: "a~far", raw: true });
  assert.equal(location.search, "?vs=3&cell=a%7Efar&raw=1");
  writeAudioAddress({ cell: null, raw: false });
  assert.equal(location.search, "?vs=3");
});

test("every key of automation.md's \"A sound's keys\" this viewer owns is written as read", () => {
  const doc = readFileSync(new URL("../docs/automation.md", import.meta.url), "utf8");
  const section = doc.slice(doc.indexOf("## A sound's keys"), doc.indexOf("## window.spiffaViewer"));
  const keys = [...section.matchAll(/^\| `(\w+)` \|/gm)].map((m) => m[1]);
  assert.deepEqual(keys, ["file", "t", "in", "out", "loop", "zoom", "spec", "cell", "raw"]);
  for (const key of keys) assert.ok(Object.hasOwn(readAudioAddress(""), key), `${key} is read`);
});
