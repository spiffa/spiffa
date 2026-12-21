import { useEffect, useState } from "react";
import { Chip, Skeleton } from "@heroui/react";
import { PENDING_POLL, api, blobUrl, forGood, mediaOf } from "../api.js";
import { useLocal } from "../Chrome.jsx";
import { playable } from "../media/files.js";
import { OutdatedChip } from "../Thread.jsx";
import ClipPreview from "./ClipPreview.jsx";
import { usePreview } from "./ImageCard.jsx";

// A sound note's card (conversation/cards.js; ui-spec.md section 34, Conversation for sound threads): over its comments
// the picture of its range, the server's audio-shot (the waveform and the spectrogram, the band outlined; GET
// /api/threads/{id}/preview), at most 320 px wide (a Screenshot's picture is its own attachment, shown once); the
// anchor in words as the server gives them; Outdated while the sound changed there in the version on screen, Moved while
// it sits elsewhere there; and for a range, ▶ Play (ClipPreview.jsx), which plays the range of the note's file there.

// the versions the cards read, by <slug>@<n>: one read shared by the cards that ask while it is kept; a read that
// failed is not kept, so the next ask reads again. Each answers {version} or {failed, again}: `again` unless the server
// refused it for good (api.js forGood: a version that is not there)
const versions = new Map();
const versionOf = (asset, n) => {
  const key = `${asset}@${n}`;
  if (!versions.has(key)) {
    const read = api("GET", `/api/assets/${asset}/-/versions/${n}`).then(
      (version) => ({ version }),
      (e) => {
        forget(asset, n, read);
        return { failed: true, again: !forGood(e) };
      },
    );
    versions.set(key, read);
  }
  return versions.get(key);
};
// the read `read` of a version no longer kept, so the next ask reads it again (one another card asked since stays)
const forget = (asset, n, read) => {
  const key = `${asset}@${n}`;
  if (versions.get(key) === read) versions.delete(key);
};

// watchNoteSound({asset, version, fileRole, anchor}, local, onUrl) → stop(): onUrl(url) with the address the note's
// file plays from on the listener `local` (media/files.js playable: its light copy remotely), or null when the
// file cannot be told or played: the sound of the thread's role named by its anchor, else that role's only sound. While
// its version could not be read, or its light copy is being made, the version is read again PENDING_POLL later, so Play
// shows once the copy is there.
export function watchNoteSound({ asset, version, fileRole, anchor }, local, onUrl) {
  const name = anchor.name;
  let live = true;
  let timer;
  const look = () => {
    const read = versionOf(asset, version);
    read.then(({ version: v, failed, again }) => {
      if (!live) return;
      const of = (v?.files ?? []).filter((f) => f.role === fileRole && mediaOf(f.mime) === "audio" && !f.missing && (!name || f.name === name));
      const play = of.length === 1 ? playable(of[0], "audio", local) : null;
      onUrl(play?.state === "ready" ? play.url : null);
      const making = play?.state === "pending" && local !== null;
      if (making) forget(asset, version, read);
      if ((failed && again) || making) timer = setTimeout(look, PENDING_POLL);
    });
  };
  look();
  return () => {
    live = false;
    clearTimeout(timer);
  };
}

// the address the note's file plays from on this listener (watchNoteSound); null while its version is read, or when
// the file cannot be told or played
function useNoteSound(thread) {
  const local = useLocal();
  const [url, setUrl] = useState(null);
  const { asset, version, fileRole } = thread;
  const name = thread.anchor.name;
  useEffect(() => watchNoteSound({ asset, version, fileRole, anchor: { name } }, local, setUrl), [asset, version, fileRole, name, local]);
  return url;
}

function SoundNote({ thread }) {
  const preview = usePreview(thread.id);
  const url = useNoteSound(thread);
  const { anchor, placement } = thread;
  const making = !preview || preview.state === "queued" || preview.state === "running";
  const ranged = anchor.end !== undefined && !anchor.screenshot;
  return (
    <div className="flex flex-col gap-2">
      {making && <Skeleton className="aspect-2/1 w-80 max-w-full rounded-2xl" />}
      {preview?.state === "done" && <img src={blobUrl(preview.hash)} alt="The note's sound" className="w-80 max-w-full rounded-2xl" />}
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <p className="min-w-0 text-sm text-muted wrap-anywhere">{thread.words}</p>
        {placement === "outdated" && <OutdatedChip />}
        {placement === "moved" && <Chip size="sm">Moved</Chip>}
        {ranged && url && <ClipPreview url={url} start={anchor.start} end={anchor.end} />}
      </div>
    </div>
  );
}

// audioCard(thread) → the card of a thread on a sound: its header, and its Screenshot's attachment, which the header
// shows and its comment then does not
export default function audioCard(thread) {
  if (typeof thread.anchor?.start !== "number") return null;
  const shot = thread.comments[0]?.attachments.find((f) => f.role === "screenshot");
  return {
    header: <SoundNote thread={thread} />,
    pictured: shot?.hash ?? null,
  };
}
