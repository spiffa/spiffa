// The audio viewer's keys (ui-spec.md section 34, Keys), a pure table: audioKey(name, event, state) is the
// action of the key `name` (viewer/viewer-keys.js keyName's) pressed with `event` (its shiftKey) while the viewer is in
// `state` ({room}, whether the listening room shows), or null for a key the viewer does not take. AudioViewer.jsx acts
// on it through bindViewerKeys, which already keeps ↑ ↓ ← → to the view and no key with Ctrl, ⌘ or Alt.
//
// Actions: play (play or pause), skip {by} (seconds on, or back when negative), in and out (In and Out at the
// playhead), clear (both cleared), loop (the loop on or off), spectrogram (shown or hidden), pin (a note), and while the
// listening room shows: mix {index} (its column from 0), situation {by} (the row before or after) and swap (the last
// two cells, in turn).

const SKIPS = { ArrowLeft: -1, ArrowRight: 1 };
const PLAIN = { Space: "play", i: "in", o: "out", s: "spectrogram", n: "pin" };
const SITUATIONS = { ArrowUp: -1, ArrowDown: 1 };

export function audioKey(name, { shiftKey = false } = {}, { room = false } = {}) {
  if (name in SKIPS) return { type: "skip", by: SKIPS[name] * (shiftKey ? 10 : 1) };
  if (name === "l") return shiftKey ? { type: "loop" } : null;
  if (name === "x") return shiftKey ? { type: "clear" } : room ? { type: "swap" } : null;
  if (Object.hasOwn(PLAIN, name)) return { type: PLAIN[name] };
  if (!room) return null;
  if (/^[1-9]$/.test(name)) return { type: "mix", index: Number(name) - 1 };
  if (name in SITUATIONS) return { type: "situation", by: SITUATIONS[name] };
  return null;
}
