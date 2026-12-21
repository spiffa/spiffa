import { useContext } from "react";
import { Chip, Link, Skeleton } from "@heroui/react";
import { api, blobUrl } from "../api.js";
import { MarkedPicture } from "../notes/NotesLayer.jsx";
import { Actions, OutdatedChip } from "../Thread.jsx";
import { noteFileKey } from "../viewer/content/video.js";
import { writeVideoAddress } from "../video/address.js";
import { askToPlay } from "../video/play-range.js";
import { usePreview } from "./ImageCard.jsx";

// A video note's card (conversation/cards.js; ui-spec.md section 33, Conversation for video threads): over its comments
// the frame's picture, the server's video-frame of the note's first frame (GET /api/threads/{id}/preview), at most
// 320 px wide, with the note's pin, rectangle and marks drawn over it (MarkedPicture; a Screenshot's picture is its own
// attachment, its marks burned in, shown once); the anchor in words as the server gives them; Outdated while the
// frames changed in the version on screen, Moved while they sit elsewhere there; and Play this range, which opens Review
// at the note's frames (where they moved to) with the loop on and plays them.

// a share of the frame's width or height, as CSS
const share = (v) => `${Math.round(v * 10000) / 100}%`;

// the note's pin or rectangle over its frame, placed by the share of the frame they are at
function Spot({ anchor }) {
  if (anchor.point) {
    const [x, y] = anchor.point;
    return (
      <span
        data-frame-pin
        aria-hidden
        className="absolute size-4 -translate-1/2 rounded-full border-2 border-accent-foreground bg-accent shadow-sm"
        style={{ left: share(x), top: share(y) }}
      />
    );
  }
  if (anchor.rect) {
    const [x, y, w, h] = anchor.rect;
    return (
      <span
        data-frame-rect
        aria-hidden
        className="absolute rounded-sm border-2 border-accent shadow-[0_0_0_1px_var(--accent-foreground)]"
        style={{ left: share(x), top: share(y), width: share(w), height: share(h) }}
      />
    );
  }
  return null;
}

function FrameNote({ thread }) {
  const actions = useContext(Actions);
  const preview = usePreview(thread.id);
  const { anchor, placement } = thread;
  const moved = placement === "moved";
  // the frames as they show on the version on screen
  const shown = (moved && thread.placedAnchor) || anchor;
  // the marks kept on the frame (0–1 of it) drawn as a picture's marks over the frame's picture
  const shapes = (thread.comments[0]?.data?.shapes ?? []).filter((s) => s.space === "frame").map(({ space, ...s }) => s);
  // Play this range: Review on the note's file, at its frames, looping, the note beside the viewer. An anchor names its
  // file only when its role holds several, so the only file of its role is read from the note's version (a version
  // that cannot be read leaves the file to the viewer)
  const playRange = async () => {
    const [first, last] = shown.frames;
    const version = thread.fileRole && !anchor.name ? await api("GET", `/api/assets/${thread.asset}/-/versions/${thread.version}`).catch(() => null) : null;
    const file = noteFileKey(thread, version);
    writeVideoAddress({ ...(file && { file }), f: first, in: first, out: last, loop: true });
    askToPlay([first, last]);
    actions.goToView(thread);
  };
  const making = !preview || preview.state === "queued" || preview.state === "running";
  return (
    <div className="flex flex-col gap-2">
      {making && <Skeleton className="aspect-video w-80 max-w-full rounded-2xl" />}
      {preview?.state === "done" && (
        <div className="relative w-fit max-w-[min(100%,20rem)]">
          <MarkedPicture src={blobUrl(preview.hash)} alt="The note's frame" shapes={anchor.screenshot ? [] : shapes} className="max-w-full" />
          {!anchor.screenshot && <Spot anchor={anchor} />}
        </div>
      )}
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <p className="min-w-0 text-sm text-muted wrap-anywhere">{thread.words}</p>
        {placement === "outdated" && <OutdatedChip />}
        {moved && <Chip size="sm">Moved</Chip>}
        <Link className="text-sm font-medium text-accent" onPress={playRange}>
          Play this range
        </Link>
      </div>
    </div>
  );
}

// videoCard(thread) → the card of a thread on a video: its header, and its Screenshot's attachment, which the header
// shows and its comment then does not
export default function videoCard(thread) {
  if (!Array.isArray(thread.anchor?.frames)) return null;
  const shot = thread.comments[0]?.attachments.find((f) => f.role === "screenshot");
  return { header: <FrameNote thread={thread} />, pictured: shot?.hash ?? null };
}
