// A version's video and sound files, and what the viewers play of each (ui-spec.md sections 33 and 34): a video only
// ever plays its playable copy, the server's H.264 proxy, and a sound its light copy with remote access, as a
// model's (viewer/light-copy.js), else its original.
import { blobUrl, mediaOf } from "../api.js";
import { fileToLoad } from "../viewer/light-copy.js";

// the roles a viewer's files come from, in the order it lists them: a role's name, or a prefix ending in ":"
const ROLES = {
  video: ["video", "variant:", "reference"],
  audio: ["audio", "mix:", "situation:", "variant:", "reference"],
};
const rank = (kind, role) => ROLES[kind].findIndex((r) => (r.endsWith(":") ? role.startsWith(r) : role === r));

// The files of `version` that the `kind` ("video" or "audio") viewer plays, [{file, role, name}]: those of its MIME in
// the kind's roles, by role (video: video, then variant:*, then reference; audio: audio, mix:*, situation:*,
// variant:*, reference) and in file order within one.
export function mediaFiles(version, kind) {
  return version.files
    .filter((file) => mediaOf(file.mime) === kind && rank(kind, file.role) >= 0)
    .map((file, at) => ({ file, at, rank: rank(kind, file.role) }))
    .sort((a, b) => a.rank - b.rank || a.at - b.at)
    .map(({ file }) => ({ file, role: file.role, name: file.name }));
}

// What the `kind` viewer plays of a video or sound file Spiffa has the bytes of: {url, state, reason, originalSize,
// copy}. state 'ready' plays url, a playable copy when copy is true; 'pending' plays nothing while the copy is made,
// 'failed' nothing as it could not be made (reason says why), and 'none' nothing as the file has no video. A video
// always plays its view (File.View, its proxy), never its original; a sound what light-copy.js fileToLoad loads on the
// listener `local` (useLocal's), its original while it has no view.
export function playable(file, kind, local) {
  const result = (state, { url = null, reason = null, copy = false } = {}) => ({ url, state, reason, originalSize: file.size, copy });
  if (kind === "video") {
    const { view } = file;
    if (file.media?.noVideo) return result("none");
    if (view?.state === "done") return result("ready", { url: blobUrl(view.hash), copy: true });
    if (view?.state === "failed") return result("failed", { reason: view.error });
    return result("pending");
  }
  const load = fileToLoad(file, local);
  if (load.state === "original" || load.state === "copy") return result("ready", { url: load.url, copy: load.state === "copy" });
  if (load.state === "copy-failed") return result("failed", { reason: load.error });
  return result("pending");
}
