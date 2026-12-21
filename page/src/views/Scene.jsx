import { Skeleton } from "@heroui/react";
import { FileXmark } from "@gravity-ui/icons";
import { GeneralComposer } from "../Conversation.jsx";
import { StateCard } from "../ui.jsx";
import { scene } from "../viewer/scene/content.js";
import { drawListOf } from "../viewer/scene/drawlist.js";
import Viewer from "../viewer/Viewer.jsx";
import Basic, { FileCard, FileList } from "./Basic.jsx";

// The page's scene chunk: Asset.jsx loads this file only when a scene's Review tab is shown, so three never weighs on
// the rest of the page. Each viewer here draws a scene's draw list (viewer/scene/content.js), in Spiffa's own Three.js.

// the version's first draw list with bytes, else its first (drawlist.js drawListOf), none once it was purged or when it
// has none
const drawn = (version) => drawListOf(version, null);

// a side of a comparison with a version of another kind, in Basic's layout: the version's draw list in a viewer of its
// own, apart from the address, or its files as Basic shows them when it has none
function Side({ version }) {
  const file = drawn(version);
  if (!file) return <FileList version={version} />;
  return (
    <FileCard file={file}>
      <Viewer content={scene} version={version} chrome={false} address={false} />
    </FileCard>
  );
}

// The Review tab of a scene asset (ui-spec.md section 19): the scene viewer over the content column, then the general
// composer; "No scene file in this version" for a version with no draw list. A version of this scene compared with it
// is the viewer's panel B (its address's p2); `comparing` names Asset.jsx's comparison and onAddress tells it the viewer
// wrote its panels. A version of another kind compared with it is `other` ({label, version} or {label, error}),
// beside it as Basic draws them; `other` {waiting: true} while Asset.jsx reads which kind it is. `threads` are the
// asset's (Asset.jsx threadOf, placed on the version on screen), `open` the open composers' keys and `goTo` a note
// whose view Go to view asked for, for the viewer's notes (ui-spec.md section 20).
export default function Scene({ asset, version, label, other, general, comparing, onAddress, threads, open, goTo }) {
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
      {drawn(version) ? (
        <Viewer
          content={scene}
          version={version}
          slug={asset.slug}
          asset={asset}
          comparing={comparing}
          onAddress={onAddress}
          threads={threads}
          open={open}
          goTo={goTo}
        />
      ) : (
        <StateCard icon={FileXmark} title="No scene file in this version" />
      )}
      <GeneralComposer general={general} />
    </div>
  );
}
