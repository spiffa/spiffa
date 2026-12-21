import { useSyncExternalStore } from "react";
import { sentence } from "../../api.js";

// The lines under a scene's canvas (ui-spec.md section 19, Readout): the readout of the spot under the pointer,
// "—" off the scene, in one muted Geist Mono line; the props the kit has no model of, a muted line shown only when
// there are any; and a warning line for each kit that did not load, with why, so its magenta boxes never read as art
// the kit lacks.

// a number of metres to one decimal, never "-0.0"
const one = (v) => (Math.round(v * 10) / 10 + 0).toFixed(1);

// the readout of a hit (pick.js hitScene), or of a pin's anchor: on a scene with a path, "54.2 m along the path ·
// left · 2.1 m off its edge · 0.4 m above it · ground · near barn-3 (barn) 4.2 m", inside the edge on the path and
// below it under the path's height; on one without, "(12.3, 0.4, -18.0) · ground · near barn-3 (barn) 4.2 m". What it
// is on as the server's words name a target (internal/scene words.go): its id and kind, else its kind; the prop nearest
// it when one is within 50 m.
export function readoutWords({ point, path, target, near }) {
  const on = target.id ? `${target.id} (${target.kind})` : target.kind;
  const nearest = near ? ` · near ${near.id} (${near.kind}) ${one(near.distance)} m` : "";
  if (!path) return `(${point.map(one).join(", ")}) · ${on}${nearest}`;
  const edge = path.fromEdge >= 0 ? `${one(path.fromEdge)} m off its edge` : `${one(-path.fromEdge)} m inside its edge`;
  const height = (path.above ?? 0) >= 0 ? `${one(path.above ?? 0)} m above it` : `${one(-path.above)} m below it`;
  return `${one(path.along)} m along the path · ${path.side} · ${edge} · ${height} · ${on}${nearest}`;
}

// the line of the props drawn as magenta boxes, `kinds` one for each (three-scene.js info.unmapped)
export function unmappedWords(kinds) {
  const names = [...new Set(kinds)].sort().join(", ");
  return kinds.length === 1
    ? `1 prop has no model in the kit: ${names}. It shows as a magenta box.`
    : `${kinds.length} props have no model in the kit: ${names}. They show as magenta boxes.`;
}

// the line of a kit that did not load (three-scene.js info.failed): why, and the kind of each of its props drawn as a
// magenta box
export function failedWords({ kit, error, kinds }) {
  const why = `Couldn't load the kit ${kit}: ${sentence(error)}`;
  const names = [...new Set(kinds)].sort().join(", ");
  if (kinds.length === 0) return why;
  return kinds.length === 1
    ? `${why} 1 of its props shows as a magenta box: ${names}.`
    : `${why} ${kinds.length} of its props show as magenta boxes: ${names}.`;
}

// The readout's words, outside React's state so a pointer move draws the line alone: get(), set(words or null),
// subscribe(fn)
export function createReadout() {
  let words = null;
  const listeners = new Set();
  return {
    get: () => words,
    set(next) {
      if (next === words) return;
      words = next;
      for (const fn of listeners) fn();
    },
    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
  };
}

// readout: createReadout's; unmapped: the kinds of panel A's magenta boxes whose kit did not fail; failed: panel A's
// kits that did not load (three-scene.js info.failed)
export default function Readout({ readout, unmapped, failed }) {
  const words = useSyncExternalStore(readout.subscribe, readout.get);
  return (
    <div className="flex flex-col gap-1">
      <p data-readout className="truncate font-mono text-code text-muted">
        {words ?? "—"}
      </p>
      {failed.map((kit) => (
        <p key={kit.kit} className="text-sm text-warning">
          {failedWords(kit)}
        </p>
      ))}
      {unmapped.length > 0 && <p className="text-sm text-muted">{unmappedWords(unmapped)}</p>}
    </div>
  );
}
