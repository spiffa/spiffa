import { Component, Suspense, useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { Alert, Button, Drawer, Skeleton, Tabs, toast, useOverlayState } from "@heroui/react";
import { CodeCompare, LayoutSideContentLeft, Tray, TriangleExclamation } from "@gravity-ui/icons";
import Chrome, { Banners, LiveAlert } from "./Chrome.jsx";
import AssetHeading from "./AssetHeading.jsx";
import { LoadingPage, Missing, PanelSkeleton, TabsSkeleton } from "./AssetStates.jsx";
import SidePanel, { CodePanel } from "./SidePanel.jsx";
import FilesPanel from "./FilesPanel.jsx";
import { AddFilesDialog, DropZone, dropLabel } from "./Drop.jsx";
import Linked, { linkedOf } from "./Linked.jsx";
import Entry from "./Entry.jsx";
import { CompareAlert, CompareChip, ComparePopover, fromLabel, VersionsPopover, VsAlert, vsLabel } from "./Compare.jsx";
import VersionPicker from "./VersionPicker.jsx";
import Verdict, { ArchiveControl, VerdictLoading } from "./Verdict.jsx";
import { AlertActions, Count, refocus, reveal, StateCard, useMedia } from "./ui.jsx";
import { Actions, DeleteDialog, threadOf } from "./Thread.jsx";
import Conversation, { historyOf } from "./Conversation.jsx";
import Commits from "./Commits.jsx";
import Files, { useViewed } from "./Files.jsx";
import { fileOf, fileParam, placesNotes, urlFile, viewFor } from "./views/index.js";
import { useLive } from "./live.js";
import { linkHandles } from "./links.js";
import { assetName } from "./project.js";
import { api, askDecision, assetUrl, attachmentInputs, markReference, mediaOf, NAME, navigate, relativeTime, short, unmarkReference } from "./api.js";
import { keepsDecisions } from "./entry.js";
import { parseDiff } from "./diff.js";
import { addressCmp, compareWords, onAddressWritten, PANEL_KINDS_OF, panelSource, parseSource, parseVs, vsParam } from "./viewer/compare.js";

// The asset page (ui-spec.md section 4): /a/<slug>[/v/<n>], any kind. A code review keeps Spiffa's pull request page:
// its stack item in the hash (#<item + 1>) and a comparison in the query (?from=<vK or commit>[&to=]); any other kind
// compares in the query too (?vs=<n> or ?vs=<slug>@<n>). A thread is #t-<the first 8 characters of its id>.

// A view's chunk that did not load (views/index.js), as when Spiffa was updated while this page was open: a reload takes
// the new build.
class ViewFailed extends Component {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    if (!this.state.failed) return this.props.children;
    return (
      <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't load the viewer" description="Spiffa may have been updated since this page opened.">
        <Button size="sm" onPress={() => window.location.reload()}>
          Reload
        </Button>
      </StateCard>
    );
  }
}

const TAB_KEY = "spiffa:tab";
// events this close together reload the page's data once
const RELOAD_AFTER = 150;
const RETRY_DRAFTS = 4000;
// how long a thread's address waits for its thread to be drawn
const THREAD_WAIT = 10000;

const hashItem = () => {
  const m = location.hash.match(/^#(\d+)$/);
  return m ? Math.max(0, Number(m[1]) - 1) : null;
};
const hashThread = () => location.hash.match(/^#t-([0-9a-f]{4,})$/)?.[1] ?? null;
function urlCompare() {
  const q = new URLSearchParams(location.search);
  return q.get("from") ? { from: q.get("from"), to: q.get("to") } : null;
}
const compareKeyOf = (cmp) => (cmp ? `${cmp.from}..${cmp.to ?? ""}` : "");
// ?vs=<n> is another version of this asset, ?vs=<slug>@<n> a version of another asset; on a model a version of a model
// or an image compared, and on a scene a scene's, is the viewer's panel B, p2=<slug>~<n>~<role>~<profile>
// (viewer/compare.js), which takes vs's place (`panel`)
function urlVs(slug) {
  const q = new URLSearchParams(location.search);
  const p2 = Number(q.get("panels")) >= 2 && parseSource(q.get("p2"));
  if (p2) return { slug: p2.asset, n: p2.version, panel: true };
  const vs = q.get("vs");
  if (!vs) return null;
  const read = parseVs(vs);
  return read ? { slug: read.asset ?? slug, n: read.version } : { slug: vs, n: 0 };
}

// the version a page without /v/<n> shows: the newest that is not a draft, else the newest draft; 0 for none
const newestOf = (asset) => asset.latest?.number ?? asset.versions[0]?.number ?? 0;

// The asset's threads (a code review's: one item's). A thread keeps its object while it is unchanged, so memoised
// threads and files skip re-rendering when a live update changes something else.
function useThreads(list, item, isCode) {
  const cache = useRef(new Map());
  return useMemo(() => {
    if (!list) return [];
    return list
      .map((t) => {
        const sig = JSON.stringify(t);
        const cached = cache.current.get(t.id);
        if (cached && cached.sig === sig) return cached.thread;
        const thread = threadOf(t);
        cache.current.set(t.id, { sig, thread });
        return thread;
      })
      .filter((t) => !isCode || t.item === item);
  }, [list, item, isCode]);
}

// `sha` is the commit the server took the diff at; new threads on it name that commit.
// In a comparison `from` and `to` are the URL's, so the drawn diff is matched to the URL.
function drawnOf(n, i, cmp, res) {
  return { n, item: i, from: cmp?.from ?? null, to: cmp?.to ?? null, sha: res.sha, files: parseDiff(res.diff, res.tooBig), commits: res.commits, ancestor: res.ancestor };
}

// below 640 px the pairs and the note fold into Details
const WIDE = "(min-width: 40rem)";

// keeps the earlier object while the JSON is the same, so an unchanged answer draws nothing anew
const same = (prev, next) => (prev && JSON.stringify(prev) === JSON.stringify(next) ? prev : next);

export default function Asset({ slug, version }) {
  const [asset, setAsset] = useState(null);
  const [loadError, setLoadError] = useState(null);
  // the version shown without /v/<n>: the newest when the page loaded, until the reader asks for a newer one;
  // none (null or 0) while the asset has no version, so its first version shows as it comes
  const [followed, setFollowed] = useState(null);
  const [detail, setDetail] = useState(null);
  const [detailError, setDetailError] = useState(null);
  const [threadList, setThreadList] = useState(null);
  // the asset's decisions in assets.json, null while there are none to read
  const [decisions, setDecisions] = useState(null);
  // a code review's every version with the head it saw of each item, newest first
  const [codeVersions, setCodeVersions] = useState([]);
  const [wanted, setWanted] = useState(() => hashItem() ?? 0);
  // the thread an address names (#t-<id8>), until it is found; then that thread, until it is brought into view
  const [threadHash, setThreadHash] = useState(hashThread);
  const [revealing, setRevealing] = useState(null);
  const [compare, setCompare] = useState(urlCompare);
  const [vsRead, setVs] = useState(() => urlVs(slug));
  // the file ?file=<role>:<name> opens in Review, in the view of what it is (views/index.js)
  const [fileKey, setFileKey] = useState(urlFile);
  // a linked asset whose newest version is being read, to compare with it
  const [vsPending, setVsPending] = useState(null);
  const [other, setOther] = useState(null);
  // an address with ?file= opens Review
  const [tabState, setTabState] = useState(() => (urlFile() ? "review" : sessionStorage.getItem(TAB_KEY)));
  const [showDrafts, setShowDrafts] = useState(false);
  const [diff, setDiff] = useState(null);
  // composers with a draft on the asset open again after a reload, so no draft is hidden
  const [open, setOpen] = useState(() => new Set());
  const [draftsFailed, setDraftsFailed] = useState(false);
  // the versions that hold the owner's unsent general or line comments, which the version picker marks
  const draftVersions = useSyncExternalStore(api.drafts.subscribe, () => api.drafts.versions(slug));
  // the compare mode the Review tab's viewer wrote into the address, which the comparison Alert names
  const cmp = useSyncExternalStore(onAddressWritten, addressCmp);
  const [pendingDelete, setPendingDelete] = useState(null);
  const [focus, setFocus] = useState(null);
  const [jump, setJump] = useState(null);
  // a model note whose view Go to view asked for, for the viewer: {id}, a new object for each ask
  const [goTo, setGoTo] = useState(null);
  const [currentFile, setCurrentFile] = useState(null);
  const [alertInView, setAlertInView] = useState(true);
  // the files the owner dropped or picked for the next version; null while the dialog is closed
  const [adding, setAdding] = useState(null);
  const panel = useOverlayState();
  const wide = useMedia(WIDE);
  // the composer the user just opened, the only one that takes focus when it mounts
  const opened = useRef(null);
  const openRef = useRef(open);
  openRef.current = open;
  const diffRequest = useRef(0);
  const compareRequest = useRef(0);
  // the last pick to compare another kind with, so only it applies (U9)
  const vsRequest = useRef(0);
  // the version on screen, the last version read asked for, and the newest one whose answer was taken
  const shownN = useRef(0);
  const versionRequest = useRef(0);
  const versionAnswered = useRef(0);
  // the comparison the popover already loaded, so the effect below does not fetch it again
  const preloaded = useRef(null);
  const reload = useRef(null);
  // how many times a live refresh followed news of the asset's derived files (a derivative.done or .failed event, or a
  // resync, which may have missed one): what the page reads of them that the version does not hold, as a model's stats,
  // is read again when it grows, since an unchanged version keeps its object (`same`)
  const [derived, setDerived] = useState(0);
  const derivedHeard = useRef(false);

  const n = version ?? followed ?? 0;
  shownN.current = n;
  // the version compared: a model's panel B on the version on screen is no comparison
  const vs = vsRead && !(vsRead.panel && vsRead.slug === slug && vsRead.n === n) ? vsRead : null;
  const isCode = asset?.kind === "code";
  const shown = detail?.number === n ? detail : null;
  // the view of the Review tab: the asset kind's, or that of the file ?file= opens (views/index.js), and the kinds of
  // version it shows as its panel B (viewer/compare.js), null for a view without panels or whose panels compare.js
  // does not list yet: that view compares beside it (?vs=)
  const view = asset && viewFor(asset, fileOf(shown, fileKey));
  const panelKinds = (view?.panels && PANEL_KINDS_OF[view.kind]) || null;
  const items = isCode && shown ? shown.commits : [];
  const index = Math.max(0, Math.min(wanted, items.length - 1));
  const item = items[index];
  const threads = useThreads(threadList, index, isCode);
  const compareKey = compareKeyOf(compare);
  const drawn =
    diff && diff.n === n && diff.item === index && diff.from === (compare?.from ?? null) && diff.to === (compare?.to ?? null) ? diff : null;
  const [viewed, onViewed] = useViewed(slug, index, drawn?.files);
  const tabs = isCode ? ["conversation", "commits", "files"] : ["conversation", "review"];
  const tab = tabs.includes(tabState) ? tabState : tabs.at(-1);
  // the item's head in each version, newest first, which Compare lists
  const heads = useMemo(
    () => codeVersions.flatMap((v) => (v.commits[index] ? [{ version: v.version, sha: v.commits[index].headSha, seen: v.commits[index].seen }] : [])),
    [codeVersions, index],
  );

  const loadAsset = useCallback(async () => {
    const next = await api("GET", `/api/assets/${slug}`);
    if (next.slug !== slug) {
      // a slug the asset had before a rename (ui-spec.md section 3): its address takes the slug now, its version, query
      // and hash kept, and App draws the page anew
      const rest = location.pathname.slice(assetUrl(slug).length);
      history.replaceState(null, "", `${assetUrl(next.slug)}${rest}${location.search}${location.hash}`);
      dispatchEvent(new PopStateEvent("popstate"));
      return next;
    }
    // the projects of the assets its links name, before any view asks for one of them (api.js inProject)
    linkHandles(slug, next.links);
    setAsset((prev) => same(prev, next));
    setFollowed((f) => f || newestOf(next));
    return next;
  }, [slug]);
  useEffect(() => () => linkHandles(null, []), [slug]);
  // A model's threads come with their placement on the version on screen (?on=), which a thread's Outdated Chip and
  // its pin on the model show; an answer older than one already taken is dropped.
  const threadsOn = useRef(0);
  const threadsRequest = useRef(0);
  const threadsAnswered = useRef(0);
  const loadThreads = useCallback(async () => {
    const r = ++threadsRequest.current;
    const on = threadsOn.current;
    const next = await api("GET", `/api/assets/${slug}/-/threads${on ? `?on=${on}` : ""}`);
    if (r < threadsAnswered.current) return;
    threadsAnswered.current = r;
    setThreadList((prev) => same(prev, next));
  }, [slug]);
  // An answer is dropped when its version is no longer the one on screen, or when a later read of it already
  // answered (U9); a read still on its way never holds back an answer for the version on screen.
  const loadVersion = useCallback(
    async (k) => {
      const r = ++versionRequest.current;
      const stale = () => k !== shownN.current || r < versionAnswered.current;
      try {
        const next = await api("GET", `/api/assets/${slug}/-/versions/${k}`);
        if (stale()) return;
        versionAnswered.current = r;
        setDetail((prev) => same(prev, next));
        setDetailError(null);
      } catch (e) {
        if (!stale()) setDetailError({ n: k, error: e });
      }
    },
    [slug],
  );
  // a log that cannot be read keeps what is drawn
  const loadDecisions = useCallback(
    async (a) => {
      if (!keepsDecisions(a)) return;
      const log = await api("GET", `/api/assets/${slug}/-/decisions`);
      setDecisions((prev) => same(prev, log.decisions));
    },
    [slug],
  );
  const loadCodeVersions = useCallback(async () => {
    const next = await api("GET", `/api/assets/${slug}/-/commits`);
    setCodeVersions((prev) => same(prev, next));
  }, [slug]);

  // everything on screen read again, as after a live event; a failure keeps what is drawn, and the next event retries
  const refreshRef = useRef(null);
  refreshRef.current = () => {
    loadAsset()
      .then((a) => (a.kind === "code" ? loadCodeVersions() : loadDecisions(a)))
      .catch(() => {});
    if (n) loadVersion(n);
    loadThreads().catch(() => {});
    // a draft whose comment was sent in another tab or on another device goes, and its composer closes
    api.drafts.follow(slug).then(
      (gone) => gone.length && setOpen((s) => new Set([...s].filter((key) => !gone.includes(key)))),
      () => {},
    );
    if (derivedHeard.current) {
      derivedHeard.current = false;
      setDerived((count) => count + 1);
    }
  };
  // an asset that is not there has no events to follow
  const { state: liveState } = useLive(loadError?.status === 404 ? null : { asset: slug }, (e) => {
    if (e.type === "resync" || e.type.startsWith("derivative.")) derivedHeard.current = true;
    reload.current ??= setTimeout(() => {
      reload.current = null;
      refreshRef.current();
    }, RELOAD_AFTER);
  });
  useEffect(() => () => clearTimeout(reload.current), []);

  const firstLoad = useCallback(() => {
    loadAsset().then((a) => (a.kind === "code" ? loadCodeVersions() : loadDecisions(a)).catch(() => {}), setLoadError);
    loadThreads().catch(setLoadError);
  }, [loadAsset, loadThreads, loadCodeVersions, loadDecisions]);

  useEffect(() => {
    firstLoad();
    // Back, Forward and a hash typed by hand change the item or the comparison; the version comes from App
    const onUrl = () => {
      vsRequest.current += 1;
      setVsPending(null);
      setWanted((w) => hashItem() ?? w);
      setThreadHash(hashThread());
      const next = urlCompare();
      setCompare((c) => (compareKeyOf(c) === compareKeyOf(next) ? c : next));
      setVs(urlVs(slug));
      setFileKey(urlFile());
      panel.close();
    };
    window.addEventListener("hashchange", onUrl);
    window.addEventListener("popstate", onUrl);
    return () => {
      window.removeEventListener("hashchange", onUrl);
      window.removeEventListener("popstate", onUrl);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [firstLoad]);

  // the drafts on the asset open their composers again; a failed read is tried again, quietly (U11)
  useEffect(() => {
    let live = true;
    let timer;
    const read = () =>
      api.drafts.get(slug).then(
        (drafts) => {
          if (!live) return;
          setDraftsFailed(false);
          setOpen((s) => new Set([...s, ...drafts.map((d) => d.key).filter((k) => /^(new|reply|edit|decide):/.test(k))]));
        },
        () => {
          if (!live) return;
          setDraftsFailed(true);
          timer = setTimeout(read, RETRY_DRAFTS);
        },
      );
    read();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [slug]);

  useEffect(() => {
    if (n) loadVersion(n);
  }, [n, loadVersion]);

  // the threads again, placed on the version now on screen, on a kind with a view of its own
  const placed = placesNotes(asset);
  useEffect(() => {
    threadsOn.current = placed ? n : 0;
    if (placed && n) loadThreads().catch(() => {});
  }, [placed, n, loadThreads]);

  // the version compared with this one, for Review, and when it is another asset's, that asset's newest version, so
  // Compare marks a link to its newest as the one compared, and its kind, so a model shows a model's or an image's
  // version in its viewer and another kind's beside it (a failed read of that asset leaves it unmarked, beside the
  // model)
  const vsKey = vs ? `${vs.slug}@${vs.n}` : "";
  useEffect(() => {
    if (!vs) return undefined;
    let live = true;
    setOther(null);
    Promise.all([
      api("GET", `/api/assets/${vs.slug}/-/versions/${vs.n}`),
      vs.slug === slug ? null : api("GET", `/api/assets/${vs.slug}`).catch(() => null),
    ]).then(
      ([v, of]) => live && setOther({ key: vsKey, version: v, newest: of && newestOf(of), kind: of?.kind ?? null }),
      (e) => live && setOther({ key: vsKey, error: e.message }),
    );
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [vsKey]);

  const fetchDiff = useCallback(
    (i, cmp) => {
      const q = new URLSearchParams({ item: i });
      if (cmp) q.set("from", cmp.from);
      if (cmp?.to) q.set("to", cmp.to);
      return api("GET", `/api/assets/${slug}/-/versions/${n}/diff?${q}`);
    },
    [slug, n],
  );

  // one loader for the PR and the comparison; the request counter drops answers that came too late
  const loadDiff = useCallback(
    async (i, cmp) => {
      const k = ++diffRequest.current;
      setDiff({ n, item: i, from: cmp?.from ?? null, to: cmp?.to ?? null, loading: true });
      try {
        const res = await fetchDiff(i, cmp);
        if (k === diffRequest.current) setDiff(drawnOf(n, i, cmp, res));
      } catch (e) {
        if (k === diffRequest.current) setDiff({ n, item: i, from: cmp?.from ?? null, to: cmp?.to ?? null, error: e.message });
      }
    },
    [fetchDiff, n],
  );

  const setTab = useCallback((t) => {
    sessionStorage.setItem(TAB_KEY, t);
    setTabState(t);
  }, []);

  // the diff is drawn once per version, stack item and comparison
  const codeReady = isCode && items.length > 0;
  useEffect(() => {
    if (!codeReady) return;
    window.scrollTo(0, 0);
    setFocus(null);
    if (preloaded.current === `${n}:${index}:${compareKey}`) preloaded.current = null;
    else loadDiff(index, compare);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [codeReady, n, index, compareKey, loadDiff]);

  // A thread's address opens Conversation, on its item, and brings the thread into view, once: when the version on
  // screen is drawn, and a code review's diff of the item too, since line threads take the diff's order then. It
  // waits up to THREAD_WAIT for those and for the thread's article; the address keeps the link for a reload.
  useEffect(() => {
    if (!threadHash || !threadList || !asset) return;
    setThreadHash(null);
    const t = threadList.find((x) => x.id.startsWith(threadHash));
    if (!t) return;
    if (asset.kind === "code") setWanted(threadOf(t).item);
    setTab("conversation");
    setRevealing({ id: t.id, until: performance.now() + THREAD_WAIT });
  }, [threadHash, threadList, asset, setTab]);
  const threadDrawn = Boolean(shown) && (!isCode || (items.length > 0 && Boolean(drawn) && !drawn.loading));
  useEffect(() => {
    if (!revealing || !threadDrawn) return;
    setRevealing(null);
    const left = revealing.until - performance.now();
    if (left > 0) reveal(() => document.querySelector(`article[data-thread="${revealing.id}"]`), left);
  }, [revealing, threadDrawn]);

  useEffect(() => {
    if (!asset) return;
    const since = compare ? `Since ${fromLabel(compare.from)}` : vs ? `With ${vsLabel(slug, vs)}` : null;
    document.title = [since, isCode && items.length > 1 && item?.name, n ? `${asset.name} v${n}` : asset.name, NAME].filter(Boolean).join(" · ");
  }, [asset, n, isCode, items.length, item, compare, vs, slug]);

  const actions = useMemo(() => {
    const close = (key) => {
      api.drafts.remove(key);
      setOpen((s) => {
        const next = new Set(s);
        next.delete(key);
        return next;
      });
    };
    // a write that worked is not undone by a failed read; the live update catches up. The composer that sent it
    // closes itself, while its text is still what it sent
    const after = () => loadThreads().catch(() => {});
    return {
      at: { asset: slug, version: n },
      open: (key) => {
        if (!openRef.current.has(key)) opened.current = key;
        setOpen((s) => new Set(s).add(key));
      },
      // true once, for the composer the user opened; a composer drawn again (another item, a new diff) stays unfocused
      takeFocus: (key) => {
        if (opened.current !== key) return false;
        opened.current = null;
        return true;
      },
      close,
      // `files` are the comment's attached files, as a draft keeps them; `on` puts the thread elsewhere than the version
      // on screen ({asset, version}: a pin in a compare panel's), with the file's role and the root comment's data, and
      // the draft it was written in (api.drafts.onServer), which goes with it.
      // Answers the thread.
      newThread: async (anchor, body, clientId, files, on = {}) => {
        const { asset: where = slug, version: at = n, fileRole, data, draft } = on;
        const thread = await api("POST", `/api/assets/${where}/-/threads`, {
          version: at,
          fileRole,
          anchor,
          body,
          clientId,
          data,
          attachments: attachmentInputs(files),
          draft,
        });
        await after();
        return thread;
      },
      // the owner's Make a decision, with an optional line for the agent
      decide: async (thread, body, clientId, draft) => {
        await askDecision(thread, body, clientId, draft);
        await after();
      },
      // a thread's picture marked as a reference (marked true) or unmarked; a refusal is a toast with the server's words
      reference: async (thread, hash, marked) => {
        try {
          await (marked ? markReference(thread, hash) : unmarkReference(thread, hash));
          await after();
        } catch (e) {
          toast.danger(marked ? "Couldn't mark the picture as a reference" : "Couldn't unmark the reference", { description: e.message, timeout: 10000 });
        }
      },
      reply: async (thread, body, clientId, files, draft) => {
        await api("POST", `/api/threads/${thread}/comments`, { body, clientId, attachments: attachmentInputs(files), draft });
        await after();
      },
      edit: async (comment, body) => {
        await api("PATCH", `/api/comments/${comment}`, { body });
        await after();
      },
      remove: async (comment) => {
        await api("DELETE", `/api/comments/${comment}`);
        await after();
      },
      resolve: async (thread, resolved) => {
        try {
          await api("PATCH", `/api/threads/${thread.id}`, { resolved });
          await after();
        } catch (e) {
          toast.danger(resolved ? "Couldn't resolve the conversation" : "Couldn't reopen the conversation", { description: e.message, timeout: 10000 });
        }
      },
      // a model's or a scene's note's view: Review, with the viewer at the note's camera and view settings
      goToView: (thread) => {
        setTab("review");
        setGoTo({ id: thread.id });
      },
      askDelete: setPendingDelete,
      jumpTo: (file, side, line) => {
        setTab("files");
        setFocus({ file, side, line });
      },
    };
  }, [slug, n, loadThreads, setTab]);

  // Another pull request of the stack: its own diff, without this one's comparison.
  // The URL changes without a reload, so open composers and drafts stay.
  const onItem = useCallback((i) => {
    history.pushState(null, "", `${location.pathname}#${i + 1}`);
    setCompare(null);
    setWanted(i);
  }, []);

  const onFile = useCallback(
    (key) => {
      setTab("files");
      setJump({ key });
    },
    [setTab],
  );
  const onJumped = useCallback(() => setJump(null), []);
  // a picture, a text, a video or a sound file opened in Review in the view of what it is (?file=<role>:<name>), keeping
  // the address's other keys but a comparison's, which belong to the view it leaves. navigate() tells every listener of
  // the address: this page reads ?file= again, and a viewer already on screen shows the file it names now
  const onOpenFile = useCallback(
    (key) => {
      const q = new URLSearchParams(location.search);
      for (const k of ["vs", "panels", "cmp", "p1", "p2", "p3", "p4"]) q.delete(k);
      q.set("file", key);
      navigate(`${location.pathname}?${q}${location.hash}`);
      setTab("review");
    },
    [setTab],
  );
  // a file picked in the side panel's Files, shown in Review (ui-spec.md section 14): a picture, a text, a video or a
  // sound in the viewer of what it is (?file=); a model's model file in the 3D viewer, a level as that level and any
  // other file alone (role=, Auto and As in the game off), leaving a file opened apart with its comparison; anything
  // else's card in Basic's list
  const onAssetFile = useCallback(
    (file) => {
      const media = mediaOf(file.mime);
      const shown = !file.missing && !file.purged;
      if (shown && ["image", "text", "video", "audio"].includes(media)) return onOpenFile(fileParam(file));
      setTab("review");
      if (shown && asset?.kind === "model" && media === "model") {
        const q = new URLSearchParams(location.search);
        if (q.has("file")) for (const k of ["file", "vs", "panels", "cmp", "p1", "p2", "p3", "p4"]) q.delete(k);
        q.set("role", file.role);
        q.delete("lod");
        navigate(`${location.pathname}?${q}${location.hash}`);
        return;
      }
      reveal(() => document.getElementById(`file-${file.id}`));
    },
    [asset?.kind, onOpenFile, setTab],
  );

  // another version: its own address, keeping the stack item and dropping a comparison
  const onVersion = (k) => navigate(`${assetUrl(slug, k)}${hashItem() !== null ? location.hash : ""}`);
  const onFollow = () => {
    setFollowed(newestOf(asset));
    // the banner goes away with its button, so focus moves to the asset's title
    document.getElementById("asset-title").focus();
  };

  // The popover's submit: a commit that does not exist throws back into its field. The answer is dropped
  // when the popover closed or another diff was asked for meanwhile (another item, a new diff), so items never mix.
  const onCompare = async (from) => {
    const k = ++compareRequest.current;
    const d = diffRequest.current;
    const stale = () => k !== compareRequest.current || d !== diffRequest.current;
    const res = await fetchDiff(index, { from, to: null }).catch((e) => {
      if (!stale()) throw e;
    });
    if (stale()) return false;
    // an earlier version stays as it was named; a commit is kept by its full id
    const next = { from: /^v\d+$/.test(from) ? from : res.from, to: null };
    diffRequest.current += 1;
    setDiff(drawnOf(n, index, next, res));
    if (compareKeyOf(next) === compareKey) return true;
    preloaded.current = `${n}:${index}:${compareKeyOf(next)}`;
    history.pushState(null, "", `${location.pathname}?from=${next.from}${location.hash}`);
    setCompare(next);
    // the Compare button goes away with the popover, so focus moves to the Alert's Change, which replaces it
    if (!compare) refocus(() => document.querySelector("[data-compare-change]"));
    return true;
  };
  const onCompareCancel = () => {
    compareRequest.current += 1;
  };
  const leaveCompare = () => {
    history.pushState(null, "", location.pathname + location.hash);
    setCompare(null);
    // the button goes away with the comparison, so focus moves to the asset's title
    document.getElementById("asset-title").focus();
  };

  // Another kind compared with a version of this asset or of a linked one (n 0: its newest, which the page reads
  // first, showing the Alert at once while it does; a model or a scene reads a linked asset's kind too). Only the last
  // pick applies: an earlier pick's late answer is dropped, so it never replaces a later one nor adds to the history
  // (U9).
  const compareWith = async ({ slug: with_, n: k }) => {
    const r = ++vsRequest.current;
    const before = vs || vsPending;
    let target = k;
    let kind = with_ === slug ? asset.kind : null;
    if (!target || (panelKinds && !kind)) {
      setVsPending(with_);
      if (!before) refocus(() => document.querySelector("[data-compare-change]"));
      try {
        const of = await api("GET", `/api/assets/${with_}`);
        target ||= newestOf(of);
        kind = of.kind;
      } catch (e) {
        if (r !== vsRequest.current) return;
        setVsPending(null);
        toast.danger("Couldn't compare", { description: e.message, timeout: 10000 });
        return;
      }
      if (r !== vsRequest.current) return;
    }
    const next = { slug: with_, n: target };
    if (panelKinds) {
      // the version is the viewer's panel B, beside the version on screen in panel A, at the source compare.js
      // panelSource names for the view and the kind (a picture's names its file); one it does not show as a panel
      // shows beside the viewer (Model.jsx, Scene.jsx), at vs; the view's other keys stay
      const q = new URLSearchParams(location.search);
      let source;
      try {
        source = await panelSource({ view: view.kind, asset: with_, version: target, kind, role: q.get("role") }, (a, k) =>
          api("GET", `/api/assets/${a}/-/versions/${k}`),
        );
      } catch (e) {
        if (r !== vsRequest.current) return;
        setVsPending(null);
        toast.danger("Couldn't compare", { description: e.message, timeout: 10000 });
        return;
      }
      if (r !== vsRequest.current) return;
      setVsPending(null);
      for (const key of ["vs", "panels", "cmp", "p1", "p2", "p3", "p4"]) q.delete(key);
      if (source) {
        q.set("panels", "2");
        q.set("p2", source);
        next.panel = true;
      } else {
        q.set("vs", vsParam(slug, next.slug, next.n));
      }
      history.pushState(null, "", `${location.pathname}?${q}${location.hash}`);
    } else {
      setVsPending(null);
      // the file opened with ?file= stays open
      const file = fileKey ? `&file=${encodeURIComponent(fileKey)}` : "";
      history.pushState(null, "", `${location.pathname}?vs=${vsParam(slug, next.slug, next.n)}${file}${location.hash}`);
    }
    setVs(next);
    setTab("review");
    if (!before) refocus(() => document.querySelector("[data-compare-change]"));
  };
  // the viewer wrote its panels into the address: the comparison as it names it now
  const readVs = useCallback(() => setVs((old) => same(old, urlVs(slug))), [slug]);
  const leaveVs = () => {
    vsRequest.current += 1;
    setVsPending(null);
    // a view with panels keeps its view, back to one panel; the file opened with ?file= stays open
    const q = new URLSearchParams(panelKinds ? location.search : fileKey ? { file: fileKey } : "");
    for (const key of ["vs", "panels", "cmp", "p1", "p2", "p3", "p4"]) q.delete(key);
    history.pushState(null, "", `${location.pathname}${q.size ? `?${q}` : ""}${location.hash}`);
    setVs(null);
    document.getElementById("asset-title").focus();
  };

  if (loadError) {
    const missing = loadError.status === 404;
    return (
      <Missing
        title={missing ? "Asset not found" : "Couldn't load the asset"}
        description={missing ? `There is no asset ${slug}.` : loadError.message}
        onRetry={
          !missing &&
          (() => {
            setLoadError(null);
            firstLoad();
          })
        }
      />
    );
  }
  if (!asset || threadList === null) return <LoadingPage />;
  if (detailError?.n === n && !shown) {
    const missing = detailError.error.status === 404;
    return (
      <Missing
        title={missing ? "Version not found" : "Couldn't load the version"}
        description={missing ? `${asset.name} has no v${n}.` : detailError.error.message}
        back={missing && { href: assetUrl(slug), label: asset.name }}
        onRetry={!missing && (() => loadVersion(n))}
      />
    );
  }
  // another version on its way: the header, the side panel's frame, the drawer and the open composers' state stay,
  // and only what is the version's waits for it
  const loading = n > 0 && !shown;

  const links = linkedOf(slug, asset.links);
  const withDrafts = new Set(draftVersions.split(" ").filter(Boolean).map(Number));
  const brief = asset.versions.find((v) => v.number === n);
  const newest = newestOf(asset);
  const banners = [];
  if (version === null && n && newest > n) {
    const moved = isCode && codeVersions.find((v) => v.version === newest)?.commits[index];
    const latest = asset.latest;
    banners.push(
      <Alert key="newer" status="accent" className="flex-wrap">
        <Alert.Indicator />
        <Alert.Content className="basis-0">
          <Alert.Title>{`v${newest} is the newest version`}</Alert.Title>
          <Alert.Description>
            {moved
              ? `${moved.name} moved to ${short(moved.headSha)}.`
              : `Published${latest?.author ? ` by ${latest.author}` : ""} ${relativeTime(latest?.created ?? asset.updated)}.`}
          </Alert.Description>
        </Alert.Content>
        <AlertActions>
          <Button size="sm" onPress={onFollow}>
            {`Show v${newest}`}
          </Button>
        </AlertActions>
      </Alert>,
    );
  }
  if (liveState !== "live") banners.push(<LiveAlert key="offline" state={liveState} />);

  const openByItem = items.map((_, i) => (threadList ?? []).filter((t) => t.status === "open" && threadOf(t).item === i).length);
  // a comparison that ends before the head can't take comments: they go on the head's lines
  const pinned = Boolean(compare?.to && drawn?.sha && !item?.headSha.startsWith(drawn.sha));
  const general = {
    key: `general:${slug}/${n}`,
    where: { asset: slug, version: n, anchor: isCode ? { kind: "code", item: index } : null },
  };
  const vsName = vs && vsLabel(slug, vs);
  const otherSide =
    vs && other?.key === vsKey
      ? { label: other.version ? `${vsName} · ${relativeTime(other.version.created)}` : vsName, version: other.version, error: other.error }
      : vs && { label: vsName };
  // on a model or a scene, another asset's version at vs: beside the viewer unless it is of a kind the viewer takes as
  // its panel B (p2) once Asset knows its kind (a model's or an image's on a model, a scene's on a scene)
  const besideViewer =
    panelKinds &&
    vs &&
    !vs.panel &&
    vs.slug !== slug &&
    (other?.key === vsKey ? (!panelKinds.includes(other.kind) ? otherSide : null) : { waiting: true });

  const sidePanel = (close) =>
    loading ? (
      <PanelSkeleton />
    ) : isCode ? (
      <CodePanel
        items={items}
        index={index}
        openByItem={openByItem}
        // listed while the diff loads (null) or is drawn; nothing to list for a failed diff
        files={drawn?.error ? undefined : (drawn?.files ?? null)}
        viewed={viewed}
        currentFile={tab === "files" ? currentFile : null}
        onItem={(i) => {
          close();
          onItem(i);
        }}
        onFile={(k) => {
          close();
          onFile(k);
        }}
      />
    ) : (
      <>
        {shown && (
          <>
            <FilesPanel
              slug={slug}
              asset={asset}
              version={shown}
              onFile={(file) => {
                close();
                onAssetFile(file);
              }}
              onOpen={(key) => {
                close();
                onOpenFile(key);
              }}
              onAddFiles={
                dropLabel(asset) &&
                ((files) => {
                  close();
                  setAdding(files);
                })
              }
            />
            <Linked
              slug={slug}
              links={asset.links}
              onCompare={(l) => {
                close();
                compareWith(l);
              }}
            />
          </>
        )}
        <Entry asset={asset} decisions={decisions} onChanged={() => refreshRef.current()} />
      </>
    );

  // while another version loads, Compare and the verdicts' split button are drawn disabled as its brief tells (none on a
  // draft), so the row keeps its size. A withdrawn version offers no verdict: it would reach no agent (section 21)
  const compareButton = (
    <Button size="sm" variant="secondary" isDisabled={loading}>
      <CodeCompare aria-hidden />
      Compare
    </Button>
  );
  const actionsBar = n > 0 && (
    <>
      <VersionPicker
        versions={asset.versions}
        shown={n}
        latest={asset.latest?.number}
        drafts={showDrafts || Boolean(brief?.draft)}
        withDrafts={withDrafts}
        onDrafts={setShowDrafts}
        onPick={onVersion}
      />
      {isCode &&
        !compare &&
        (item ? (
          <ComparePopover key={`${n}:${index}`} item={item} heads={heads} shown={n} head={item.headSha} onCompare={onCompare} onCancel={onCompareCancel}>
            {compareButton}
          </ComparePopover>
        ) : (
          loading && compareButton
        ))}
      {!isCode && !vs && !vsPending && (
        <VersionsPopover asset={asset} shown={n} drafts={showDrafts} links={links} onPick={compareWith}>
          <Button size="sm" variant="secondary">
            <CodeCompare aria-hidden />
            Compare
          </Button>
        </VersionsPopover>
      )}
      {!brief?.withdrawn && (shown ? <Verdict slug={slug} version={shown} approved={asset.approved} onShow={onVersion} /> : loading && brief && !brief.draft && <VerdictLoading />)}
      <ArchiveControl asset={asset} />
    </>
  );

  let headerChip = null;
  if (!alertInView && compare && isCode) headerChip = <CompareChip>{`Since ${fromLabel(compare.from)}`}</CompareChip>;
  if (!alertInView && (vs || vsPending) && !isCode) headerChip = <CompareChip loading={Boolean(vsPending)}>{`With ${vsPending ? assetName(vsPending) : vsName}`}</CompareChip>;

  return (
    <Actions.Provider value={actions}>
      <Chrome
        start={
          <Button isIconOnly variant="ghost" size="sm" aria-label={isCode ? "Pull requests and files" : "Files and links"} className="lg:hidden" onPress={panel.open}>
            <LayoutSideContentLeft aria-hidden />
          </Button>
        }
        context={headerChip}
      />
      {/* the bottom space is the main column's, so the grid is never just the panel's height and the panel can stick */}
      <div className="px-4 lg:grid lg:grid-cols-[var(--panel-w)_minmax(0,1fr)] lg:gap-8 lg:px-6">
        <aside className="sticky top-(--spiffa-topbar-h) hidden h-[calc(100dvh-var(--spiffa-topbar-h))] pt-2 pb-4 lg:block">
          <SidePanel asset={asset}>{sidePanel(() => {})}</SidePanel>
        </aside>
        <main className="min-w-0 pt-2 pb-24" aria-busy={loading || undefined}>
          {banners.length > 0 && <Banners>{banners}</Banners>}
          <AssetHeading
            asset={asset}
            version={shown}
            loading={loading}
            withdrawn={Boolean(brief?.withdrawn)}
            item={item}
            index={index}
            items={items}
            drawn={drawn}
            wide={wide}
            draftsFailed={draftsFailed}
          >
            {actionsBar}
          </AssetHeading>
          {isCode && compare && item && (
            <CompareAlert
              key={`${n}:${index}`}
              compare={compare}
              drawn={drawn}
              item={item}
              heads={heads}
              shown={n}
              head={item.headSha}
              onCompare={onCompare}
              onCancel={onCompareCancel}
              onLeave={leaveCompare}
              onInView={setAlertInView}
            />
          )}
          {!isCode && (vs || vsPending) && (
            <VsAlert
              label={vsPending ? assetName(vsPending) : vsName}
              loading={Boolean(vsPending)}
              error={other?.key === vsKey ? other.error : undefined}
              how={compareWords(asset.kind, cmp)}
              onLeave={leaveVs}
              onInView={setAlertInView}
              change={
                <VersionsPopover
                  asset={asset}
                  shown={n}
                  drafts={showDrafts}
                  links={links}
                  vs={vs}
                  vsNewest={other?.key === vsKey ? other.newest : undefined}
                  onPick={compareWith}
                >
                  <Button size="sm" variant="tertiary" data-compare-change>
                    Change
                  </Button>
                </VersionsPopover>
              }
            />
          )}
          {loading ? (
            <>
              <span role="status" className="sr-only">{`Loading v${n}`}</span>
              <TabsSkeleton />
            </>
          ) : n === 0 ? (
            <div className="mt-8">
              <StateCard icon={Tray} title="No version yet" description="An agent's first version of this asset shows up here." />
            </div>
          ) : (
            <Tabs selectedKey={tab} onSelectionChange={setTab} className="mt-6">
              <Tabs.ListContainer className="max-w-full self-start">
                <Tabs.List aria-label="Asset">
                  <Tabs.Tab id="conversation" className="w-auto gap-2">
                    Conversation
                    <Count n={threads.length} />
                    <Tabs.Indicator />
                  </Tabs.Tab>
                  {isCode ? (
                    <>
                      <Tabs.Tab id="commits" className="w-auto gap-2">
                        Commits
                        <Count n={drawn?.commits?.length} />
                        <Tabs.Indicator />
                      </Tabs.Tab>
                      <Tabs.Tab id="files" className="w-auto gap-2">
                        Files changed
                        <Count n={drawn?.files?.length} />
                        <Tabs.Indicator />
                      </Tabs.Tab>
                    </>
                  ) : (
                    <Tabs.Tab id="review" className="w-auto gap-2">
                      Review
                      <Count n={shown.files.length} />
                      <Tabs.Indicator />
                    </Tabs.Tab>
                  )}
                </Tabs.List>
              </Tabs.ListContainer>
              <Tabs.Panel id="conversation" className="mt-6 p-0">
                {/* a diff that failed has no lines, so its line threads show as outdated, or as not in a comparison */}
                <Conversation
                  threads={threads}
                  files={isCode ? (drawn?.error ? [] : (drawn?.files ?? null)) : undefined}
                  comparing={Boolean(compare)}
                  open={open}
                  shown={n}
                  history={historyOf(shown)}
                  general={general}
                />
              </Tabs.Panel>
              {isCode && (
                <Tabs.Panel id="commits" className="mt-6 p-0">
                  <Commits item={item} compare={compare} drawn={drawn} />
                </Tabs.Panel>
              )}
              {isCode && (
                <Tabs.Panel id="files" className="mt-6 p-0">
                  <Files
                    at={`${slug}/${n}`}
                    index={index}
                    item={item}
                    diff={drawn}
                    compare={compare}
                    pinned={pinned}
                    threads={threads}
                    open={open}
                    focus={focus}
                    jump={jump}
                    onJumped={onJumped}
                    viewed={viewed}
                    onViewed={onViewed}
                    onCurrent={setCurrentFile}
                    onLeave={leaveCompare}
                    retry={() => loadDiff(index, compare)}
                  />
                </Tabs.Panel>
              )}
              {!isCode && (
                <Tabs.Panel id="review" className="mt-6 p-0">
                  <ViewFailed>
                    <Suspense fallback={<Skeleton className="h-96 rounded-3xl" />}>
                      <view.View
                        asset={asset}
                        version={shown}
                        label={`v${n} · ${relativeTime(shown.created)}`}
                        other={panelKinds ? besideViewer || null : otherSide}
                        general={general}
                        derived={derived}
                        comparing={vsRead ? `${vsRead.slug}@${vsRead.n}` : null}
                        onAddress={readVs}
                        threads={threads}
                        open={open}
                        goTo={goTo}
                      />
                    </Suspense>
                  </ViewFailed>
                </Tabs.Panel>
              )}
            </Tabs>
          )}
        </main>
      </div>
      {/* controlled without a trigger, as the Drawer docs' "Controlled State" */}
      <Drawer.Backdrop isOpen={panel.isOpen} onOpenChange={panel.setOpen}>
        <Drawer.Content placement="left" className="w-80 max-w-[85vw]">
          <Drawer.Dialog aria-label="Asset navigation">
            <Drawer.CloseTrigger />
            {/* the panel's own colours and scroll area, not the drawer body's muted text and second scrollbar */}
            <Drawer.Body className="flex min-h-0 flex-col overflow-x-hidden text-foreground">
              <SidePanel asset={asset}>{sidePanel(panel.close)}</SidePanel>
            </Drawer.Body>
          </Drawer.Dialog>
        </Drawer.Content>
      </Drawer.Backdrop>
      <DeleteDialog target={pendingDelete} onClose={() => setPendingDelete(null)} />
      {dropLabel(asset) && <DropZone label={dropLabel(asset)} isDisabled={adding !== null} onDrop={setAdding} />}
      {adding && <AddFilesDialog files={adding} asset={asset} onClose={() => setAdding(null)} />}
    </Actions.Provider>
  );
}
