// What the 2D viewer loads of a picture file (ui-spec.md section 29, States; the remote rule): a picture the server
// gave no zoom tiles loads whole, as one image, when the browser draws its type and it is small (long side at most
// 2048 px and at most 4 MB), or on the local listener; one with tiles loads them once they are made. Until then, or
// after they failed, nothing loads but its thumbnail, and the original only on the local listener, where Load original
// offers it: with remote access the original of a large picture is never fetched, nor of one the
// browser cannot draw (a KTX2 texture, a TIFF without tiles) anywhere, nor of a phone photo its EXIF orientation turns
// (the server's meta.orientation above 1), which the server always tiles upright: browsers turn such a picture drawn
// whole by its type (a JPEG, never a WebP), and Spiffa's frame, its notes' spots, is the upright one.
import { blobUrl } from "../api.js";
import { DRAWN } from "./pictures.js";

// the most a picture without tiles may be to load whole with remote access (derive.NeedsTiles's bounds)
const SMALL_SIDE = 2048;
const SMALL_SIZE = 4 << 20;

// whether a picture's EXIF orientation turns it (the server's meta.orientation)
const isTurned = (file) => (file.meta?.orientation ?? 1) > 1;

// whether a picture is over the bounds below which it loads whole remotely: its size, and its long side when the
// server recorded its pixels
const isLarge = (file) => {
  const [w, h] = file.meta?.pixels ?? [];
  return file.size > SMALL_SIZE || Math.max(w || 0, h || 0) > SMALL_SIDE;
};

// pictureSource(file, {local}) → {type: 'dzi', url} | {type: 'image', url} | {type: 'pending' | 'failed' | 'large' |
// 'unsupported', thumb, original, error?}: the tiles' Deep Zoom file once they are done; without tiles, the picture
// whole when the browser draws it and it is small or `local` is true, else `large` (over the bounds, remotely) or
// `unsupported` (a type the browser cannot draw), which load nothing; else the tiles' state, with `thumb` their
// thumbnail's address (null while there is none), `original` {url, size} only when `local` is true (Chrome.jsx
// useLocal: null while not known is not local) and the picture is not turned, and a failure's `error`.
export function pictureSource(file, { local }) {
  const { tiles } = file;
  const url = blobUrl(file.hash, file.name);
  if (!tiles) {
    if (!DRAWN.includes(file.mime)) return { type: "unsupported", thumb: null, original: null };
    return local !== true && isLarge(file) ? { type: "large", thumb: null, original: null } : { type: "image", url };
  }
  if (tiles.state === "done") return { type: "dzi", url: `/api/tiles/${tiles.hash}/image.dzi` };
  const waiting = { thumb: tiles.thumb ? blobUrl(tiles.thumb) : null, original: local === true && !isTurned(file) ? { url, size: file.size } : null };
  return tiles.state === "failed" ? { type: "failed", ...waiting, error: tiles.error } : { type: "pending", ...waiting };
}
