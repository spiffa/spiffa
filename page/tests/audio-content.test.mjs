// The audio content (src/viewer/content/audio.js; ui-spec.md section 34, Notes): how a spot of a sound is noted on
// the view's layout (the seconds shown across its width, the waveform's rows and the spectrogram's log Hz scale):
//   node --test page/tests/audio-content.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { hzToY, scaleOf, yToHz } from "../src/audio/scale.js";
import { audio, noteKindOf, toMediaOn, toScreenOn } from "../src/viewer/content/audio.js";

// a view of a 4 s sound fitted across 800 px: the waveform's rows 24–120, the spectrogram's 128–320 at 48 kHz
const LAYOUT = {
  start: 0,
  end: 4,
  width: 800,
  waveTop: 24,
  waveHeight: 96,
  specTop: 128,
  specHeight: 192,
  spec: true,
  scale: scaleOf(48000),
  duration: 4,
};
// the host of that view: its file of role mix:a, a role holding several files
const host = (layout = LAYOUT, extra = {}) => ({
  file: { role: "mix:a", name: "near.wav" },
  several: true,
  spec: layout.spec,
  handle: { layout: () => layout },
  ...extra,
});
const ctx = (view = host(), page = null) => ({ view, page, state: {} });
const close = (a, b, within = 0.6) => Math.abs(a - b) <= within;

test("a point of the view is its time across and its frequency down the spectrogram's scale, and back", () => {
  const [x, y] = toScreenOn(LAYOUT, [1, 1000]);
  assert.equal(x, 200);
  assert.ok(close(y, 128 + hzToY(1000, 192, LAYOUT.scale), 1e-9));
  const [t, hz] = toMediaOn(LAYOUT, [x, y]);
  assert.ok(close(t, 1, 1e-9) && close(hz, 1000, 1e-6), `back: ${t} s, ${hz} Hz`);
  // a time with no frequency (a note on the waveform) sits at the top of the waveform's rows, where its number shows
  assert.deepEqual(toScreenOn(LAYOUT, [2, null]), [400, 24 + 12]);
});

test("a hit names the time, and the frequency only over the spectrogram", () => {
  assert.deepEqual(audio.hit(host(), 200, 60), { time: 1 });
  const over = audio.hit(host(), 300, 128 + hzToY(500, 192, LAYOUT.scale));
  assert.equal(over.time, 1.5);
  assert.ok(close(over.hz, 500, 0.1), `${over.hz} Hz`);
  // the ruler above the waveform and the place below the view are no part of the sound
  assert.equal(audio.hit(host(), 200, 10), null);
  assert.equal(audio.hit(host(), 200, 330), null);
  // the spectrogram hidden: its rows are nothing to hit
  assert.equal(audio.hit(host({ ...LAYOUT, spec: false }), 200, 200), null);
});

test("rectAnchor over the waveform is a range of the file; over the spectrogram a range and a band", () => {
  assert.deepEqual(audio.rectAnchor([1, null, 1.5, null], ctx()), {
    kind: "audio",
    name: "near.wav",
    start: 1,
    end: 2.5,
  });
  const lowY = 128 + 150;
  const highY = 128 + 40;
  const [low, high] = [yToHz(lowY - 128, 192, LAYOUT.scale), yToHz(highY - 128, 192, LAYOUT.scale)];
  const band = audio.rectAnchor([0.5, low, 1.25, high - low], ctx());
  assert.equal(band.start, 0.5);
  assert.equal(band.end, 1.75);
  assert.ok(close(band.low, low, 0.05) && close(band.high, high, 0.05), `${band.low}–${band.high} Hz, want ${low}–${high}`);
  // cut to the sound and to the scale, kept to the millisecond and the tenth of a hertz
  assert.deepEqual(audio.rectAnchor([3.5, 10, 2, 30000], ctx()), {
    kind: "audio",
    name: "near.wav",
    start: 3.5,
    end: 4,
    low: 20,
    high: 20000,
  });
  assert.equal(audio.rectAnchor([1.2344, null, 1.0002, null], ctx()).end, 2.235);
  // nothing of the sound in it
  assert.equal(audio.rectAnchor([5, null, 1, null], ctx()), null);
  // a file alone in its role is not named; a panel of another version names the page
  const alone = host(LAYOUT, { several: false });
  assert.deepEqual(audio.rectAnchor([1, null, 1, null], ctx(alone, { asset: "sound-01", version: 2 })), {
    kind: "audio",
    start: 1,
    end: 2,
    page: { asset: "sound-01", version: 2 },
  });
});

test("a pin is a moment; each anchor is the kind of note its draft key names", () => {
  const moment = audio.pinAnchor({ time: 1.25, hz: 900 }, ctx());
  assert.deepEqual(moment, { kind: "audio", name: "near.wav", start: 1.25 });
  assert.equal(noteKindOf(moment), "pin");
  assert.equal(noteKindOf({ kind: "audio", start: 1, end: 2 }), "span");
  assert.equal(noteKindOf({ kind: "audio", start: 1, end: 2, low: 200, high: 800 }), "area");
});

test("describe: a moment, a range, a range and a band", () => {
  assert.equal(audio.describe({ kind: "audio", start: 1 }), "at 00:01.000");
  assert.equal(audio.describe({ kind: "audio", start: 1, end: 2.5 }), "on 00:01.000–00:02.500");
  assert.equal(
    audio.describe({
      kind: "audio",
      start: 12,
      end: 14.5,
      low: 200.4,
      high: 799.6,
    }),
    "on 00:12.000–00:14.500, 200–800 Hz",
  );
});

test("pinPoint: at the range's start, on the waveform or at the band's top; carried, at placedAnchor when it moved", () => {
  const source = {
    asset: "sound-01",
    version: 1,
    role: "audio",
    name: "noise.wav",
  };
  const onV2 = {
    asset: "sound-01",
    version: 2,
    role: "audio",
    name: "noise-shift.wav",
  };
  const t = {
    asset: "sound-01",
    version: 1,
    fileRole: "audio",
    anchor: { kind: "audio", start: 2, end: 3 },
    placement: "current",
  };
  const view = { spec: true };
  assert.deepEqual(
    audio.pinPoint(t, source, {
      sources: [source],
      onScreen: { asset: "sound-01", version: 1 },
      view,
    }),
    [2, null],
  );
  const band = { ...t, anchor: { ...t.anchor, low: 200, high: 800 } };
  assert.deepEqual(
    audio.pinPoint(band, source, {
      sources: [source],
      onScreen: { asset: "sound-01", version: 1 },
      view,
    }),
    [2, 800],
  );
  assert.deepEqual(
    audio.pinPoint(band, source, {
      sources: [source],
      onScreen: { asset: "sound-01", version: 1 },
      view: { spec: false },
    }),
    [2, null],
  );
  // on v2 the note made on v1 moved 1 s on with its sound
  const moved = {
    ...t,
    placement: "moved",
    placedAnchor: { kind: "audio", start: 3, end: 4 },
  };
  assert.deepEqual(
    audio.pinPoint(moved, onV2, {
      sources: [onV2],
      onScreen: { asset: "sound-01", version: 2 },
      view,
    }),
    [3, null],
  );
  // never carried while unknown, nor onto another role's file, nor onto another version's panel
  assert.equal(
    audio.pinPoint({ ...moved, placement: "unknown" }, onV2, {
      sources: [onV2],
      onScreen: { asset: "sound-01", version: 2 },
      view,
    }),
    null,
  );
  assert.equal(audio.pinPoint(moved, { ...onV2, role: "reference" }, { sources: [onV2], onScreen: { asset: "sound-01", version: 2 }, view }), null);
  assert.equal(
    audio.pinPoint(moved, onV2, {
      sources: [onV2],
      onScreen: { asset: "sound-01", version: 3 },
      view,
    }),
    null,
  );
  // a note naming its file shows only on that file of its role
  const named = {
    ...t,
    fileRole: "mix:a",
    anchor: { kind: "audio", name: "near.wav", start: 1 },
  };
  const cell = (name) => ({
    asset: "room-01",
    version: 1,
    role: "mix:a",
    name,
  });
  const on = { asset: "room-01", version: 1 };
  assert.deepEqual(
    audio.pinPoint({ ...named, asset: "room-01" }, cell("near.wav"), {
      sources: [cell("near.wav")],
      onScreen: on,
      view,
    }),
    [1, null],
  );
  assert.equal(
    audio.pinPoint({ ...named, asset: "room-01" }, cell("far.wav"), {
      sources: [cell("far.wav")],
      onScreen: on,
      view,
    }),
    null,
  );
  // the note being written shows where it is
  assert.deepEqual(audio.pinPoint({ anchor: { kind: "audio", start: 0.5, end: 1, low: 100, high: 300 } }, source, { draft: true, view }), [0.5, 300]);
});

test("a note keeps the role of the file it was made on (its draft's data.fileRole), for its Send", () => {
  // the anchor names its file only by name, so the role is the host's as the note is made, not the file shown at Send
  assert.equal(audio.fileRole(host(LAYOUT, { role: "mix:a" })), "mix:a");
  const shot = { image: [1400, 560], layout: LAYOUT, picture: Promise.resolve(null) };
  const { data } = audio.capture([{ view: host(LAYOUT, { role: "mix:a", handle: { layout: () => LAYOUT, shot: () => shot } }) }]);
  assert.equal(data.fileRole, "mix:a");
  assert.equal(data.layout, LAYOUT);
});

test("a Screenshot: the view shown, and a pin on its picture at the time and, over the spectrogram, the frequency", () => {
  const anchor = audio.screenshotAnchor({
    view: host(),
    image: [1400, 560],
    panels: [
      {
        view: host(),
        source: { asset: "room-01", version: 1 },
        label: "A · v1",
        place: [0, 0, 1, 1],
      },
    ],
  });
  assert.deepEqual(anchor, {
    kind: "audio",
    name: "near.wav",
    start: 0,
    end: 4,
    screenshot: {
      image: [1400, 560],
      panels: [
        {
          label: "A · v1",
          asset: "room-01",
          version: 1,
          role: "mix:a",
          name: "near.wav",
          rect: [0, 0, 1, 1],
        },
      ],
    },
  });
  // the picture's layout: the waveform's 168 rows, then the spectrogram's 336, 1400 px for the 4 s
  const layout = {
    start: 0,
    end: 4,
    width: 1400,
    waveTop: 0,
    waveHeight: 168,
    specTop: 168,
    specHeight: 336,
    spec: true,
    scale: scaleOf(48000),
    duration: 4,
  };
  assert.deepEqual(audio.shotPin(anchor, { layout }, [350, 80]), {
    panel: 0,
    pin: { time: 1 },
  });
  const { pin } = audio.shotPin(anchor, { layout }, [700, 168 + hzToY(2000, 336, layout.scale)]);
  assert.equal(pin.time, 2);
  assert.ok(close(pin.hz, 2000, 0.1), `${pin.hz} Hz`);
  assert.deepEqual(audio.shotPin(anchor, undefined, [700, 80]), {
    panel: 0,
    pin: null,
  });
});
