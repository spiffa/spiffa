import { NO_PROJECT } from "../project.js";

// A note's draft key (ui-spec.md section 12), the one place the page makes and reads it: a pin's, a span's, an area's, a
// rectangle's, a Screenshot's, an Adjust's or a passage's (kind "pin", "span", "area", "rectangle", "screenshot", "adjust"
// or "text"; a scene's notes take pins, spans, areas, Screenshots and Adjusts, a model's pins, Screenshots and Adjusts, a
// picture's and a video's pins, rectangles and Screenshots, a sound's pins, spans, areas and Screenshots, a text's
// passages) on version n of an asset, as
// new:<asset>/<n>:<kind>:<clientId>, with the clientId its Send goes with, so a retried Send finds the thread the first
// made; <asset> is the slug, or <handle>:<slug> for another project's asset, as the page names it, and api.js keeps it
// on the server as <handle>:<slug> (storedDraftKey). The server removes the draft under that key in the write that
// makes the note's thread (Go's noteDraftKey, internal/service/drafts.go); both are tested against
// testdata/drafts/note-keys.json.
export const noteDraftKey = (asset, version, kind, clientId) => `new:${asset}/${version}:${kind}:${clientId}`;

// a note's draft key read back as {asset, version, kind, clientId}; null for another key, or with `kind`, for a note
// of another kind
export function noteDraftOf(key, kind) {
  const m = key.match(/^new:(.+)\/(\d+):(pin|span|area|rectangle|screenshot|adjust|text):([0-9a-f-]+)$/);
  return m && (!kind || m[3] === kind) ? { asset: m[1], version: Number(m[2]), kind: m[3], clientId: m[4] } : null;
}

// A key on an asset's version: general:<asset>/<n> (a general comment's), new:<asset>/<n>:… (a note's, a line's), its
// asset named by its slug alone or as <handle>:<slug> (a slug has no ':', a handle no '/' or ':')
const ON_VERSION = /^(general|new):(?:([^:/]+):)?([^:]+?)\/(\d+)(:.*)?$/;

// A draft key as the server keeps it (ui-spec.md section 12): a key on an asset's version names the asset by its
// project, general:<handle>:<slug>/<n>, new:<handle>:<slug>/<n>…, with NO_PROJECT for an asset in no project, so two
// projects' assets of the same slug never share a draft. `handle` is the project of the page the key was made on (its
// address's, NO_PROJECT outside one): its slug alone names its own asset. A key named with its project already, and
// one on no asset's version (reply:, edit:, decide:), stay as they are.
export function storedDraftKey(key, handle) {
  const m = key.match(ON_VERSION);
  return m && !m[2] ? `${m[1]}:${handle}:${m[3]}/${m[4]}${m[5] ?? ""}` : key;
}

// A stored draft key as the pages of the project with that handle name it: by its slug alone for an asset of their
// own project, else as it is (storedDraftKey's reverse)
export function draftKeyAt(key, handle) {
  const m = key.match(ON_VERSION);
  return m?.[2] === handle ? `${m[1]}:${m[3]}/${m[4]}${m[5] ?? ""}` : key;
}

// The stored key a draft on version n moves to once its asset is named `name` (<handle>:<slug>, as the server answers
// it now): a key that names it otherwise (an old slug, an old handle, or a slug alone, as a page before keys named the
// project saved it); null for a key that names it so, or is on no asset's version n.
export function movedDraftKey(key, name, n) {
  const m = key.match(ON_VERSION);
  if (!m || Number(m[4]) !== n || (m[2] && `${m[2]}:${m[3]}` === name)) return null;
  return `${m[1]}:${name}/${n}${m[5] ?? ""}`;
}

// an asset's name by its project, <handle>:<slug>: a name with its project as it is, a slug alone in the project with
// that handle
export const nameIn = (name, handle) => (name.includes(":") ? name : `${handle ?? NO_PROJECT}:${name}`);
