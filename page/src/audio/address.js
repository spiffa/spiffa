// The audio viewer's part of the address (ui-spec.md section 34; docs/automation.md "A sound's keys"), its own, as a
// sound shows in one panel and url.js's state is the 3D viewer's: the file shown, `file` (<role>:<name>, views/index.js
// fileParam), the playhead `t`, In and Out, `in` and `out`, in seconds, `loop=1`, the scale `zoom` in pixels a second,
// `spec=0` with the spectrogram hidden, the listening room's cell playing, `cell` (<mix>~<situation>, or
// vs~<role>:<name> for the compared version's; audio/room.js cellAt), and `raw=1` for Raw levels, so a reload and a
// copied link show the same. Every other key of the address is left as it is.

// a time of the address: seconds from 0, else null
function secondsOf(value) {
  if (value === null || !/^\d*\.?\d+$/.test(value)) return null;
  return Number(value);
}

// The address's sound keys from `search` (location.search): {file, t, in, out, loop, zoom, spec, cell, raw}; file null
// for the version's first sound, t 0 without one, in and out null without them (an Out not after In is dropped), loop a
// boolean, zoom null for the whole sound fitted, spec false only with spec=0, cell null without one, raw true only with
// raw=1.
export function readAudioAddress(search) {
  const q = new URLSearchParams(search);
  const [inAt, outAt] = [secondsOf(q.get("in")), secondsOf(q.get("out"))];
  const zoom = secondsOf(q.get("zoom"));
  return {
    file: q.get("file") || null,
    t: secondsOf(q.get("t")) ?? 0,
    in: inAt,
    out: outAt !== null && (inAt === null || outAt > inAt) ? outAt : null,
    loop: q.get("loop") === "1",
    zoom: zoom > 0 ? zoom : null,
    spec: q.get("spec") !== "0",
    cell: q.get("cell") || null,
    raw: q.get("raw") === "1",
  };
}

// a time as the address writes it, to the millisecond
const seconds = (v) => (v === null || v === undefined ? null : v.toFixed(3));

// how each key is written, null to leave it out of the address
const WRITE = {
  file: (v) => v || null,
  t: (v) => (v ? seconds(v) : null),
  in: seconds,
  out: seconds,
  loop: (v) => (v ? "1" : null),
  zoom: (v) => (v ? String(Math.round(v * 100) / 100) : null),
  spec: (v) => (v === false ? "0" : null),
  cell: (v) => v || null,
  raw: (v) => (v ? "1" : null),
};

// Writes `patch`, some of {file, t, in, out, loop, zoom, spec, cell, raw}, into the address with history.replaceState, keeping its
// other keys and its hash; a key not of these is not written.
export function writeAudioAddress(patch) {
  const q = new URLSearchParams(location.search);
  for (const [key, value] of Object.entries(patch)) {
    if (!Object.hasOwn(WRITE, key)) continue;
    const written = WRITE[key](value);
    if (written === null) q.delete(key);
    else q.set(key, written);
  }
  const search = q.toString();
  history.replaceState(history.state, "", `${location.pathname}${search ? `?${search}` : ""}${location.hash}`);
}
