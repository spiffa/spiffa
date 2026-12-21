// The video viewer's keys (ui-spec.md section 33, Keys), a pure table: videoKey(name, event, state) is the
// action of the key `name` (viewer/viewer-keys.js keyName's) pressed with `event` (its shiftKey) while the viewer is in
// `state` ({cmp}, its compare mode), or null for a key the viewer does not take. VideoViewer.jsx acts on it through
// bindViewerKeys, which already keeps ← → to the frame area and no key with Ctrl, ⌘ or Alt.
//
// Actions: play (play or pause), flip (A/B flip), forward (L: play, then 2×, then 4×), back (J: step back a frame per
// frame-time, again doubled), step {by} (frames on, or back when negative), first and last (the first and the last
// frame), in and out (In and Out at the frame shown), clear (both cleared), loop (the loop on or off), pin (drop a pin)
// and away (put the tool away).

const STEPS = { ArrowLeft: -1, ArrowRight: 1 };
const PLAIN = { k: "play", j: "back", Home: "first", End: "last", i: "in", o: "out", n: "pin", Escape: "away" };

export function videoKey(name, { shiftKey = false } = {}, { cmp = null } = {}) {
  if (name === "Space") return { type: cmp === "flip" ? "flip" : "play" };
  if (name in STEPS) return { type: "step", by: STEPS[name] * (shiftKey ? 10 : 1) };
  if (name === "l") return { type: shiftKey ? "loop" : "forward" };
  if (name === "x") return shiftKey ? { type: "clear" } : null;
  return Object.hasOwn(PLAIN, name) ? { type: PLAIN[name] } : null;
}
