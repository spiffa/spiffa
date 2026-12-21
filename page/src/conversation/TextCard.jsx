import { Chip } from "@heroui/react";
import { OutdatedChip } from "../Thread.jsx";

// A passage note's card (conversation/cards.js; ui-spec.md section 30, Conversation for text threads): over its
// comments the passage as a muted blockquote (where the server placed it on the version on screen, else as written),
// then its words; a moved note adds "Moved" and "Was: “…”", the passage as it was written; an outdated one "Outdated",
// its passage the one it was written on.

// A passage as a muted blockquote, its first 3 lines and then "…"
export function Quote({ text }) {
  return <blockquote className="line-clamp-3 border-s-2 border-border ps-3 text-sm whitespace-pre-wrap text-muted wrap-anywhere">{text}</blockquote>;
}

function PassageNote({ thread }) {
  const { anchor, placedAnchor, placement } = thread;
  const moved = placement === "moved";
  const outdated = placement === "outdated";
  const quote = (!outdated && placedAnchor?.quote) || anchor.quote;
  return (
    <div className="flex flex-col gap-2">
      <Quote text={quote} />
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <p className="min-w-0 text-sm text-muted wrap-anywhere">{thread.words}</p>
        {outdated && <OutdatedChip />}
        {moved && <Chip size="sm">Moved</Chip>}
      </div>
      {moved && <p className="line-clamp-3 text-sm text-muted wrap-anywhere">{`Was: “${anchor.quote}”`}</p>}
    </div>
  );
}

export default function textCard(thread) {
  if (typeof thread.anchor?.quote !== "string") return null;
  return { header: <PassageNote thread={thread} />, pictured: null };
}
