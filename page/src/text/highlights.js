// The passages of notes on the text drawn on the page (ui-spec.md section 30, "Passages"), painted with the CSS Custom
// Highlight API, so the drawn text is never changed: the entry spiffa-note holds the passages of the notes shown, and
// spiffa-note-active the one selected (the note beside the text, or the passage being commented on). Their colours are
// TextViewer's ::highlight() rules. A comparison's words added and removed are spiffa-ins and spiffa-del (paintChanges).
import { sourceToRange } from "./sourcemap.js";

const NOTE = "spiffa-note";
const ACTIVE = "spiffa-note-active";

const supported = () => typeof CSS !== "undefined" && Boolean(CSS.highlights) && typeof Highlight !== "undefined";

// Paints the passages of `notes` ([{id, anchor, placedAnchor}]: a thread, or a draft's {id, anchor}) in root, each where
// the server placed it on the version on screen (placedAnchor) else where it was written (anchor), through the stamped
// source offsets (sourcemap.js sourceToRange); the note whose id is `active` in spiffa-note-active, the rest in spiffa-note.
// A passage not drawn is left out. Without the API nothing is painted, and nothing fails.
export function paint(root, notes, active) {
  if (!supported()) return;
  const shown = new Highlight();
  const selected = new Highlight();
  selected.priority = 1;
  for (const note of notes) {
    const { start, end } = note.placedAnchor ?? note.anchor;
    const range = root && sourceToRange(root, start, end);
    if (range) (note.id === active ? selected : shown).add(range);
  }
  CSS.highlights.set(NOTE, shown);
  CSS.highlights.set(ACTIVE, selected);
}

// Takes the passages' highlights off the page, as the text leaves it.
export function unpaint() {
  if (!supported()) return;
  CSS.highlights.delete(NOTE);
  CSS.highlights.delete(ACTIVE);
}

// the words added and removed of a comparison (text/Compare.jsx), whose colours are its ::highlight() rules
const INS = "spiffa-ins";
const DEL = "spiffa-del";

// Paints a comparison's ranges: `ins` (DOM ranges) the words added, `del` the words removed.
export function paintChanges(ins, del) {
  if (!supported()) return;
  CSS.highlights.set(INS, new Highlight(...ins));
  CSS.highlights.set(DEL, new Highlight(...del));
}

// Takes a comparison's highlights off the page, as it leaves.
export function unpaintChanges() {
  if (!supported()) return;
  CSS.highlights.delete(INS);
  CSS.highlights.delete(DEL);
}
