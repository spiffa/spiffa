import { useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { toast } from "@heroui/react";
import { api, blobUrl, upload } from "../api.js";
import { noteDraftKey, noteDraftOf } from "../notes/keys.js";
import { takeScreenshot } from "../notes/Screenshot.jsx";
import { Actions, noteNumbers, threadOf } from "../Thread.jsx";
import { LABELS, sourceParam } from "./compare.js";
import { atNoteView, pinsOf } from "./media.js";
import { absoluteName, assetName } from "../project.js";
import { newId } from "../ids.js";

// The viewer's notes (ui-spec.md section 18, "Pins" and "New pin"), on the asset page only: each panel's pins, Pin
// mode (the toolbar, or N), a new pin's composer and the note a pin opens, beside the viewer (ThreadSide.jsx), with
// marks drawn over the panel on the notes layer while the camera is at the note's view (media.js), Screenshot
// (notes/Screenshot.jsx) and Go to view. The content (content.js) names a spot: its hit, its anchor, where a note's
// pin shows on a panel, and a Screenshot's pins.

// the long side of a pin's picture, in pixels
const PREVIEW = 800;
// what the notes say of a content that names none of its own (content.js words): a click that pinned nothing, a
// Screenshot of nothing, a Screenshot's pin off the content
const WORDS = {
  missed: "Click on the view to pin a note",
  empty: "Nothing shows yet: take the screenshot once the view is drawn",
  off: "Off the view: what's here",
};

// a picture of the canvas's shape at PREVIEW pixels on its long side
const previewSize = ([width, height]) =>
  width >= height ? { width: PREVIEW, height: Math.round((PREVIEW * height) / width) } : { width: Math.round((PREVIEW * width) / height), height: PREVIEW };
// a note draft with nothing in it but its spot and picture, which a new pin, or another note, replaces
const blank = (draft) => !draft?.body.trim() && !draft?.data?.shapes?.length;
// the kinds of note a content writes in the composer (content.js noteKinds), whose drafts a reload opens again
const PIN_ONLY = ["pin"];
// a mark kept where the content's world is, not on the canvas (content.js media): it shows wherever the camera is
const inWorld = (shape) => (shape.space ?? "screen") !== "screen";
// "char-06@3": a version as the panels' threads are kept
const versionKey = (asset, n) => `${asset}@${n}`;
// no marks, no threads, no pins
const NONE = [];
// the Go to view asks the viewer took: one asked before the Review tab was last drawn is not taken again
const goneTo = new WeakSet();

// useNotesOn(chrome, address, threads) → whether the viewer has its notes: on the asset page, with its threads
export function useNotesOn(chrome, address, threads) {
  const actions = useContext(Actions);
  return chrome && address && Boolean(actions && threads);
}

// useNotes(v) → the notes' state and ways. `v` is the viewer's: {content, notesOn, slug, version, threads, goTo, pool,
// sources (the panels'), hosts (a ref of their hosts), hostsChanged, panelOf, rig (a ref), viewRef, subscribe,
// onView(patch), setCamera(camera) (the rig and the address at that camera), again() (the panels made anew),
// holdStill() (the camera stopped where it is), panelAt(x, y) ({index, x, y} on the panel at a point of the page, null
// off every panel), goToOwn(anchor, index) (the content's part of Go to view, content.js use's goTo)}.
// A viewer with no camera rig (the 2D viewer, whose OpenSeadragon owns the view) gives no `rig`: its notes' marks are
// kept on the content (content.js media), so they show and are drawn at any view, and Go to view is the content's
// part alone (goToOwn's patch). A host's panel without getCamera (a picture's) is a flat surface that settles at once.
export function useNotes(v) {
  const { content, notesOn, slug, version, threads, goTo, pool, sources, hosts, hostsChanged, rig, viewRef, subscribe } = v;
  const words = content.words ?? WORDS;
  const noteKinds = content.noteKinds ?? PIN_ONLY;
  // Pin mode, and whether resolved and outdated pins show (Notes)
  const [pinMode, setPinMode] = useState(false);
  const [everyNote, setEveryNote] = useState(false);
  // what is beside the viewer: {thread: id, panel}, the note a pin or Go to view opened, or {draft: key, panel, fresh},
  // a pin's composer (fresh: the pin was just made); panel is the index of the panel the note shows on (-1: none)
  const [beside, setBeside] = useState(null);
  // the mark tool chosen in the composer; camera input is off while one draws
  const [tool, setTool] = useState(null);
  // the picture of the pin being written: {key, url (its local address, null until it is taken), uploading (until it is
  // stored on the server, or failed)}
  const [preview, setPreview] = useState(null);
  // whether the camera is at the view of the note beside the viewer
  const [atView, setAtView] = useState(false);
  // the threads of the panels' versions other than the one on screen, by versionKey, placed on their version, and a
  // count of the notes sent, after which they are read again
  const [elsewhere, setElsewhere] = useState({});
  const [sent, setSent] = useState(0);
  // the composer of a pin draft a reload left is opened once, unless a pin, a note or Go to view came first
  const restored = useRef(false);
  // the camera holds still while a pin's picture is taken; whether a mark tool draws
  const holding = useRef(false);
  const drawingRef = useRef(false);
  // the Screenshot open over the page: {key, picture}, its draft's key and, for one just taken, the promise of its
  // picture; and whether the one a reload left was opened again
  const [shot, setShot] = useState(null);
  const shotRestored = useRef(false);

  // each panel's version's threads: the version on screen's are Asset.jsx's; the others are read here, again after a
  // change of the asset's (a live update) or a note sent. A panel that draws other versions besides its source's (its
  // host's `inner`: a model lineup's members) shows their notes made on its source's version too (anchor.page).
  const pageKey = versionKey(slug, version.number);
  const innerOf = (i) => hosts.current[i]?.inner ?? NONE;
  const innerKeys = sources.flatMap((_, i) => innerOf(i).map((v) => versionKey(v.asset, v.version)));
  const otherKeys = [...new Set([...sources.map((s) => versionKey(s.asset, s.version)), ...innerKeys])].filter((key) => key !== pageKey).join(" ");
  useEffect(() => {
    if (!notesOn || !otherKeys) return undefined;
    let live = true;
    for (const key of otherKeys.split(" ")) {
      const at = key.lastIndexOf("@");
      api("GET", `/api/assets/${key.slice(0, at)}/-/threads?on=${key.slice(at + 1)}`).then(
        (list) => live && setElsewhere((old) => ({ ...old, [key]: list.map(threadOf) })),
        () => {},
      );
    }
    return () => {
      live = false;
    };
  }, [notesOn, otherKeys, threads, sent]);
  const threadsOf = (key) => (key === pageKey ? threads : (elsewhere[key] ?? NONE));
  // the notes of the panel of index i, showing `source`: its version's, and those its inner versions' made on it
  const listOf = (source, i) => {
    const key = versionKey(source.asset, source.version);
    // the page a note was made on, by its project and slug, whatever page made or shows it
    const made = (t) => absoluteName(t.anchor?.page?.asset) === absoluteName(source.asset) && t.anchor.page.version === source.version;
    const inner = [...new Set(innerOf(i).map((v) => versionKey(v.asset, v.version)))].filter((k) => k !== key).flatMap((k) => threadsOf(k).filter(made));
    return inner.length ? [...threadsOf(key), ...inner] : threadsOf(key);
  };
  // the drafts of the other assets the panels show (Asset.jsx reads the asset's own)
  const otherAssets = [...new Set(sources.map((s) => s.asset))].filter((a) => a !== slug).join(" ");
  useEffect(() => {
    if (notesOn && otherAssets) for (const other of otherAssets.split(" ")) api.drafts.get(other).catch(() => {});
  }, [notesOn, otherAssets]);

  // the note beside the viewer: a pin draft, or a thread
  const besideDraft = useSyncExternalStore(api.drafts.subscribe, () => (beside?.draft ? api.drafts.peek(beside.draft) : undefined));
  const besideList = beside?.thread ? (sources[beside.panel] ? listOf(sources[beside.panel], beside.panel) : threads) : null;
  const besideThread = beside?.thread ? (besideList.find((t) => t.id === beside.thread) ?? threads.find((t) => t.id === beside.thread) ?? null) : null;
  const besideAnchor = beside?.draft ? besideDraft?.anchor : besideThread?.anchor;
  // a Screenshot's marks are in its picture, not on the canvas
  const besideMarks = (besideAnchor?.screenshot ? null : beside?.draft ? besideDraft?.data?.shapes : besideThread?.comments[0]?.data?.shapes) ?? NONE;
  // whether the camera is at its view, after each camera a panel drew (always, without a rig)
  useEffect(() => {
    if (!besideAnchor || !rig) return undefined;
    const check = () => setAtView(Boolean(rig.current) && atNoteView(besideAnchor, rig.current.get()));
    check();
    return subscribe(check);
  }, [besideAnchor, subscribe, rig]);
  // a composer whose draft went (sent, cancelled) closes, unless something else is beside the viewer by then
  const draftGone = Boolean(beside?.draft) && !besideDraft;
  useEffect(() => {
    if (draftGone) setBeside((now) => (now?.draft && !api.drafts.peek(now.draft) ? null : now));
  }, [draftGone]);
  // its picture's local address goes with it, and with the viewer
  useEffect(() => {
    if (!preview || preview.key === beside?.draft) return;
    if (preview.url) URL.revokeObjectURL(preview.url);
    setPreview(null);
  }, [preview, beside]);
  const previewUrl = useRef(null);
  previewUrl.current = preview?.url;
  useEffect(() => () => previewUrl.current && URL.revokeObjectURL(previewUrl.current), []);
  // the marks shown over the note's panel: on the canvas only at its view, in the content's world wherever the
  // camera is (a scene's Map marks, on the ground)
  const atViewNow = rig ? atView : true;
  const shownMarks = useMemo(() => (atViewNow ? besideMarks : besideMarks.filter(inWorld)), [atViewNow, besideMarks]);
  // a mark tool draws only in a composer, at its note's view; the camera does not move meanwhile
  const drawing = beside?.draft && atViewNow ? tool : null;
  drawingRef.current = Boolean(drawing);
  useEffect(() => {
    if (!drawing) setTool(null);
    rig?.current?.setInput(!drawing && !holding.current);
  }, [drawing, rig]);

  const sourcesKey = sources.map(sourceParam).join(" ");
  // each panel's pins: its version's notes' pins (media.js pinsOf, each where the content places it on that panel:
  // content.js pinPoint, on the node it names: pinNode), the resolved and outdated ones only with Notes on, and the
  // pin of the composer, if it is on that panel. Each keeps its note (`thread`; the composer's its `anchor`) for the
  // content's layers. A panel shows the files its host names (its own, and for a model every file As in the game
  // places for its look's pickLod), its source's until its host is there, at the LOD level its host draws (`level`) or
  // every one it places (`placing`, under Auto and As in the game) of its version's levels (`levels`; media.js
  // pinShows).
  const pins = useMemo(
    () => {
      const showing = sources.map((source, i) => {
        const h = hosts.current[i];
        return { ...source, roles: h?.roles ?? [source.role], level: h?.level ?? null, placing: h?.placing ?? null, levels: h?.versionLod?.levels ?? null };
      });
      const onScreen = { asset: slug, version: version.number };
      return showing.map((source, i) => {
        if (!notesOn) return NONE;
        const list = listOf(source, i);
        const numbers = noteNumbers(list, content.kind);
        const view = hosts.current[i] ?? null;
        const shown = list
          .filter((t) => t.anchor?.kind === content.kind && (everyNote || (!t.resolved && t.placement !== "outdated")))
          .flatMap((t) =>
            pinsOf(
              t,
              numbers.get(t.id),
              (mark) => content.pinPoint(t, source, { sources: showing, onScreen, mark, view }),
              (mark) => content.pinNode?.(t, mark),
            ).map((pin) => ({ ...pin, thread: t })),
          );
        const draft = beside?.draft && beside.panel === i && besideDraft ? { anchor: besideDraft.anchor, asset: besideDraft.asset, version: besideDraft.version } : null;
        const point = draft && content.pinPoint(draft, source, { draft: true, view });
        if (point) shown.push({ id: beside.draft, n: numbers.size + 1, point, node: content.pinNode?.(draft), ...draft, draft: true });
        // where the panel shows each (a lineup: on each member that shows its file)
        return content.pinsOn ? content.pinsOn(shown, view) : shown;
      });
    },
    // sourcesKey names the sources, hostsChanged the hosts' files, and listOf reads threads and elsewhere
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [notesOn, sourcesKey, hostsChanged, slug, version.number, threads, elsewhere, everyNote, beside, besideDraft?.anchor],
  );

  // the list of notes beside the viewer (ThreadSide.jsx NoteList): the notes whose pins show, each once, under the
  // first panel it shows on
  const noteGroups = useMemo(() => {
    const listed = new Set();
    return sources.map((source, i) => {
      const list = listOf(source, i);
      const notes = pins[i].flatMap((pin) => {
        if (pin.draft || listed.has(pin.id)) return [];
        listed.add(pin.id);
        return [{ ...pin, n: pin.note ?? pin.n, thread: list.find((t) => t.id === pin.id), panel: i }];
      });
      return { key: LABELS[i], title: `Panel ${LABELS[i]} · ${assetName(source.asset)} v${source.version}`, notes };
    });
    // pins change with the sources and their threads
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pins]);

  // a composer that is opened again after a reload: the last note draft of the content's composer kinds on this page
  // (a pin's, and a scene's span, area or Adjust; one made in a compare panel names the page in its anchor), on the
  // panel showing its version
  const draftKeys = useSyncExternalStore(api.drafts.subscribe, api.drafts.keys);
  useEffect(() => {
    if (!notesOn || restored.current || beside) return;
    const mine = draftKeys.filter((key) => {
      const of = noteDraftOf(key);
      const page = api.drafts.peek(key)?.anchor?.page;
      return of && noteKinds.includes(of.kind) && (page ? absoluteName(page.asset) === absoluteName(slug) && page.version === version.number : of.asset === slug && of.version === version.number);
    });
    if (!mine.length) return;
    restored.current = true;
    const of = noteDraftOf(mine.at(-1));
    // on the panel of its version, else of its page (a lineup's member's note, on the lineup's panel)
    const page = api.drafts.peek(mine.at(-1))?.anchor?.page;
    const panelOf = (at) => (at ? sources.findIndex((s) => s.asset === at.asset && s.version === at.version) : -1);
    const panel = panelOf(of);
    setBeside({ draft: mine.at(-1), panel: panel >= 0 ? panel : panelOf(page) });
    // sources are read as they are now
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [notesOn, draftKeys, beside, slug, version.number]);

  // a Screenshot a reload left on this page's version, with its picture, is opened again once, at its view, unless one
  // was taken first
  useEffect(() => {
    if (!notesOn || !pool || shotRestored.current || shot) return;
    const ours = (key) => noteDraftOf(key, "screenshot")?.asset === slug && noteDraftOf(key, "screenshot").version === version.number;
    const key = draftKeys.findLast((k) => ours(k) && api.drafts.peek(k).attachments?.some((f) => f.role === "screenshot"));
    if (!key) return;
    shotRestored.current = true;
    setShot({ key });
    // at its view on the panel of its first panel's version (panel A when none shows it)
    const { anchor } = api.drafts.peek(key);
    const [first] = anchor.screenshot?.panels ?? [];
    goToNote({ anchor }, Math.max(0, sources.findIndex((s) => s.asset === first?.asset && s.version === first?.version)));
    // goToNote reads the view as it is now
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [notesOn, pool, draftKeys, shot, slug, version.number]);

  // something else beside the viewer: a note draft left as it was made, with nothing written or drawn and nothing of
  // the content's own in it (content.js holds: a scene's Adjust with a change), goes
  function putBeside(next) {
    restored.current = true;
    const left = beside?.draft !== next?.draft && beside?.draft && api.drafts.peek(beside.draft);
    if (left && blank(left) && !content.holds?.(left)) api.drafts.remove(beside.draft);
    setBeside(next);
  }

  // A note of `kind` (keys.js: a pin, or a content's own, such as a scene's span) on the panel of that index: the
  // camera stops where it is and holds still until the panel has drawn it and its picture is taken; anchorOf(ctx), with
  // the panel's camera and view ({camera, view, page, state}: content.js pinAnchor's), makes the anchor of a new note
  // draft on the panel's version (the page's in the anchor, for a compare panel), whose composer opens at once; then
  // the picture of that moment, taken from that camera, goes to the server and into the draft (role preview), unless
  // the content takes none (content.js preview false: a picture's note is shown by the server's crop of it). An
  // anchorOf that makes none (a click that missed) says so. Answers the draft's key, once it is made (null: none).
  const noteAt = (index, kind, anchorOf) => noteOn(index, kind, (ctx) => ({ anchor: anchorOf(ctx), on: null }));
  // noteAt's work, made(ctx) answering the anchor and the version the note goes on when it is not the panel's
  // ({asset, version}: a lineup's member's, content.js noteOn; null: the panel's)
  async function noteOn(index, kind, made) {
    const h = hosts.current[index];
    if (!h?.panel || h.stopped) {
      toast(words.missed);
      return null;
    }
    v.holdStill();
    holding.current = true;
    rig?.current.setInput(false);
    const still = () => {
      holding.current = false;
      rig?.current?.setInput(!drawingRef.current);
    };
    await h.panel.settle?.().catch(() => {});
    const source = sources[index];
    const onPage = source.asset === slug && source.version === version.number;
    const page = onPage ? null : { asset: slug, version: version.number };
    const { anchor, on } = (hosts.current[index] === h && !h.stopped && made({ camera: h.panel.getCamera?.(), view: h, page, state: viewRef.current })) || {};
    if (!anchor) {
      still();
      toast(words.missed);
      return null;
    }
    const size = [h.box.clientWidth, h.box.clientHeight];
    const { asset, version: n } = on ?? source;
    const key = noteDraftKey(asset, n, kind, newId());
    const fileRole = content.fileRole?.(h);
    api.drafts.put(key, { body: "", asset, version: n, anchor, data: { shapes: [], ...(fileRole && { fileRole }) } });
    putBeside({ draft: key, panel: index, fresh: true });
    setPinMode(false);
    if (preview?.url) URL.revokeObjectURL(preview.url);
    if (content.preview === false) {
      setPreview(null);
      still();
      return key;
    }
    setPreview({ key, url: null, uploading: true });
    takePreview(h, key, size, still);
    return key;
  }
  // the picture of a new note's moment (noteAt), into its draft (role preview), its camera held still until it is taken
  async function takePreview(h, key, size, still) {
    const leave = () => setPreview((old) => (old?.key === key ? { ...old, uploading: false } : old));
    let picture;
    try {
      ({ blob: picture } = await h.panel.capture(previewSize(size)));
    } catch (e) {
      toast.danger("Couldn't take the pin's picture", { description: e.message, timeout: 10000 });
      leave();
      return;
    } finally {
      still();
    }
    const url = URL.createObjectURL(picture);
    setPreview((old) => (old?.key === key ? { ...old, url } : old));
    try {
      const { hash, mime, size: bytes } = await upload(new File([picture], "preview.png", { type: "image/png" }));
      const draft = api.drafts.peek(key);
      if (draft) api.drafts.put(key, { ...draft, attachments: [{ hash, mime, size: bytes, role: "preview", meta: {}, url: blobUrl(hash) }] });
    } catch (e) {
      toast.danger("Couldn't store the pin's picture", { description: e.message, timeout: 10000 });
    }
    leave();
  }
  // A pin at that point of a panel ({index, x, y}, panel pixels): the content's hit there makes its anchor (noteAt); a
  // click that misses says so
  const pinAt = ({ index, x, y }) =>
    noteOn(index, "pin", (ctx) => {
      const hit = content.hit(ctx.view, x, y);
      return hit && { anchor: content.pinAnchor(hit, ctx), on: content.noteOn?.(hit, ctx.view) ?? null };
    });
  const pinAtPoint = (x, y) => {
    const at = v.panelAt(x, y);
    if (at) pinAt(at);
    else toast(words.missed);
  };

  // Screenshot: every panel shown (`clips`, a compare mode's stacked panels as they show) at this moment, the camera
  // stopped where it is (holdStill), in a Screenshot of the page's version (notes/Screenshot.jsx), whose overlay opens
  // at once, its anchor the content's (content.js screenshotAnchor), its picture the content's own capture when it has
  // one (content.js capture: a picture's, from the server's exact pixels), else each panel's
  function screenshot(clips) {
    const shown = sources.flatMap((source, index) => {
      const h = hosts.current[index];
      const [from, to] = index < 2 ? clips[index] : [0, 1];
      const label = `${LABELS[index]} · ${source.asset === slug ? "" : `${assetName(source.asset)} `}v${source.version}`;
      return h?.panel && !h.stopped && to > from ? [{ h, source, label, clip: [from, to] }] : [];
    });
    if (!shown.length) {
      toast(words.empty);
      return;
    }
    v.holdStill();
    shotRestored.current = true;
    const key = noteDraftKey(slug, version.number, "screenshot", newId());
    const { box } = shown[0].h;
    const anchor = (camera, image, places) =>
      content.screenshotAnchor({
        camera,
        view: shown[0].h,
        state: viewRef.current,
        image,
        panels: shown.map(({ h, source, label }, i) => ({ view: h, source, label, place: places?.[i] })),
      });
    const page = { asset: slug, version: version.number };
    const capture = content.capture && (() => content.capture(shown.map(({ h, source, label }) => ({ view: h, source, label })), viewRef.current));
    setShot({ key, picture: takeScreenshot(key, { shown, size: [box.clientWidth, box.clientHeight], page, anchor, capture }) });
  }

  // the pin of a hit at (x, y) on the panel of that index in a Screenshot's anchor (its CSS pixels then), {pin, member?}
  // (member: the lineup member it is on, content.js screenshotMember): on the panel that shows that source now, while
  // the camera and the panel's size are the Screenshot's; else null, off the content
  function hitShot(anchor, index, x, y) {
    const { asset, version: n, role } = anchor.screenshot.panels[index];
    const h = hosts.current[sources.findIndex((s, i) => s.asset === asset && s.version === n && hosts.current[i]?.role === role)];
    const [width, height] = anchor.view.size;
    const same = h?.panel && !h.stopped && Math.abs(h.box.clientWidth - width) <= 1 && Math.abs(h.box.clientHeight - height) <= 1;
    const hit = same && rig?.current && atNoteView(anchor, rig.current.get()) ? content.hit(h, x, y) : null;
    const pin = hit && content.screenshotPin(hit, { view: h });
    if (!pin) return null;
    const member = content.screenshotMember?.(hit);
    return { pin, ...(member !== undefined && { member }) };
  }

  // Go to this note's view: the camera of the note on `index`'s panel, and the content's part (its view's settings, its
  // file on that panel); without a rig, the content's part alone
  function goToNote(thread, index) {
    const { camera } = thread.anchor;
    if (rig && (!camera || !rig.current)) return;
    const { patch = {}, anew = false } = v.goToOwn(thread.anchor, index) ?? {};
    if (Object.keys(patch).length) v.onView(patch);
    if (anew) v.again();
    if (rig) v.setCamera(camera);
  }

  // Go to view from Conversation (Asset.jsx goTo): the note beside the viewer, on the panel of its version (A for a
  // note carried over from another), at its view; taken once
  useEffect(() => {
    if (!notesOn || !goTo || goneTo.has(goTo) || !pool) return;
    const thread = threads.find((t) => t.id === goTo.id);
    if (!thread) return;
    goneTo.add(goTo);
    const index = Math.max(
      0,
      sources.findIndex((s) => s.asset === thread.asset && s.version === thread.version),
    );
    putBeside({ thread: thread.id, panel: index });
    goToNote(thread, index);
    // goToNote reads the view as it is now
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [notesOn, goTo, pool, threads]);

  // a mark drawn on the composer's panel joins its draft
  const addMark = (shape) => {
    const draft = api.drafts.peek(beside.draft);
    if (draft) api.drafts.put(beside.draft, { ...draft, data: { ...draft.data, shapes: [...(draft.data?.shapes ?? []), shape] } });
  };

  return {
    words,
    pinMode,
    setPinMode,
    everyNote,
    setEveryNote,
    beside,
    putBeside,
    tool,
    setTool,
    drawing,
    preview,
    atView: atViewNow,
    pins,
    noteGroups,
    besideDraft,
    besideThread,
    besideList,
    shownMarks,
    shot,
    setShot,
    pinAtPoint,
    pinAt,
    noteAt,
    screenshot,
    hitShot,
    goToNote,
    addMark,
    // a note sent: the panels' threads are read again, and it shows beside the viewer on the panel of that index
    sent(thread, panel) {
      setSent((n) => n + 1);
      putBeside({ thread: thread.id, panel });
    },
  };
}
