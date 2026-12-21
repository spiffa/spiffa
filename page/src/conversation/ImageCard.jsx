import { useContext, useEffect, useState } from "react";
import { Link, Skeleton } from "@heroui/react";
import { api, blobUrl, navigate, PENDING_POLL } from "../api.js";
import { Actions, OutdatedChip } from "../Thread.jsx";

// A picture note's card (conversation/cards.js; ui-spec.md section 29, Conversation for picture threads): over its
// comments the crop of the picture round its spot, which the server cuts from the picture the note was written on
// (GET /api/threads/{id}/preview: {state, hash, px}, px the crop's [x, y, w, h] in the picture's pixels), at most
// 320 px wide, with the pin or the rectangle drawn over it; the anchor in words as the server gives them; Outdated
// while the picture changed there in the version on screen; and Go to note, which opens Review on the note's picture,
// at its view and channel, with the note beside the viewer. A Screenshot's picture is its own attachment, shown once.

// a share of the crop's width or height, as CSS
const share = (v) => `${Math.round(v * 10000) / 100}%`;

// the server's picture of the thread (a picture's crop, a video's frame), read again while it is being made
export function usePreview(id) {
  const [preview, setPreview] = useState(null);
  useEffect(() => {
    let live = true;
    let timer;
    const read = () =>
      api("GET", `/api/threads/${id}/preview`).then(
        (p) => {
          if (!live) return;
          setPreview(p);
          if (p.state === "queued" || p.state === "running") timer = setTimeout(read, PENDING_POLL);
        },
        () => live && setPreview({ state: "none" }),
      );
    read();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [id]);
  return preview;
}

// the note's spot over its crop: a pin at its point, a rectangle's outline, placed by the share of the crop they are at
function Spot({ anchor, px }) {
  const [w, h] = anchor.size ?? [];
  if (!w || !px) return null;
  const across = (x) => (x * w - px[0]) / px[2];
  const down = (y) => (y * h - px[1]) / px[3];
  if (anchor.point) {
    const [x, y] = anchor.point;
    return (
      <span
        data-crop-pin
        aria-hidden
        className="absolute size-4 -translate-1/2 rounded-full border-2 border-accent-foreground bg-accent shadow-sm"
        style={{ left: share(across(x)), top: share(down(y)) }}
      />
    );
  }
  if (anchor.rect) {
    const [x, y, rw, rh] = anchor.rect;
    return (
      <span
        data-crop-rect
        aria-hidden
        className="absolute rounded-sm border-2 border-accent shadow-[0_0_0_1px_var(--accent-foreground)]"
        style={{ left: share(across(x)), top: share(down(y)), width: share((rw * w) / px[2]), height: share((rh * h) / px[3]) }}
      />
    );
  }
  return null;
}

function PictureNote({ thread }) {
  const actions = useContext(Actions);
  const preview = usePreview(thread.id);
  const { anchor } = thread;
  // Go to note: Review on the note's picture (?file=, views/index.js fileParam, which on an asset of another kind opens
  // the 2D viewer), then the viewer at the note's view
  const goTo = () => {
    const key = thread.fileRole && `${thread.fileRole}:${anchor.name}`;
    const q = new URLSearchParams(location.search);
    if (key && q.get("file") !== key) {
      q.set("file", key);
      q.delete("vr");
      navigate(`${location.pathname}?${q}${location.hash}`);
    }
    actions.goToView(thread);
  };
  const making = !preview || preview.state === "queued" || preview.state === "running";
  return (
    <div className="flex flex-col gap-2">
      {making && <Skeleton className="aspect-video w-80 max-w-full rounded-2xl" />}
      {preview?.state === "done" && (
        <div className="relative w-fit max-w-[min(100%,20rem)]">
          <img src={blobUrl(preview.hash)} alt={`The crop of ${anchor.name} round the note`} loading="lazy" className="block max-w-full rounded-2xl bg-surface-secondary" />
          {!anchor.screenshot && <Spot anchor={anchor} px={preview.px} />}
        </div>
      )}
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <p className="min-w-0 text-sm text-muted wrap-anywhere">{thread.words}</p>
        {thread.placement === "outdated" && <OutdatedChip />}
        <Link className="text-sm font-medium text-accent" onPress={goTo}>
          Go to note
        </Link>
      </div>
    </div>
  );
}

// imageCard(thread) → the card of a thread on a picture: its header, and its Screenshot's attachment, which the header
// shows and its comment then does not
export default function imageCard(thread) {
  const shot = thread.comments[0]?.attachments.find((f) => f.role === "screenshot");
  return { header: <PictureNote thread={thread} />, pictured: shot?.hash ?? null };
}
