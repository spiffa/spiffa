import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { Alert, buttonVariants, Label, Link, ListBox, Select, Skeleton, toast, ToggleButton, Tooltip } from "@heroui/react";
import { ArrowDownToLine, ArrowLeft, Comments, FileText, TriangleExclamation } from "@gravity-ui/icons";
import { api, blobUrl, mediaOf, navigate, short } from "../api.js";
import { noteDraftKey, noteDraftOf } from "../notes/keys.js";
import { noteNumbers, Thread } from "../Thread.jsx";
import { MissingFile, StateCard, useMedia } from "../ui.jsx";
import ThreadSide from "../viewer/ThreadSide.jsx";
import { bindViewerKeys } from "../viewer/viewer-keys.js";
import { FileList } from "../views/Basic.jsx";
import { fileParam, urlFile } from "../views/index.js";
import { MAX_QUOTE, passageAnchor } from "./anchor.js";
import Compare from "./Compare.jsx";
import { MAX_TEXT, textSource } from "./fetch.js";
import { paint, unpaint } from "./highlights.js";
import Markdown from "./Markdown.jsx";
import Passages, { NoLongerMatch, PassageComposer } from "./Passages.jsx";
import Selection, { selectionIn, useSelection } from "./Selection.jsx";
import { utf16ToCodePoint } from "./sourcemap.js";
import { newId } from "../ids.js";

// the composer and the note beside the text sit in a right column from 1280 px, elsewhere in a bottom Drawer
const XL = "(min-width: 80rem)";
// the words of N with nothing selected
const SELECT_FIRST = "Select a passage to comment on it";
// the words of a passage longer than a note's passage holds
const TOO_LONG = `Select a shorter passage: a note's passage holds up to ${MAX_QUOTE.toLocaleString("en")} characters`;
// a passage's highlight (ui-spec.md section 30): the accent at 20 %, the selected one at 35 % (highlights.js)
const HIGHLIGHTS = "[&_*::highlight(spiffa-note)]:bg-accent/20 [&_*::highlight(spiffa-note-active)]:bg-accent/35";

// the address with ?file= set to `key`, or without it for null, its other keys kept
function withFile(key) {
  const q = new URLSearchParams(location.search);
  if (key) q.set("file", key);
  else q.delete("file");
  const search = q.toString();
  return `${location.pathname}${search ? `?${search}` : ""}${location.hash}`;
}

// Where the text came from, above it: for a text in git, a muted "From git · main · 3f2a9c1 · docs/plans/x.md", or the
// warning Alert once its file has left the branch (meta.gitGone), whose versions Spiffa keeps
function GitLine({ asset, version }) {
  const git = asset.meta?.git;
  if (!git) return null;
  if (asset.meta.gitGone) {
    return (
      <Alert status="warning" className="basis-full">
        <Alert.Indicator />
        <Alert.Content>
          <Alert.Title>{`No longer on ${git.branch} at ${git.path}`}</Alert.Title>
          <Alert.Description>Spiffa keeps the versions it saw.</Alert.Description>
        </Alert.Content>
      </Alert>
    );
  }
  const commit = version.source?.commit;
  return <p className="min-w-0 flex-1 truncate text-sm text-muted">{["From git", git.branch, commit && short(commit), git.path].filter(Boolean).join(" · ")}</p>;
}

// the File Select, of the version's text files, when it has more than one
function FileSelect({ texts, file }) {
  return (
    <Select aria-label="File" selectedKey={fileParam(file)} onSelectionChange={(key) => key && key !== fileParam(file) && navigate(withFile(key))} className="w-56 max-w-full">
      <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox aria-label="Files">
          {texts.map((f) => (
            <ListBox.Item key={fileParam(f)} id={fileParam(f)} textValue={f.name}>
              <Label className="truncate">{f.name}</Label>
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

// "Too large to show here", with Download for a file Spiffa holds the bytes of (a text in git is read from git only)
function TooLarge({ file }) {
  return (
    <StateCard icon={FileText} title="Too large to show here" description="Texts over 2 MB are not drawn.">
      {file.hash && (
        <a href={blobUrl(file.hash, file.name)} download={file.name} className={buttonVariants({ variant: "secondary", size: "sm" })}>
          <ArrowDownToLine aria-hidden />
          Download
        </a>
      )}
    </StateCard>
  );
}

// The source `load()` reads (a promise of the text), read again whenever `key` changes: null while it is read, else
// {source, length} (its length in code points) or {error}. Nothing is read for a null key.
export function useSource(key, load) {
  const [read, setRead] = useState(null);
  const loadRef = useRef(load);
  loadRef.current = load;
  useEffect(() => {
    if (key === null) return undefined;
    let live = true;
    setRead(null);
    loadRef.current().then(
      (source) => live && setRead({ source, length: utf16ToCodePoint(source, source.length) }),
      (error) => live && setRead({ error }),
    );
    return () => {
      live = false;
    };
  }, [key]);
  return read;
}

// The text of `file` in version n of the asset, read through the text route (useSource). A missing file and one over
// 2 MB are not read, nor is anything without a file.
function useText(slug, n, file) {
  const { role, name, missing } = file ?? {};
  const readable = slug && name && !missing && !(file.size > MAX_TEXT);
  return useSource(readable ? JSON.stringify([slug, n, role, name]) : null, () => textSource(slug, n, { role, name }));
}

// the text `read` (useText) of `file`: drawn (markdown) or shown as it is, or the state it is in
export function Body({ file, read }) {
  if (file.missing) return <MissingFile what="file" reason={file.missing} />;
  if (file.size > MAX_TEXT || read?.error?.status === 413) return <TooLarge file={file} />;
  if (read?.error) return <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't read this text" description={read.error.message} />;
  if (!read) {
    return (
      <div className="flex max-w-[72ch] flex-col gap-3" aria-hidden>
        {["w-2/3", "w-full", "w-5/6", "w-1/2"].map((w) => (
          <Skeleton key={w} className={`h-3 ${w} rounded-lg`} />
        ))}
      </div>
    );
  }
  if (file.mime === "text/markdown") {
    return (
      <div className="max-w-[72ch]">
        <Markdown source={read.source} />
      </div>
    );
  }
  // plain text: one stamped span, its whole source
  return (
    <pre className="max-w-[72ch] font-mono text-code whitespace-pre-wrap wrap-anywhere">
      <span data-s={0} data-e={read.length}>
        {read.source}
      </span>
    </pre>
  );
}

// The text compared with the one on screen (`file`, read, under `label`) as section 30's Compare draws it, its version on
// screen's blocks under `root` (a ref); or the state either text is in. `compare` is the other text: {label, file,
// read}, its file null when it has no text and undefined while it is not known yet; or {label, error} when it could
// not be had.
function CompareBody({ file, read, label, compare, root, onDrawn }) {
  if (compare.error) return <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't compare" description={compare.error} />;
  if (compare.file === null) return <StateCard icon={FileText} title={`${compare.label} has no text`} description="There is nothing to compare this text with." />;
  for (const [f, r] of [
    [file, read],
    [compare.file, compare.read],
  ]) {
    if (f && (f.missing || f.size > MAX_TEXT || r?.error)) return <Body file={f} read={r} />;
  }
  if (!read || !compare.read) return <Body file={file} read={null} />;
  return (
    <Compare before={{ source: compare.read.source, label: compare.label }} after={{ source: read.source, label }} markdown={file.mime === "text/markdown"} root={root} onDrawn={onDrawn} />
  );
}

// the text file of a version compared with `file`: the one of its name, else its first
function textLike(version, file) {
  const texts = version?.files.filter((f) => mediaOf(f.mime) === "text") ?? [];
  return texts.find((f) => f.name === file.name) ?? texts[0];
}

// where a note stands on the version on screen: drawn on its passage (where it was written, or moved), or only in
// Conversation (outdated, or not known)
const drawnOn = (thread) => !thread.placement || thread.placement === "current" || thread.placement === "moved";
// whether a passage's anchor names the text file `target` names (passageAnchor)
const onTarget = (anchor, target) => Object.entries(target).every(([k, v]) => anchor?.[k] === v);

// A text with its passage notes (ui-spec.md section 30, "Passages"): the text, the highlights of its notes (resolved
// ones too while `resolved`) and their markers, Comment for a passage selected (and N), and beside it the composer of a
// new note or the note a marker opened; under it, the line that links the notes that no longer match it. A note draft
// of this text left by a reload opens again. The text is `file` ({name, mime, size, missing, hash}) as `read`
// (useSource) in version n of the asset `slug`; its notes are the `threads` that are passages of `target` (the anchor's
// file: {name} for a file of the version, which has that `role`, or a code review's {item, path, side}). While another
// text is compared (`compare`: CompareBody's), the text is section 30's Compare, whose blocks of the one on screen
// (`label`) take the notes.
export function TextNotes({ slug, n, label, file, read, role, target, threads, open, resolved, compare }) {
  // the text drawn anew, for the markers to measure again and the highlights to be painted again: read, or a fold of
  // the comparison opened (folds)
  const [folds, setFolds] = useState(0);
  const drawn = useMemo(() => ({ read, compared: compare?.read, folds }), [read, compare?.read, folds]);
  const textRoot = useRef(null);
  const box = useRef(null);
  const selection = useSelection(textRoot, box);
  const column = useMedia(XL);
  // beside the text: {draft, fresh} a new note's composer, {thread} a note
  const [beside, setBeside] = useState(null);
  const restored = useRef(false);
  const besideDraft = useSyncExternalStore(api.drafts.subscribe, () => (beside?.draft ? api.drafts.peek(beside.draft) : undefined));

  const notes = threads.filter(
    (t) => t.anchor?.kind === "text" && onTarget(t.anchor, target) && (!t.fileRole || t.fileRole === role) && (resolved || !t.resolved),
  );
  const shown = notes.filter(drawnOn);
  const gone = notes.filter((t) => t.placement === "outdated");
  const numbers = noteNumbers(threads, "text");
  const besideThread = beside?.thread && threads.find((t) => t.id === beside.thread);
  const composing = Boolean(beside?.draft && besideDraft);

  // something else beside the text: a new note's draft left with nothing written goes
  const putBeside = (next) => {
    restored.current = true;
    const left = beside?.draft && beside.draft !== next?.draft && api.drafts.peek(beside.draft);
    if (left && !left.body.trim()) api.drafts.remove(beside.draft);
    setBeside(next);
  };

  // a note draft of this file a reload left: its composer opens again, once
  const draftKeys = useSyncExternalStore(api.drafts.subscribe, api.drafts.keys);
  useEffect(() => {
    if (restored.current || beside) return;
    const key = draftKeys.findLast((k) => {
      const of = noteDraftOf(k, "text");
      return of?.asset === slug && of.version === n && onTarget(api.drafts.peek(k).anchor, target);
    });
    if (!key) return;
    restored.current = true;
    setBeside({ draft: key });
    // the target is the same for the life of the text (its key)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draftKeys, beside, slug, n]);

  // the composer of a note on the passage `at` ({start, end} in the source; null: nothing selected, which says so)
  const commentOn = (at) => {
    if (!at || !read?.source) {
      toast(SELECT_FIRST);
      return;
    }
    const anchor = passageAnchor(read.source, at, target);
    if (!anchor) {
      toast(TOO_LONG);
      return;
    }
    const key = noteDraftKey(slug, n, "text", newId());
    api.drafts.put(key, { body: "", asset: slug, version: n, anchor });
    getSelection().removeAllRanges();
    putBeside({ draft: key, fresh: true });
  };
  // N: a note on the passage selected now
  const keyRef = useRef(null);
  keyRef.current = (name) => {
    if (name !== "n") return false;
    commentOn(selectionIn(textRoot.current));
    return true;
  };
  useEffect(() => bindViewerKeys(document, { canvas: () => null, key: (name) => keyRef.current(name) }), []);

  // the passages painted: the notes drawn, and the one beside the text, or the passage being commented on, selected
  const painted = composing ? [...shown, { id: beside.draft, anchor: besideDraft.anchor }] : shown;
  const active = composing ? beside.draft : beside?.thread;
  useEffect(() => {
    if (read?.source !== undefined) paint(textRoot.current, painted, active);
  });
  useEffect(() => unpaint, []);

  const besideContent = composing ? (
    <PassageComposer
      key={beside.draft}
      draftKey={beside.draft}
      role={role}
      fresh={beside.fresh}
      onSent={(thread) => putBeside({ thread: thread.id })}
      onCancel={() => setBeside(null)}
    />
  ) : (
    besideThread && <Thread thread={besideThread} open={open} shown={n} />
  );

  return (
    <>
      <div className={`grid gap-6 ${besideContent ? "xl:grid-cols-[minmax(0,1fr)_22.5rem]" : ""}`}>
        <div className="flex min-w-0 flex-col gap-4">
          <div ref={box} className={`relative pe-8 ${compare ? "max-w-[calc(144ch+4rem)]" : "max-w-[calc(72ch+2rem)]"} ${HIGHLIGHTS}`}>
            {compare ? (
              <CompareBody key={compare.key} file={file} read={read} label={label} compare={compare} root={textRoot} onDrawn={() => setFolds((k) => k + 1)} />
            ) : (
              <div ref={textRoot} data-text-root>
                <Body file={file} read={read} />
              </div>
            )}
            {read?.source !== undefined && (
              <Passages root={textRoot} box={box} notes={shown} numbers={numbers} drawn={drawn} selected={beside?.thread} onSelect={(id) => putBeside({ thread: id })} />
            )}
            <Selection selection={read?.source !== undefined ? selection : null} onComment={() => commentOn(selection)} />
          </div>
          <NoLongerMatch notes={gone} />
        </div>
        {column && besideContent && (
          <aside aria-label="Note" className="flex min-w-0 flex-col gap-3">
            <ThreadSide column composing={composing}>
              {besideContent}
            </ThreadSide>
          </aside>
        )}
      </div>
      {!column && (
        <ThreadSide composing={composing} label={composing ? "New note" : `Note ${numbers.get(beside?.thread)}`} onClose={() => putBeside(null)}>
          {besideContent}
        </ThreadSide>
      )}
    </>
  );
}

// A text file of a version with its passage notes (TextNotes): `file` of `version`, read through the text route; while
// another version is compared (`other`, of the asset `otherSlug`), compared with that version's text of the same
// name, else its first.
function FileNotes({ slug, version, label, file, threads, open, resolved, other, otherSlug }) {
  const n = version.number;
  const read = useText(slug, n, file);
  const otherFile = other?.version ? (textLike(other.version, file) ?? null) : undefined;
  const otherRead = useText(otherSlug, other?.version?.number, otherFile);
  const compare = other && (other.error ? other : { key: `${otherSlug}@${other.version?.number}`, label: other.label, file: otherFile, read: otherRead });
  return (
    <TextNotes
      slug={slug}
      n={n}
      label={label}
      file={file}
      read={read}
      role={file.role}
      target={{ name: file.name }}
      threads={threads}
      open={open}
      resolved={resolved}
      compare={compare}
    />
  );
}

// The text viewer (ui-spec.md section 30): a text asset's Review tab, or any asset's text file opened with ?file=.
// Above the text, where it came from (a text in git), the File Select and Notes (resolved notes shown too while on);
// then the text in one column, markdown drawn with its source offsets stamped on it (text/sourcemap.js maps a selection
// to the source), with its passage notes (TextNotes). `threads` are the asset's (Thread.jsx threadOf), placed on the
// version on screen; `open` the open composers' keys. `other` is a version compared with it (?vs=: {label, version}
// or {label, error}), of the asset `comparing` names (<slug>@<n>); the text is then section 30's Compare, the version
// on screen under `label`.
export default function TextViewer({ asset, version, label, other, comparing, threads, open }) {
  const [resolved, setResolved] = useState(false);
  const texts = version.files.filter((f) => mediaOf(f.mime) === "text");
  const key = urlFile();
  const file = (key && texts.find((f) => fileParam(f) === key)) || texts[0];
  if (!file || version.files.some((f) => f.purged)) return <FileList version={version} />;
  return (
    <section aria-label="Text" className="flex flex-col gap-6">
      {asset.kind !== "text" && (
        <Link onPress={() => navigate(withFile(null))} className="w-fit text-sm text-muted no-underline">
          <ArrowLeft aria-hidden />
          {`Back to the ${asset.kind}`}
        </Link>
      )}
      <div className="flex flex-wrap items-center gap-3">
        <GitLine asset={asset} version={version} />
        <div className="ms-auto flex items-center gap-2">
          {texts.length > 1 && <FileSelect texts={texts} file={file} />}
          <Tooltip delay={300}>
            <ToggleButton size="sm" isSelected={resolved} onChange={setResolved}>
              <Comments aria-hidden />
              Notes
            </ToggleButton>
            <Tooltip.Content>Show resolved notes</Tooltip.Content>
          </Tooltip>
        </div>
      </div>
      <FileNotes
        key={`${version.number}:${fileParam(file)}`}
        slug={asset.slug}
        version={version}
        label={label}
        file={file}
        threads={threads}
        open={open}
        resolved={resolved}
        other={other}
        otherSlug={comparing?.slice(0, comparing.lastIndexOf("@"))}
      />
    </section>
  );
}
