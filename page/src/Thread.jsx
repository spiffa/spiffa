import { createContext, memo, useContext, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { AlertDialog, Avatar, Button, Card, Chip, Disclosure, Dropdown, Kbd, Label, Separator, Surface, TextArea, toast } from "@heroui/react";
import { ArrowRotateLeft, CircleCheck, CircleCheckFill, Clock, Comment as CommentIcon, Ellipsis, FaceRobot, Flag, Pencil, Person, TrashBin } from "@gravity-ui/icons";
import { api, isMac, mediaOf, relativeTime, sendable } from "./api.js";
import { AttachButton, AttachedFiles, Attachments, ReferenceMenu, useUploads, WAIT_FOR_UPLOADS, WaitTooltip } from "./Attachments.jsx";
import { MarkedPicture } from "./notes/NotesLayer.jsx";
import { cardFor } from "./conversation/cards.js";
import { pending, refocus } from "./ui.jsx";
import { newId } from "./ids.js";

// Stable callbacks from the asset page: open/close composers, write comments, ask to delete, jump to a line,
// and `at`, the asset and the version on screen, which a draft names.
export const Actions = createContext(null);

export const firstLine = (text) => text.split("\n")[0];

// A thread as the page draws it: its comments, and a code review's spot (item, file, side, line, code) or another
// medium's spot in words: a model's, a scene's, a picture's and a passage's are the server's words for it
// (api.Thread.Words: "surface: head_L at (…) Blender, camera front-3/4 left", "scene:7 at (…), 54.2 m along the path, …",
// "concept_front.png at 1203,880", "plan.md lines 120–122, §6.4 "…""), another's the file's role and the anchor's kind.
const WORDED = ["model", "scene", "image", "text"];
export function threadOf(t) {
  const a = t.anchor;
  const code = a?.kind === "code";
  let spot = null;
  if (WORDED.includes(a?.kind)) spot = t.words;
  else if (a && !code) spot = [t.fileRole, a.kind].filter(Boolean).join(" · ");
  else if (!a && t.fileRole) spot = t.fileRole;
  return {
    ...t,
    resolved: t.status === "resolved",
    item: code ? (a.item ?? 0) : 0,
    file: code ? (a.file ?? a.path ?? null) : null,
    side: code ? (a.side ?? null) : null,
    line: code ? (a.line ?? null) : null,
    code: code ? (a.code ?? null) : null,
    spot,
  };
}

// Each composer's last send that got no answer, by its draft key: the clientId and the text and files it went with. It
// lives outside the composer, so one drawn again (another version, another tab) sends that comment again, not a second
// one.
const unanswered = new Map();
// The composers drawn now for each draft key, the newest last: a send that ends after its composer went (another
// version or tab) answers to the one drawn again with the same key. There are two for a moment as another tab opens:
// the one in the tab left goes after the new one is drawn, and is drawn after it too when its view was still on its
// way.
const drawn = new Map();
const drawnNow = (key) => drawn.get(key)?.at(-1);
// The composer that had the focus as it left the page, with its caret, for the one of the same key drawn again in
// the same commit (a thread a live resolve collapses draws its open composer anew inside the Disclosure).
let handoff = null;

// a draft with no files
const NONE = [];
// a file the owner attached with Attach, as against a picture the spot keeps in the draft (a pin's preview)
const isAttached = (f) => f.role === "attachment";

// Sends `text` with `files`, the draft under `key`, with the clientId of its send that got no answer while the text
// and the files are the same, else a new one (U13). After the answer the draft goes, and with it the text in every
// composer that shows it, or the composer closes (`close`), only while it is still what was sent: text typed or a file
// removed while it was on its way stays, as the draft (U11). The composer has no file uploading then: its Send waits
// for its uploads, and its Attach for the answer. A failure shows the toast whose Try again sends through the composer
// drawn then, or, when none is, the draft as stored.
async function send({ key, text, files, verb, onSave, close }) {
  const what = sendable(text, files);
  let sending = unanswered.get(key);
  if (sending?.what !== what) {
    sending = { clientId: newId(), what, text, files };
    unanswered.set(key, sending);
  }
  try {
    await onSave(text, sending.clientId, files, await api.drafts.onServer(key));
  } catch (e) {
    const id = toast.danger(`Couldn't ${verb.toLowerCase()}`, {
      description: `${e.message} Your text is kept.`,
      timeout: 10000,
      actionProps: {
        children: "Try again",
        size: "sm",
        variant: "secondary",
        onPress: () => {
          toast.close(id);
          const composer = drawnNow(key);
          if (composer) composer.save();
          else {
            const draft = api.drafts.peek(key);
            const stored = draft ? { text: draft.body, files: draft.attachments ?? NONE } : unanswered.get(key);
            if (stored?.text.trim()) send({ key, text: stored.text, files: stored.files, verb, onSave, close });
          }
        },
      },
    });
    drawnNow(key)?.failed(id);
    return;
  }
  if (unanswered.get(key) === sending) unanswered.delete(key);
  if (!api.drafts.sent(key, text, files)) return;
  if (close) close();
  else drawnNow(key)?.focus();
}

// An author's avatar by its kind: the owner, an agent such as Claude Code or Codex, or "spiffa", Spiffa itself (a code
// version it recorded), the letter S. Yours and Spiffa's are HeroUI's solid default; on an inset block, whose grey
// matches it, they take the surface colour, as fields do.
export function AuthorAvatar({ kind, inset = false, className }) {
  const agent = kind === "agent";
  let face = <Person className="size-4" />;
  if (agent) face = <FaceRobot className="size-4" />;
  else if (kind === "spiffa") face = <span className="text-xs font-medium">S</span>;
  return (
    <Avatar size="sm" variant={agent ? "soft" : undefined} color={agent ? "accent" : "default"} className={className} aria-hidden>
      <Avatar.Fallback className={inset && !agent ? "bg-surface" : undefined}>{face}</Avatar.Fallback>
    </Avatar>
  );
}

// A composer with `onCancel` is opened on demand and closes after saving; without it, it stays on the page.
// What is typed, and the files attached (Attach, unless `attaches` is false), is a server draft under `draftKey`, on
// the spot `where` names ({asset, version, anchor}). The composer has no text of its own: it shows the draft memory
// holds, which a read that answers after it opened may bring, or `initial` while there is none. It shows, and takes
// off, only the files the owner attached (role attachment); the draft's other files, such as a pin's preview, stay in
// it and go with the send.
// `onSave(text, clientId, files, draft)` sends it, with every file of the draft, and the draft as the server has it
// (api.drafts.onServer), which goes in the write that makes the comment; the clientId is made at the first send and
// sent again with the same text and files, by Try again or by the composer drawn again, so a request whose answer
// was lost makes one comment, not two. `returnFocus` finds the control that takes focus back when the composer
// closes. `variant`: "secondary" (grey, no shadow) inside a card, "primary" on the canvas and in a nested block.
// `allowsEmpty` sends an empty text too, as Make a decision's optional line.
export function Composer({
  draftKey,
  where,
  verb,
  label,
  placeholder,
  initial = "",
  variant = "primary",
  attaches = true,
  allowsEmpty = false,
  onSave,
  onCancel,
  returnFocus,
}) {
  const actions = useContext(Actions);
  const draft = useSyncExternalStore(api.drafts.subscribe, () => api.drafts.peek(draftKey));
  const text = draft?.body ?? initial;
  const files = draft?.attachments ?? NONE;
  // the files the owner attached, which the composer shows; the others (a pin's preview) are the spot's
  const attached = files.filter(isAttached);
  const [saving, setSaving] = useState(false);
  // the text and the spot as they are now, for an upload that ends later
  const textRef = useRef(text);
  textRef.current = text;
  const whereRef = useRef(where);
  whereRef.current = where;
  // the Try again toast of the last failed send, which goes with the composer
  const failure = useRef(null);
  const input = useRef(null);
  const root = useRef(null);
  const returnFocusRef = useRef(returnFocus);
  returnFocusRef.current = returnFocus;
  const saveRef = useRef(null);
  // Changes the draft: memory's (its files and data; this text when memory has none) on the spot `where` names
  const write = (change) => {
    const draft = { body: textRef.current, ...api.drafts.peek(draftKey), ...whereRef.current };
    api.drafts.put(draftKey, { ...draft, ...change(draft) });
  };
  // a file stored on the server joins the draft once; also when it is stored after its composer was drawn again
  const { uploads, attach, retry, stop, stopAll, busy } = useUploads((file) =>
    write(({ attachments = NONE }) => ({ attachments: attachments.some((f) => f.hash === file.hash) ? attachments : [...attachments, file] })),
  );
  const closes = Boolean(onCancel);
  // an empty composer that stays on the page has nothing to cancel
  const cancels = closes || Boolean(text) || attached.length > 0 || uploads.length > 0;

  // Only the composer the user just opened takes focus, with the caret after its text; one drawn again keeps still.
  // A composer opened from a menu mounts while the menu's popover still makes the page inert,
  // so focus is retried for a moment until the popover has gone.
  useEffect(() => {
    if (!closes || !actions.takeFocus(draftKey)) return undefined;
    const focus = () => {
      const el = input.current;
      if (!el) return;
      el.focus();
      el.setSelectionRange(el.value.length, el.value.length);
    };
    const until = performance.now() + 500;
    const retry = () => {
      if (!document.activeElement || document.activeElement === document.body) focus();
      if (performance.now() < until) frame = requestAnimationFrame(retry);
    };
    focus();
    let frame = requestAnimationFrame(retry);
    return () => cancelAnimationFrame(frame);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [closes]);

  // The composer drawn for its key. One that leaves while it holds the focus hands it, with its caret, to the one of
  // the same key drawn in the same commit; else, a frame later, focus goes back to `returnFocus`.
  useLayoutEffect(() => {
    const el = root.current;
    const me = {
      save: () => saveRef.current(),
      failed: (id) => (failure.current = id),
      focus: () => input.current?.focus(),
    };
    drawn.set(draftKey, [...(drawn.get(draftKey) ?? []), me]);
    if (handoff?.key === draftKey) {
      const { start, end } = handoff;
      handoff = null;
      input.current.focus();
      input.current.setSelectionRange(start, end);
    }
    return () => {
      const others = drawn.get(draftKey).filter((composer) => composer !== me);
      if (others.length) drawn.set(draftKey, others);
      else drawn.delete(draftKey);
      if (!el.contains(document.activeElement)) return;
      const mine = { key: draftKey, start: input.current?.selectionStart ?? 0, end: input.current?.selectionEnd ?? 0 };
      handoff = mine;
      requestAnimationFrame(() => {
        if (handoff !== mine) return;
        handoff = null;
        returnFocusRef.current?.()?.focus();
      });
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draftKey]);
  // a toast whose Try again would send from a composer no longer drawn goes with it; the one drawn again sends instead
  useEffect(() => () => failure.current && toast.close(failure.current), []);
  // So does the toast of one whose draft went: its comment was made after all, though its answer was lost, or it was
  // sent or cancelled elsewhere. The same text typed again is another comment.
  const had = useRef(draft);
  useEffect(() => {
    if (had.current && !draft) {
      unanswered.delete(draftKey);
      if (failure.current) toast.close(failure.current);
      failure.current = null;
    }
    had.current = draft;
  }, [draft, draftKey]);

  const update = (value) => write(() => ({ body: value }));
  const detach = (hash) => {
    write(({ attachments = NONE }) => ({ attachments: attachments.filter((f) => !isAttached(f) || f.hash !== hash) }));
    input.current?.focus();
  };
  const empty = !allowsEmpty && !text.trim();
  const save = async () => {
    if (empty || saving || busy) return;
    setSaving(true);
    await send({ key: draftKey, text, files, verb, onSave, close: onCancel });
    setSaving(false);
  };
  // the toast's Try again sends the text and files as they are by then
  saveRef.current = save;
  const cancel = () => {
    unanswered.delete(draftKey);
    stopAll();
    api.drafts.remove(draftKey);
    onCancel?.();
  };
  const onKeyDown = (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
      e.preventDefault();
      save();
    } else if (e.key === "Escape") {
      e.stopPropagation();
      cancel();
    }
  };

  // the viewer's keys leave a composer alone (viewer/viewer-keys.js)
  return (
    <div ref={root} className="flex flex-col gap-2" data-viewer-keys="off">
      <TextArea
        ref={input}
        name="comment"
        aria-label={label}
        placeholder={placeholder}
        rows={4}
        fullWidth
        variant={variant}
        value={text}
        onChange={(e) => update(e.target.value)}
        onKeyDown={onKeyDown}
      />
      <AttachedFiles files={attached} uploads={uploads} onRemove={detach} onStop={stop} onRetry={retry} />
      <div className="flex flex-wrap items-center gap-2">
        {/* a file can't join a comment on its way: one stored after the answer closed the composer would bring the
            sent text back as its draft */}
        {attaches && <AttachButton onSelect={attach} isDisabled={saving} />}
        <ComposerHint draftKey={draftKey} verb={verb} cancels={cancels} />
        {cancels && (
          <Button size="sm" variant="tertiary" onPress={cancel}>
            Cancel
          </Button>
        )}
        <WaitTooltip reason={busy ? WAIT_FOR_UPLOADS : null}>
          <Button size="sm" isPending={saving} isDisabled={empty || busy} onPress={save}>
            {pending(verb)}
          </Button>
        </WaitTooltip>
      </div>
    </div>
  );
}

// The line under a composer's text (ui-spec.md sections 6 and 12): the keys that send and cancel, and whether its
// server draft is saved: "Not saved — retrying" while a save fails, or the server's refusal
export function ComposerHint({ draftKey, verb, cancels }) {
  const saved = useSyncExternalStore(api.drafts.subscribe, () => api.drafts.saved(draftKey));
  const problem = useSyncExternalStore(api.drafts.subscribe, () => api.drafts.problem(draftKey));
  return (
    <p className="me-auto flex flex-wrap items-center gap-1 text-xs text-muted">
      <Kbd>
        {isMac ? <Kbd.Abbr keyValue="command" /> : <Kbd.Content>Ctrl</Kbd.Content>}
        <Kbd.Content>Enter</Kbd.Content>
      </Kbd>
      {`to ${verb.toLowerCase()}`}
      {cancels && (
        <>
          {" · "}
          <Kbd>
            <Kbd.Content>Esc</Kbd.Content>
          </Kbd>
          to cancel
        </>
      )}
      {problem ? <span className="text-danger">{`· Not saved: ${problem}`}</span> : !saved && <span className="text-warning">· Not saved — retrying</span>}
    </p>
  );
}

function CommentMenu({ c, thread }) {
  const actions = useContext(Actions);
  return (
    <Dropdown>
      <Button isIconOnly variant="ghost" size="sm" aria-label="Comment actions">
        <Ellipsis aria-hidden />
      </Button>
      <Dropdown.Popover placement="bottom end">
        <Dropdown.Menu onAction={(key) => (key === "edit" ? actions.open(`edit:${c.id}`) : actions.askDelete({ comment: c, thread }))}>
          <Dropdown.Item id="edit" textValue="Edit">
            <Pencil className="size-4 shrink-0 text-muted" aria-hidden />
            <Label elementType="span">Edit</Label>
          </Dropdown.Item>
          <Separator />
          <Dropdown.Item id="delete" textValue="Delete" variant="danger">
            <TrashBin className="size-4 shrink-0 text-danger" aria-hidden />
            <Label elementType="span">Delete</Label>
          </Dropdown.Item>
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}

// The number of each note of a viewer's content (a thread whose anchor is of that `kind`, a model's unless given) by
// its id, 1 on, in the order of `threads` (the asset's, oldest first): the number its pins show on the content
export function noteNumbers(threads, kind = "model") {
  const numbers = new Map();
  for (const t of threads) if (t.anchor?.kind === kind) numbers.set(t.id, numbers.size + 1);
  return numbers;
}

// A model note's picture (ui-spec.md section 18, "Conversation for model threads"): its root comment's Screenshot,
// else its pin's preview with the root's marks over it, as {file, shapes}; null without either
export function notePicture(thread) {
  const root = thread.comments[0];
  const files = (root?.attachments ?? []).filter((f) => mediaOf(f.mime) === "image");
  const shot = files.find((f) => f.role === "screenshot");
  if (shot) return { file: shot, shapes: [] };
  const preview = files.find((f) => f.role === "preview");
  return preview ? { file: preview, shapes: root.data?.shapes ?? [] } : null;
}

// A note whose surface changed in the version on screen (its `placement`) says so
export function OutdatedChip() {
  return (
    <Chip size="sm" color="warning" variant="soft">
      <Clock width={12} aria-hidden />
      <Chip.Label>Outdated</Chip.Label>
    </Chip>
  );
}

// A model's or a scene's note's facts over its comments: its picture, at most 320 px wide; its anchor in words; an
// Outdated Chip while the surface it is on changed in the version on screen (its `placement`), or a Moved Chip while
// its spot moved with the scene there (ui-spec.md section 20); and `goTo`, what goes to its view. `n` is its number
// (noteNumbers).
export function NoteHeader({ thread, n, goTo }) {
  const actions = useContext(Actions);
  const picture = notePicture(thread);
  const hash = picture?.file.hash;
  return (
    <div className="flex flex-col gap-2">
      {picture && (
        <MarkedPicture
          src={picture.file.url}
          alt={`Note ${n}'s picture`}
          shapes={picture.shapes}
          size={thread.anchor.view?.size}
          camera={thread.anchor.camera}
          className="max-w-[min(100%,20rem)]"
        />
      )}
      {picture && <ReferenceMenu marked={markedOf(thread).has(hash)} onReference={(m) => actions.reference(thread.id, hash, m)} />}
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <p className="min-w-0 text-sm text-muted wrap-anywhere">{thread.words}</p>
        {thread.placement === "outdated" && <OutdatedChip />}
        {thread.placement === "moved" && <Chip size="sm">Moved</Chip>}
        {goTo}
      </div>
    </div>
  );
}

// the hashes of the thread's pictures marked as references
const markedOf = (thread) => new Set((thread.references ?? []).map((r) => r.hash));

// One meta line (author, time, edited, and on an imported thread's first comment "Imported", ui-spec.md section 22),
// the text under it, its attachments (but `pictured`, the one shown as its thread's picture), and a menu that shows on
// hover.
function Comment({ c, thread, inset, pictured, imported = false }) {
  const actions = useContext(Actions);
  const files = c.attachments.filter((f) => f.hash !== pictured);
  return (
    <div data-comment={c.id} className="group/comment grid grid-cols-[2rem_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1">
      <AuthorAvatar kind={c.authorKind} inset={inset} />
      <p className="flex min-w-0 items-baseline gap-2">
        <span className="text-sm font-medium">{c.author}</span>
        <span className="truncate text-xs text-muted">
          <time dateTime={c.created} title={new Date(c.created).toLocaleString()}>
            {relativeTime(c.created)}
          </time>
          {c.edited && " · edited"}
        </span>
        {imported && (
          <Chip size="sm" className="shrink-0 self-center">
            Imported
          </Chip>
        )}
        {c.data?.decide && (
          <Chip size="sm" color="accent" variant="soft" className="shrink-0 self-center">
            Decision asked
          </Chip>
        )}
        {c.data?.decision && (
          <Chip size="sm" color="success" variant="soft" className="shrink-0 self-center">
            Decision
          </Chip>
        )}
      </p>
      <span className="opacity-0 transition-opacity group-hover/comment:opacity-100 focus-within:opacity-100 has-[[aria-expanded=true]]:opacity-100 pointer-coarse:opacity-100">
        <CommentMenu c={c} thread={thread} />
      </span>
      <div className="col-span-2 col-start-2 max-w-[90ch] text-sm/6 whitespace-pre-wrap wrap-anywhere">{c.body}</div>
      {files.length > 0 && <Attachments files={files} marked={markedOf(thread)} onReference={(hash, m) => actions.reference(thread.id, hash, m)} />}
    </div>
  );
}

// "Fixed in v13" for a thread a version fixed
const FixedIn = ({ n }) => (
  <Chip size="sm" color="success" variant="soft">
    {`Fixed in v${n}`}
  </Chip>
);

function ThreadActions({ thread, replyButton, decideButton }) {
  const actions = useContext(Actions);
  const [busy, setBusy] = useState(false);
  const toggle = async () => {
    setBusy(true);
    await actions.resolve(thread, !thread.resolved);
    setBusy(false);
    // the thread is drawn anew (collapsed, or open again) without this button: focus its row, or Resolve after a reopen
    refocus(() => {
      const box = document.querySelector(`article[data-thread="${thread.id}"]`);
      return thread.resolved ? box?.querySelector("[data-resolve]") : box?.querySelector("button");
    });
  };
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button ref={replyButton} data-reply size="sm" variant="tertiary" onPress={() => actions.open(`reply:${thread.id}`)}>
        <CommentIcon aria-hidden />
        Reply
      </Button>
      {!thread.resolved && (
        <Button ref={decideButton} size="sm" variant="tertiary" onPress={() => actions.open(`decide:${thread.id}`)}>
          <Flag aria-hidden />
          Make a decision
        </Button>
      )}
      <Button data-resolve size="sm" variant="ghost" isPending={busy} onPress={toggle}>
        {thread.resolved ? pending("Reopen conversation", <ArrowRotateLeft aria-hidden />) : pending("Resolve conversation", <CircleCheck aria-hidden />)}
      </Button>
      {thread.awaitingAgent && (
        <span className="ms-auto flex items-center gap-1.5 text-xs text-muted">
          <Clock className="size-3.5" aria-hidden />
          Waiting for agent
        </span>
      )}
    </div>
  );
}

// One thread: its comments, and a reply composer or the thread's buttons.
// `open` is the set of composer keys that are open on the page. `surface`: "card" on the canvas, "inset" inside a file
// card. `shown` is the version on screen: a thread written on another one says so.
export const Thread = memo(function Thread({ thread, open, header, shown, surface = "card" }) {
  const actions = useContext(Actions);
  const replyKey = `reply:${thread.id}`;
  const decideKey = `decide:${thread.id}`;
  // A resolved thread that holds an open reply or edit composer is drawn open: one resolved live under the owner's
  // typing, or one whose draft opened its composer after a reload. Collapsed by hand, the composer and its draft stay.
  const holds = open.has(replyKey) || open.has(decideKey) || thread.comments.some((c) => open.has(`edit:${c.id}`));
  const [expanded, setExpanded] = useState(() => thread.resolved && holds);
  const [seen, setSeen] = useState({ resolved: thread.resolved, holds });
  if (seen.resolved !== thread.resolved || seen.holds !== holds) {
    setSeen({ resolved: thread.resolved, holds });
    if (thread.resolved && holds) setExpanded(true);
  }
  const box = useRef(null);
  const replyButton = useRef(null);
  const decideButton = useRef(null);
  const [first] = thread.comments;
  // a kind's own card draws the thread's spot in place of `header` (conversation/cards.js); a model's or a scene's
  // note's picture shows over its comments (NoteHeader), and a card's picture over them, not again under the first
  // one's text
  const card = cardFor(thread);
  const pictured = card
    ? card.pictured
    : thread.anchor?.kind === "model" || thread.anchor?.kind === "scene"
      ? notePicture(thread)?.file.hash
      : null;
  const field = surface === "card" ? "secondary" : "primary";
  const facts = surface === "card" && (thread.version !== shown || thread.resolvedIn > 0) && (
    <div className="flex flex-wrap gap-2">
      {thread.version !== shown && <Chip size="sm">{`On v${thread.version}`}</Chip>}
      {thread.resolvedIn > 0 && <FixedIn n={thread.resolvedIn} />}
    </div>
  );
  const body = (
    <div className="flex flex-col gap-4">
      {card ? card.header : header}
      {facts}
      {thread.comments.map((c) => {
        const key = `edit:${c.id}`;
        if (!open.has(key))
          return <Comment key={c.id} c={c} thread={thread} inset={surface === "inset"} pictured={c === first ? pictured : null} imported={thread.imported && c === first} />;
        return (
          <Composer
            key={key}
            draftKey={key}
            where={{ ...actions.at, anchor: null }}
            verb="Save"
            label="Edit comment"
            initial={c.body}
            variant={field}
            // an edit changes the text only
            attaches={false}
            onSave={(text) => actions.edit(c.id, text)}
            onCancel={() => actions.close(key)}
            returnFocus={() => box.current?.querySelector(`[data-comment="${c.id}"] button`)}
          />
        );
      })}
      {open.has(replyKey) ? (
        <Composer
          key={replyKey}
          draftKey={replyKey}
          where={{ ...actions.at, anchor: null }}
          verb="Reply"
          label="Reply"
          placeholder="Reply…"
          variant={field}
          onSave={(text, clientId, files, draft) => actions.reply(thread.id, text, clientId, files, draft)}
          onCancel={() => actions.close(replyKey)}
          returnFocus={() => replyButton.current}
        />
      ) : open.has(decideKey) ? (
        <Composer
          key={decideKey}
          draftKey={decideKey}
          where={{ ...actions.at, anchor: null }}
          verb="Ask"
          label="Make a decision"
          placeholder="Add a line for the agent (optional)"
          variant={field}
          attaches={false}
          allowsEmpty
          onSave={(text, clientId, files, draft) => actions.decide(thread.id, text, clientId, draft)}
          onCancel={() => actions.close(decideKey)}
          returnFocus={() => decideButton.current}
        />
      ) : (
        <ThreadActions thread={thread} replyButton={replyButton} decideButton={decideButton} />
      )}
    </div>
  );
  // controlled, and the body is drawn only while open: a collapsed Disclosure stays mounted, with its menu in hidden content
  const content = thread.resolved ? (
    <Disclosure isExpanded={expanded} onExpandedChange={setExpanded}>
      <Disclosure.Heading>
        <Disclosure.Trigger className="flex w-full items-center gap-3 text-start">
          <CircleCheckFill className="size-4 shrink-0 text-success" aria-hidden />
          <span className="text-sm font-medium">Resolved</span>
          {thread.resolvedIn > 0 && <FixedIn n={thread.resolvedIn} />}
          <span className="min-w-0 flex-1 truncate text-sm text-muted">{first && `${first.author}: ${firstLine(first.body)}`}</span>
          {header && thread.file && <span className="max-w-1/2 min-w-0 truncate font-mono text-xs text-muted">{`${thread.file}:${thread.line}`}</span>}
          <Disclosure.Indicator />
        </Disclosure.Trigger>
      </Disclosure.Heading>
      <Disclosure.Content>
        <Disclosure.Body className="pt-4">{expanded && body}</Disclosure.Body>
      </Disclosure.Content>
    </Disclosure>
  ) : (
    body
  );
  const where = thread.file ? `${thread.file} line ${thread.line}` : thread.spot ? thread.spot : "the asset";
  return (
    <article aria-label={`Thread on ${where}`} data-thread={thread.id} ref={box} className="min-w-0 scroll-mt-[calc(var(--spiffa-sticky-h)+1rem)]">
      {surface === "card" ? (
        <Card className="gap-4">{content}</Card>
      ) : (
        <Surface variant="secondary" className="rounded-2xl p-4">
          {content}
        </Surface>
      )}
    </article>
  );
});

// Asks before deleting a comment. `target` is {comment, thread}; deleting a thread's first comment deletes the thread.
export function DeleteDialog({ target, onClose }) {
  const actions = useContext(Actions);
  const [deleting, setDeleting] = useState(false);
  // the closing dialog keeps its words until it has faded out
  const shownRef = useRef(null);
  if (target) shownRef.current = target;
  const last = shownRef.current;
  const isRoot = last && last.thread.comments[0]?.id === last.comment.id;
  const replies = last ? last.thread.comments.length - 1 : 0;
  let deleted = "The reply will be deleted.";
  if (isRoot) deleted = replies === 0 ? "The comment will be deleted." : `The comment and its ${replies} ${replies === 1 ? "reply" : "replies"} will be deleted.`;
  const confirm = async () => {
    setDeleting(true);
    try {
      await actions.remove(last.comment.id);
    } catch (e) {
      toast.danger("Couldn't delete the comment", { description: e.message, timeout: 10000 });
    }
    setDeleting(false);
    onClose();
    // the menu button the dialog would give focus back to went with the comment,
    // so focus moves to its thread's Reply button, or to the title when the thread went too
    refocus(() => {
      const thread = !isRoot && document.querySelector(`article[data-thread="${last.thread.id}"]`);
      return (thread && thread.querySelector("[data-reply]")) || document.getElementById("asset-title");
    });
  };
  return (
    <AlertDialog.Backdrop isOpen={Boolean(target)} onOpenChange={(isOpen) => !isOpen && onClose()} isKeyboardDismissDisabled={false}>
      <AlertDialog.Container placement="center">
        <AlertDialog.Dialog className="sm:max-w-[400px]">
          <AlertDialog.CloseTrigger />
          <AlertDialog.Header>
            <AlertDialog.Icon status="danger" />
            <AlertDialog.Heading>{isRoot ? "Delete this thread?" : "Delete this reply?"}</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <p className="text-sm text-muted">{`${deleted} This can't be undone.`}</p>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button slot="close" variant="tertiary">
              Cancel
            </Button>
            <Button variant="danger" isPending={deleting} onPress={confirm}>
              {pending(isRoot ? "Delete thread" : "Delete reply")}
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}
