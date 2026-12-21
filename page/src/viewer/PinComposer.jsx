import { useContext, useEffect, useId, useRef, useState, useSyncExternalStore } from "react";
import { Button, Skeleton, TextArea, ToggleButton, ToggleButtonGroup, Tooltip, Typography } from "@heroui/react";
import { ArrowUpRight, Circle, Font, MapPin, Pencil, Square } from "@gravity-ui/icons";
import { api } from "../api.js";
import { MarkedPicture, TOOLS } from "../notes/NotesLayer.jsx";
import { sendFailed, sendOnce, unansweredWords } from "../notes/send.js";
import { Actions, ComposerHint } from "../Thread.jsx";
import { pending } from "../ui.jsx";
import { marksBody, noteTitle } from "./media.js";

// The composer of a pin's note (ui-spec.md section 18, "New pin"), beside the viewer: its title, the picture taken as
// the pin was placed, with its marks over it, the tools that draw marks over the live canvas, the note's text, Cancel
// and Send. Everything is the pin's server draft (notes/keys.js noteDraftKey): its anchor, its text, its marks
// (data.shapes) and its picture (a draft attachment, role preview), so a reload opens it again as it was.

const ICONS = { pin: MapPin, arrow: ArrowUpRight, rect: Square, ellipse: Circle, text: Font, freehand: Pencil };
// what the composer says while its note may be on the server and cannot change
const UNANSWERED = unansweredWords("cancel it");

// The mark tools, `tools` ([[id, name]], the notes layer's TOOLS unless given), one on at a time (`tool`; null: none),
// each an icon with its name in a Tooltip; onTool(tool)
export function MarkTools({ tools = TOOLS, tool, onTool, isDisabled = false }) {
  return (
    <ToggleButtonGroup
      aria-label="Marks"
      size="sm"
      selectionMode="single"
      selectedKeys={tool ? [tool] : []}
      isDisabled={isDisabled}
      onSelectionChange={(keys) => onTool([...keys][0] ?? null)}
    >
      {tools.map(([id, name], i) => {
        const Icon = ICONS[id];
        return (
          <Tooltip key={id} delay={300}>
            <ToggleButton id={id} isIconOnly aria-label={name}>
              {i > 0 && <ToggleButtonGroup.Separator />}
              <Icon aria-hidden />
            </ToggleButton>
            <Tooltip.Content>{name}</Tooltip.Content>
          </Tooltip>
        );
      })}
    </ToggleButtonGroup>
  );
}

// the send of each composer drawn now, by its draft key, for a Try again that comes after it was drawn again
const drawn = new Map();

// Sends the pin draft under `key` as a thread on the version its key names, once (send.js sendOnce): its text, else
// "Marks on head_L" for marks alone (`describe`, the content's: viewer/content.js); its marks as the root comment's
// data; its picture. Answers the thread.
async function sendPin(key, actions, describe) {
  const { anchor, body, data, attachments = [] } = api.drafts.peek(key);
  const shapes = data?.shapes ?? [];
  return sendOnce(key, actions, { anchor, body: body.trim() ? body : marksBody(describe(anchor)), files: attachments, data: shapes.length ? { shapes } : undefined });
}

// A Send that failed shows a toast whose Try again sends the draft again, through its composer when one is drawn
function failed(key, actions, describe, e) {
  sendFailed("note", e, () => {
    const composer = drawn.get(key);
    if (composer) composer();
    else if (api.drafts.peek(key)) sendPin(key, actions, describe).catch((again) => failed(key, actions, describe, again));
  });
}

// The composer of the pin draft under `draftKey`, its title "New note " and its spot in words (describe(anchor), the
// content's: viewer/content.js), and `extra` under it (the content's Compose: a scene's readout, span side or Adjust's
// fields): `preview` is the picture's local address, once it is taken, and `uploading` whether
// it is still on its way to the server; `atView` whether the camera is at the note's view, where marks show and can be
// drawn; `tool` the mark tool on (onTool(tool)); onGoTo() goes to the note's view; onSent(thread) after Send. Only
// the composer a pin just opened (`fresh`) takes the focus; one a reload opens again stays still. While a Send is on
// its way, or got no answer (sendPin), the text and the marks do not change.
export default function PinComposer({ draftKey, describe, extra = null, fresh = false, preview, uploading, atView, tool, onTool, onGoTo, onSent }) {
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
  const { anchor, body, data, attachments = [] } = draft;
  const shapes = data?.shapes ?? [];
  const picture = attachments.find((f) => f.role === "preview");
  // the local picture while there is one (the same picture, at hand), else the stored one
  const src = preview ?? picture?.url;
  const canSend = Boolean(body.trim() || shapes.length) && !uploading;
  // a Send got no answer: the note may be on the server as it is
  const unanswered = Boolean(data?.unanswered) && !sending;
  const fixed = sending || unanswered;

  // the text does not change while the note is on its way, so the draft that goes is the one sent
  const send = async () => {
    if (!canSend || sending) return;
    setSending(true);
    onTool(null);
    try {
      onSent(await sendPin(draftKey, actions, describe));
    } catch (e) {
      failed(draftKey, actions, describe, e);
    }
    setSending(false);
  };
  sendRef.current = send;
  const cancel = () => {
    onTool(null);
    api.drafts.remove(draftKey);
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
    <section aria-labelledby={title} className="flex flex-col gap-3">
      <Typography.Heading level={3} id={title} className="text-base">
        {noteTitle(describe(anchor))}
      </Typography.Heading>
      {extra}
      {src ? (
        <MarkedPicture src={src} alt="The view as the pin was placed" shapes={shapes} size={anchor.view?.size} camera={anchor.camera} className="max-w-[min(100%,15rem)]" />
      ) : (
        uploading && <Skeleton className="aspect-video w-60 max-w-full rounded-2xl" />
      )}
      <div className="flex flex-wrap items-center gap-2">
        <MarkTools tool={tool} onTool={onTool} isDisabled={!atView || fixed} />
        {!atView && (
          <p className="flex flex-wrap items-center gap-2 text-sm text-muted">
            Marks show at the note's view
            <Button size="sm" variant="tertiary" onPress={onGoTo}>
              Go to this note's view
            </Button>
          </p>
        )}
      </div>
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
        {/* the buttons keep together at the right when the hint takes the row */}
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
