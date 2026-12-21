import { useEffect, useState } from "react";
import { Skeleton } from "@heroui/react";
import { api } from "../api.js";
import { GeneralComposer } from "../Conversation.jsx";
import { isCandidate } from "../Verdict.jsx";
import { automate, captureMode } from "../viewer/automation.js";
import { model } from "../viewer/content/model.js";
import { scene } from "../viewer/scene/content.js";
import { drawListOf } from "../viewer/scene/drawlist.js";
import Viewer from "../viewer/Viewer.jsx";
import Basic, { FileCard, FileList } from "./Basic.jsx";

// The page's 3D chunk: Asset.jsx loads this file only when a model's Review tab is shown, and App.jsx for capture mode
// (of a model or a scene), so three never weighs on the rest of the page. Each viewer here draws models
// (viewer/content/model.js), but capture mode's of a scene (viewer/scene/content.js).

// the version's model, or a candidate (a round's has no model), or its lineup file (ui-spec.md section 28: its members
// in the viewer), none once it was purged: FileList says so
const modelOf = (version) => version.files.find((f) => !f.purged && (f.role === "model" || f.role === "lineup" || isCandidate(f.role)));

// a side of a comparison with a version of another kind (a linked image, say), in Basic's layout: the version's model
// in a viewer of its own, apart from the address, or its files as Basic shows them when it has none
function Side({ version }) {
  const file = modelOf(version);
  if (!file) return <FileList version={version} />;
  return (
    <FileCard file={file}>
      <Viewer content={model} version={version} chrome={false} address={false} />
    </FileCard>
  );
}

// The Review tab of a model asset (ui-spec.md section 18): the 3D viewer over the content column, then the general
// composer. A version of a model compared with it (Compare, section 9) is the viewer's panel B (its address's p2);
// `comparing` names Asset.jsx's comparison and onAddress tells it the viewer wrote its panels. A version of another kind
// compared with it is `other` ({label, version} or {label, error}, `label` naming the version on screen), both side by
// side as Basic draws them; `other` {waiting: true} while Asset.jsx reads which kind it is. `derived` counts the live
// refreshes that followed news of the asset's derived files (Asset.jsx), for the viewer's stats. `threads` are the
// asset's (Asset.jsx threadOf, placed on the version on screen), `open` the open composers' keys and `goTo` a note whose
// view Go to view asked for, for the viewer's pins.
export default function Model({ asset, version, label, other, general, derived, comparing, onAddress, threads, open, goTo }) {
  if (other?.waiting) {
    return (
      <div className="flex flex-col gap-10">
        <Skeleton className="h-96 rounded-3xl" />
        <GeneralComposer general={general} />
      </div>
    );
  }
  if (other) return <Basic version={version} label={label} other={other} general={general} show={Side} />;
  return (
    <div className="flex flex-col gap-10">
      {modelOf(version) ? (
        <Viewer
          content={model}
          version={version}
          slug={asset.slug}
          asset={asset}
          derived={derived}
          comparing={comparing}
          onAddress={onAddress}
          threads={threads}
          open={open}
          goTo={goTo}
        />
      ) : (
        <FileList version={version} />
      )}
      <GeneralComposer general={general} />
    </div>
  );
}

// Capture mode (`?capture=1&size=WxH` on a version's address; App.jsx): version n of slug in the viewer alone, at that
// size, with the view the address names, in the look the page would draw it in, and no chrome: a model, or a scene's
// draw list (viewer/scene/content.js). A version that cannot be drawn fails spiffaViewer.ready().
export function Capture({ slug, n }) {
  const [shown, setShown] = useState(null);
  const [failed, setFailed] = useState(null);
  useEffect(() => {
    Promise.all([api("GET", `/api/assets/${slug}`), api("GET", `/api/assets/${slug}/-/versions/${n}`)]).then(([asset, version]) => {
      if (asset.kind === "scene") {
        if (drawListOf(version, null)) setShown({ asset, version, content: scene });
        else setFailed(new Error(`v${n} of ${slug} has no scene file.`));
      } else if (modelOf(version)) setShown({ asset, version, content: model });
      else setFailed(new Error(`v${n} of ${slug} has no model.`));
    }, setFailed);
  }, [slug, n]);
  useEffect(() => {
    if (!failed) return undefined;
    const fail = () => Promise.reject(failed);
    return automate({ ready: fail, capture: fail });
  }, [failed]);
  if (failed) return <p className="p-4 text-sm text-muted">{failed.message}</p>;
  return shown && <Viewer content={shown.content} version={shown.version} slug={slug} asset={shown.asset} chrome={false} size={captureMode(location.search)} />;
}
