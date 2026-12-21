import { useContext, useEffect, useId, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { Button, Link, TextArea, Typography } from "@heroui/react";
import { api } from "../api.js";
import { Quote } from "../conversation/TextCard.jsx";
import { sendFailed, sendOnce, unansweredWords } from "../notes/send.js";
import { Actions, ComposerHint } from "../Thread.jsx";
import { pending } from "../ui.jsx";
import { pinTone } from "../viewer/Pins.jsx";
import { sourceToRange } from "./sourcemap.js";

// The notes on the passages of the text drawn on the page (ui-spec.md section 30, "Passages"): a numbered 20 px marker
// in the column's right margin, level with each passage's first line, in a pin's colours (section 18), a moved note's
// with the dashed ring; a click opens the note. Under the text, the line that links the notes that no longer match the
// version on screen to Conversation. Beside the text, the composer of a new passage note.

// the height of a marker, and the least gap between two
const MARKER = 20;
const GAP = 2;

// Where each note's marker goes in `box` (a ref; the markers' positioned parent), whose text root (a ref) holds the
// stamped source: the top of its passage's first line (placedAnchor, else anchor), moved down past the marker above
// it when two passages start on one line; a note whose passage is not drawn has none.
function useTops(root, box, notes, drawn) {
  const [tops, setTops] = useState(() => new Map());
  useLayoutEffect(() => {
    const measure = () => {
      const frame = box.current?.getBoundingClientRect();
      const next = new Map();
      if (!frame || !root.current) return setTops(next);
      const placed = [];
      for (const note of notes) {
        const { start, end } = note.placedAnchor ?? note.anchor;
        const line = sourceToRange(root.current, start, end)?.getClientRects()[0];
        if (line) placed.push({ id: note.id, top: line.top - frame.top + (line.height - MARKER) / 2 });
      }
      placed.sort((a, b) => a.top - b.top);
      let below = -Infinity;
      for (const { id, top } of placed) {
        const at = Math.max(top, below);
        next.set(id, at);
        below = at + MARKER + GAP;
      }
      setTops(next);
    };
    measure();
    const watch = new ResizeObserver(measure);
    if (box.current) watch.observe(box.current);
    return () => watch.disconnect();
  }, [root, box, notes, drawn]);
  return tops;
}

// The markers of `notes` (threads on the text, as Thread.jsx's threadOf makes them), numbered by `numbers` (id → n),
// in `box` over the text root (refs), measured again when the text is drawn anew (`drawn` changes); `selected` is the
// id of the note beside the text, onSelect(id) opens one.
export default function Passages({ root, box, notes, numbers, drawn, selected, onSelect }) {
  const tops = useTops(root, box, notes, drawn);
  return notes.map((note) => {
    const top = tops.get(note.id);
    if (top === undefined) return null;
    const n = numbers.get(note.id);
    const moved = note.placement === "moved";
    const words = [`Note ${n}`, note.resolved && "resolved", moved && "moved"].filter(Boolean).join(", ");
    return (
      <button
        key={note.id}
        type="button"
        data-passage-marker={n}
        aria-label={words}
        aria-current={note.id === selected || undefined}
        className={`absolute end-0 grid size-5 cursor-pointer place-items-center rounded-full text-xs font-medium tabular-nums shadow-sm outline-none focus-visible:status-focused ${pinTone(note)} ${note.id === selected ? "status-focused" : ""}`}
        style={{ top }}
        onClick={() => onSelect(note.id)}
      >
        {n}
        {/* section 18's moved ring: 2 px, dashed, 3 px outside the circle */}
        {moved && <span data-moved-ring aria-hidden className="pointer-events-none absolute -inset-[5px] rounded-full border-2 border-dashed border-accent" />}
      </button>
    );
  });
}

// "2 notes no longer match this version", a muted line under the text that opens Conversation at the first of the
// outdated `notes`; nothing without one.
export function NoLongerMatch({ notes }) {
  if (!notes.length) return null;
  const words = notes.length === 1 ? "1 note no longer matches this version" : `${notes.length} notes no longer match this version`;
  return (
    <Link href={`#t-${notes[0].id.slice(0, 8)}`} className="w-fit text-sm text-muted">
      {words}
    </Link>
  );
}

// what the composer says while its note may be on the server and cannot change
const UNANSWERED = unansweredWords("cancel it");

// the send of each composer drawn now, by its draft key, for a Try again that comes after it was drawn again
const drawn = new Map();

// Sends the passage note draft under `key` as a thread on the version its key names, once (notes/send.js sendOnce), on
// the text file of that role: the anchor names the file by its name only, as the server takes it.
function sendPassage(key, actions, role) {
  const { anchor, body } = api.drafts.peek(key);
  const onFile = { ...actions, newThread: (a, text, clientId, files, on) => actions.newThread(a, text, clientId, files, { ...on, fileRole: role }) };
  return sendOnce(key, onFile, { anchor, body });
}

// A Send that failed shows a toast whose Try again sends the draft again, through its composer when one is drawn
function failed(key, actions, role, e) {
  sendFailed("note", e, () => {
    const composer = drawn.get(key);
    if (composer) composer();
    else if (api.drafts.peek(key)) sendPassage(key, actions, role).catch((again) => failed(key, actions, role, again));
  });
}

// The composer of the passage note draft under `draftKey` (notes/keys.js, kind text), on a text file of that `role`
// (ui-spec.md section 30, "Passages"): "New note", the passage as a muted blockquote, the note's text, Cancel and Send.
// Text has no Screenshot and no marks: the passage is the note's spot. Everything is the server draft, so a reload
// opens it again as it was. Only the composer a Comment just opened (`fresh`) takes the focus. onSent(thread) after
// Send, onCancel() after Cancel. While a Send is on its way, or got no answer, the text does not change.
export function PassageComposer({ draftKey, role, fresh = false, onSent, onCancel }) {
  const actions = useContext(Actions);
  const title = useId();
  const draft = useSyncExternalStore(api.drafts.subscribe, () => api.drafts.peek(draftKey));
  const [sending, setSending] = useState(false);
  const input = useRef(null);
  const sendRef = useRef(null);

  useEffect(() => {
    if (fresh) input.current?.focus({ preventScroll: true });
    // only as it opens
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draftKey]);
  useEffect(() => {
    const send = () => sendRef.current();
    drawn.set(draftKey, send);
    return () => drawn.get(draftKey) === send && drawn.delete(draftKey);
  }, [draftKey]);

  if (!draft) return null;
  const { anchor, body, data } = draft;
  const canSend = Boolean(body.trim());
  // a Send got no answer: the note may be on the server as it is
  const unanswered = Boolean(data?.unanswered) && !sending;
  const fixed = sending || unanswered;

  const send = async () => {
    if (!canSend || sending) return;
    setSending(true);
    try {
      onSent(await sendPassage(draftKey, actions, role));
    } catch (e) {
      failed(draftKey, actions, role, e);
    }
    setSending(false);
  };
  sendRef.current = send;
  const cancel = () => {
    api.drafts.remove(draftKey);
    onCancel();
  };
  const onKeyDown = (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
      e.preventDefault();
      send();
    } else if (e.key === "Escape") {
      e.stopPropagation();
      cancel();
    }
  };

  return (
    <section aria-labelledby={title} className="flex flex-col gap-3" data-viewer-keys="off">
      <Typography.Heading level={3} id={title} className="text-base">
        New note
      </Typography.Heading>
      <Quote text={anchor.quote} />
      <TextArea
        ref={input}
        aria-label="Note"
        placeholder="Leave a note"
        rows={3}
        fullWidth
        variant="secondary"
        value={body}
        readOnly={fixed}
        onChange={(e) => api.drafts.put(draftKey, { ...api.drafts.peek(draftKey), body: e.target.value })}
        onKeyDown={onKeyDown}
      />
      {unanswered && <p className="text-sm text-muted">{UNANSWERED}</p>}
      <div className="flex flex-wrap items-center gap-2">
        <ComposerHint draftKey={draftKey} verb="Send" cancels />
        <div className="ms-auto flex gap-2">
          <Button size="sm" variant="tertiary" onPress={cancel} isDisabled={sending}>
            Cancel
          </Button>
          <Button size="sm" isPending={sending} isDisabled={!canSend} onPress={send}>
            {pending("Send")}
          </Button>
        </div>
      </div>
    </section>
  );
}
