// Light copies (ui-spec.md section 18, "Light copy"): a heavy model, one with a `view` entry (the server's light copy:
// every triangle, textures at most 2048 px), loads its copy with remote access, and never its
// original unasked; on the local listener the original always loads.
import { blobUrl, mediaOf } from "../api.js";

// What the chip beside a light copy says
export const COPY_WORDS = "Light copy · textures 2048 · every triangle";

// The file the viewer loads for a version's file: {url, state, originalSize, error}.
//   local: true with local access, false with remote (its health has no `local`), null while not known yet
//   copy: the address's copy=1, which loads a done copy on any listener (server pictures)
//   original: Load original was pressed, the only way the original loads remotely
// state 'original' and 'copy' load url; 'copy-pending' (the copy queued or running) and 'copy-failed' (error says why)
// load nothing until the copy is done or Load original is pressed; 'waiting', a heavy file while the listener is not
// known yet, loads nothing yet; 'missing', a file Spiffa has no bytes of (its `missing` says why), never loads.
// originalSize is the original's, for Load original.
export function fileToLoad(file, local, { copy = false, original = false } = {}) {
  const { view } = file;
  const load = (state, hash = null) => ({ url: hash && blobUrl(hash, file.name), state, originalSize: file.size, error: null });
  if (file.missing) return load("missing");
  if (!view || original) return load("original", file.hash);
  if (view.state === "done" && (copy || local === false)) return load("copy", view.hash);
  if (local === true) return load("original", file.hash);
  if (local === null) return load("waiting");
  if (view.state === "failed") return { ...load("copy-failed"), error: view.error };
  return load("copy-pending");
}

// Whether a panel shows a file as a picture, which the browser draws as it is (a linked image's version): an image Spiffa
// has the bytes of. A missing one is no picture to load, but a file the panel shows the missing file's card of.
export const isPicture = (file) => Boolean(file) && !file.missing && mediaOf(file.mime) === "image";

// what a model panel's missing file's card calls the file (ui-spec.md section 21): "This picture was …" for an image,
// "This model file was …" for anything else
export const fileWord = (file) => (mediaOf(file.mime) === "image" ? "picture" : "model file");

// Why a lineup member is left out of its panel, in the words after its name (ui-spec.md section 28; null: its file
// loads): fileToLoad's state of its file. Remotely a member whose light copy is not made yet waits for it, as no
// original loads there unasked; a member Spiffa has no bytes of says what happened to them.
export function leftOutWords(load) {
  if (load.state === "original" || load.state === "copy") return null;
  if (load.state === "copy-failed") return "couldn't make a light copy";
  if (load.state === "missing") return "no file";
  return "light copy being made";
}
