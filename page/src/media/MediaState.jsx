import { buttonVariants, Link, Spinner } from "@heroui/react";
import { FileXmark, TriangleExclamation } from "@gravity-ui/icons";
import { navigate, sentence } from "../api.js";
import { StateCard } from "../ui.jsx";
import { sizeWords } from "../viewer/sizes.js";

// The video and sound viewers' shared states and the way back (ui-spec.md sections 33 and 34).

// the StateCard's spinner while the playable copy is made
const Making = ({ className }) => <Spinner size="sm" color="current" className={className} />;

function Download({ url, label }) {
  return (
    <Link href={url} download className={`${buttonVariants({ variant: "secondary", size: "sm" })} no-underline`}>
      {label}
    </Link>
  );
}

// What shows in a file's place while it cannot play (media/files.js playable's `state`): its playable copy being made
// (pending), the copy that failed and why (failed, `reason`), or a file with no video (none); each but the last with
// Download original, the original at `downloadUrl` of `originalSize` bytes, which is never loaded to be shown.
export default function MediaState({ state, reason, originalSize, downloadUrl }) {
  if (state === "none") return <StateCard icon={FileXmark} title="This file has no video" />;
  if (state === "failed") {
    return (
      <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't make a playable copy" description={reason && sentence(reason)}>
        <Download url={downloadUrl} label="Download original" />
      </StateCard>
    );
  }
  return (
    <StateCard icon={Making} title="Making a playable copy" description="It plays here by itself once it is made.">
      <Download url={downloadUrl} label={`Download original (${sizeWords(originalSize)})`} />
    </StateCard>
  );
}

// the way back from a video or a sound of another kind's asset to that kind's own Review, "← Back to the model", as
// the 2D viewer's (views/Image.jsx): the address without ?file=
export function BackLink({ kind }) {
  const back = () => {
    const q = new URLSearchParams(location.search);
    q.delete("file");
    navigate(`${location.pathname}${q.size ? `?${q}` : ""}${location.hash}`);
  };
  return (
    <Link className="self-start text-sm text-muted" onPress={back}>
      {`← Back to the ${kind}`}
    </Link>
  );
}
