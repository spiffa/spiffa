import { Link, Skeleton } from "@heroui/react";
import { navigate } from "../api.js";
import { GeneralComposer } from "../Conversation.jsx";
import ImageViewer from "../image/ImageViewer.jsx";
import { image } from "../viewer/content/image.js";
import Basic from "./Basic.jsx";

// The page's 2D chunk (ui-spec.md section 29): Asset.jsx loads this file only when an image's Review tab is shown, or
// any asset's picture opened with ?file=, so OpenSeadragon never weighs on the rest of the page.

// the way back from a picture of another kind's asset to that kind's own Review: "← Back to the model"
function BackLink({ kind }) {
  const back = () => {
    const q = new URLSearchParams(location.search);
    for (const key of image.urlKeys) q.delete(key);
    navigate(`${location.pathname}${q.size ? `?${q}` : ""}${location.hash}`);
  };
  return (
    <Link className="self-start text-sm text-muted" onPress={back}>
      {`← Back to the ${kind}`}
    </Link>
  );
}

// The Review tab of an image asset, and of a picture of any asset that ?file= names (views/index.js viewFor): the 2D
// viewer over the content column, then the general composer; on an asset of another kind, the way back to its own
// Review above it. A version of an image compared with it is the viewer's panel B (its address's p2); `comparing`
// names Asset.jsx's comparison and onAddress tells it the viewer wrote its panels. A version of another kind compared
// with it (`other`, {label, version} or {label, error}; `other` {waiting: true} while Asset.jsx reads which kind it
// is) shows beside it as Basic draws them. `threads`, `open` and `goTo` are the viewer's notes' (ImageViewer.jsx).
export default function ImageView({ asset, version, label, other, general, comparing, onAddress, threads, open, goTo }) {
  if (other?.waiting) {
    return (
      <div className="flex flex-col gap-10">
        <Skeleton className="h-96 rounded-3xl" />
        <GeneralComposer general={general} />
      </div>
    );
  }
  if (other) return <Basic version={version} label={label} other={other} general={general} />;
  return (
    <div className="flex flex-col gap-10">
      <div className="flex flex-col gap-3">
        {asset.kind !== "image" && <BackLink kind={asset.kind} />}
        <ImageViewer asset={asset} version={version} comparing={comparing} onAddress={onAddress} threads={threads} open={open} goTo={goTo} />
      </div>
      <GeneralComposer general={general} />
    </div>
  );
}
