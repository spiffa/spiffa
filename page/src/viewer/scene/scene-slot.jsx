import { Skeleton, Spinner } from "@heroui/react";
import { FileXmark } from "@gravity-ui/icons";
import { sentence } from "../../api.js";
import { MissingFile, StateCard } from "../../ui.jsx";
import { drawListOf } from "./drawlist.js";

// A scene panel's slot (content.js useSlot; Panels.jsx PanelSlot draws it): the draw list its source shows of its
// version (drawlist.js drawListOf: its role's, else the version's first with bytes), always in Spiffa's own Three.js, and
// the states of ui-spec.md section 19 in the canvas's place: a version with no draw list, a draw list Spiffa has no bytes
// of (section 21), and while it loads a canvas-sized Skeleton with a Spinner.
export function useSceneSlot({ source, base, read, wanted, onScreen }) {
  // a version of another panel that could not be read
  const unread = (!onScreen && read?.of === wanted && read.error) || null;
  const file = base && drawListOf(base, source.role);
  const none = Boolean(base) && !file;
  const gone = Boolean(file?.missing);
  const role = file?.role ?? source.role;
  return {
    key: file ? `${file.hash}:${file.role}` : base ? "none" : "reading",
    role,
    // Spiffa's own Three.js
    look: null,
    wait: !base,
    refusal: unread || (none && new Error(`${source.asset} v${source.version} has no scene file`)) || (gone && new Error(`This scene file was ${file.missing}.`)) || null,
    missing: unread,
    phase: unread || none || gone ? "failed" : null,
    options: { file, version: base },
    canvas: `${role}: ${file?.name ?? "no scene file"}`,
    card: none ? <StateCard icon={FileXmark} title="No scene file in this version" /> : gone ? <MissingFile what="scene file" reason={file.missing} /> : null,
    loadingView: (
      <div className="absolute inset-0 z-10 grid place-items-center">
        <Skeleton className="absolute inset-0 rounded-3xl" />
        <Spinner aria-label="Loading scene" />
      </div>
    ),
    failure: (e) => ({ title: "Couldn't load this scene", description: `Spiffa couldn't read ${file?.name ?? `${source.asset} v${source.version}`}: ${sentence(e.message)}` }),
    loading: "Loading scene",
  };
}
