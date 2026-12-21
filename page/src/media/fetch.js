// What the video and sound viewers read from the server beside a version: their fetches live here, not in
// api.js.
import { api, blobUrl } from "../api.js";

// The stats of version n's video or sound file of `role` named `name` (api.MediaStats): {state, stats, previous,
// changes, error}, state pending while they are made.
export const mediaStats = (slug, n, role, name) =>
  api("GET", `/api/assets/${slug}/-/versions/${n}/media-stats?${new URLSearchParams({ role, name })}`);

// A sound's peaks, the server's audio-peaks file by its hash: {spiffaPeaks, rate, channels, duration, data},
// data a channel's [max, min, …] pairs per bucket.
export async function mediaPeaks(hash) {
  const res = await fetch(blobUrl(hash));
  if (!res.ok) throw new Error(`the peaks: ${res.status} ${res.statusText}`);
  return res.json();
}

// The address of tile `tile` of `s` seconds of the spectrogram of the sound (or video) of `hash`, `rev` the
// recipe's (audio/tiles.js spectrogramRev), so the browser may keep a drawn tile for good: the PNG once drawn, else,
// after up to 15 s, 202 and {state, error?}.
export const spectrogramUrl = (hash, tile, s, rev) => `/api/media/${hash}/spectrogram?${new URLSearchParams({ tile, s, r: rev })}`;
