// The owner's bookmarks of an asset (ui-spec.md section 27): views 1–9 kept on the server in the asset's meta.views
// (api.SavedView: {camera, view, updated}), so every device shares them. A bookmark is what a Screenshot's anchor keeps
// of the view (content.js screenshotAnchor) without its picture: the camera (a scene's with its name) and the view,
// with the pose in it; recalling one is Go to view of that anchor, and leaves the address's preset at its number, as
// the address's preset=3 opens at bookmark 3 (url.js preset). Pure: no React.
import { poseWords } from "./media.js";

export const SLOTS = ["1", "2", "3", "4", "5", "6", "7", "8", "9"];

// the camera the address's preset names (Viewer.jsx: the preset kept while the camera stays there): a slot's, 1–9, is
// that bookmark's camera (null while it holds none); any other is the named view's of that name (content.js cameras, as
// `named()` gives them, asked only then), null where the content cannot give it
export const presetCamera = (preset, views, named) => (!preset ? null : SLOTS.includes(preset) ? (views?.[preset]?.camera ?? null) : (named()?.[preset]?.camera ?? null));

// the first slot no bookmark holds, or null when all nine are set
export const freeSlot = (views) => SLOTS.find((key) => !views?.[key]) ?? null;

// a name's first letter in lower case, but for an initialism ("UV checker")
const lower = (words) => (/^[A-Z][A-Z]/.test(words) ? words : `${words[0].toLowerCase()}${words.slice(1)}`);

// a bookmark in words, from what it holds: "3 · Throat, clay", its named view's (or a scene camera's) words, else the
// content's words for a name it does not know (names.unknown(name), a scene camera its data does not define), else
// "Camera", then its override view and its pose; names {views: {name: words}, overrides: {kind: words}, unknown?}
export function bookmarkWords(key, saved, names) {
  const named = saved?.view?.preset ?? saved?.camera?.name;
  const override = saved?.view?.override;
  const pose = saved?.view?.pose;
  const parts = [names.views[named] ?? (named && names.unknown?.(named)) ?? "Camera", ...(override && names.overrides[override] ? [lower(names.overrides[override])] : []), ...(pose ? [poseWords(pose)] : [])];
  return `${key} · ${parts.join(", ")}`;
}

// the bookmark of a view, from its anchor ({camera, view, pose?}): its camera, and its view with the pose in it
export const bookmarkOf = ({ camera, view = {}, pose }) => ({ camera, view: { ...view, ...(pose && { pose }) } });

// the anchor Go to view takes to a bookmark
export const anchorOf = ({ camera, view = {} }) => ({ camera, view, ...(view.pose && { pose: view.pose }) });
