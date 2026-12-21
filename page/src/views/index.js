import { lazy } from "react";
import { mediaOf } from "../api.js";
import Basic from "./Basic.jsx";

// Which view draws an asset's Review tab (Asset.jsx). Each view but Basic is its own chunk, loaded when it is first
// shown, so the 3D, 2D, text, video and sound viewers never weigh on the rest of the page. Every view takes the same
// props: {asset, version, label, other, general, derived, comparing, onAddress, threads, open, goTo}.
const Model = lazy(() => import("./Model.jsx"));
const Scene = lazy(() => import("./Scene.jsx"));
const ImageView = lazy(() => import("./Image.jsx"));
const TextView = lazy(() => import("./Text.jsx"));
const VideoView = lazy(() => import("./Video.jsx"));
const AudioView = lazy(() => import("./Audio.jsx"));

// `kind`: what the view shows, which viewer/compare.js PANEL_KINDS_OF keys; `panels`: the view compares in panels of
// its own (p1…p4 in the address), else beside it (?vs=)
const VIEWS = {
  model: { kind: "model", View: Model, panels: true },
  scene: { kind: "scene", View: Scene, panels: true },
  image: { kind: "image", View: ImageView, panels: true },
  text: { kind: "text", View: TextView, panels: false },
  video: { kind: "video", View: VideoView, panels: false },
  audio: { kind: "audio", View: AudioView, panels: false },
};
const BASIC = { kind: null, View: Basic, panels: false };

// ?file=<role>:<name> in the address: a file of any asset opened in the view of what it is (ui-spec.md sections 29, 30,
// 33 and 34)
export const fileParam = (file) => `${file.role}:${file.name}`;
export const urlFile = () => new URLSearchParams(location.search).get("file");

// the file of the version that `key` (?file=) names, null for none (a role holds ":" too, so the key is matched whole)
export const fileOf = (version, key) => (key && version?.files.find((f) => fileParam(f) === key)) || null;

// The view of an asset's Review tab, {kind, View, panels}: a picture, a text, a video or a sound file named by ?file=
// (`file`) in the 2D, the text, the video or the sound viewer, whatever the asset's kind; else the view of the asset's
// kind, and Basic's list of files for a kind without one.
export function viewFor(asset, file) {
  const media = file && mediaOf(file.mime);
  if (["image", "text", "video", "audio"].includes(media)) return VIEWS[media];
  return VIEWS[asset.kind] ?? BASIC;
}

// whether the asset's threads are placed on the version on screen (?on=): those of a kind with a view of its own, and a
// code review's, whose passage notes on a markdown file drawn rendered are (ui-spec.md section 31)
export const placesNotes = (asset) => Boolean(asset && (VIEWS[asset.kind] || asset.kind === "code"));
