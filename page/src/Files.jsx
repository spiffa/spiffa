import { lazy, memo, Suspense, useCallback, useContext, useEffect, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { Alert, Button, Card, Checkbox, Chip, Skeleton, Spinner, Surface, Tooltip } from "@heroui/react";
import { ChevronDown, ChevronRight, CircleCheck, CodeCompare, Eye, Plus } from "@gravity-ui/icons";
import { navigate } from "./api.js";
import { Actions, Composer, Thread } from "./Thread.jsx";
import { fromLabel } from "./Compare.jsx";
import { StateCard } from "./ui.jsx";
import { anchorKey, anchorOf, highlightFile, isOnLine, lineCode, LARGE_FILE_LINES, pathOn } from "./diff.js";

const STATUS_CHIP = {
  added: ["Added", "success"],
  deleted: ["Deleted", "danger"],
  renamed: ["Renamed", "accent"],
  copied: ["Copied", "accent"],
  binary: ["Binary", "default"],
};

const MINUS = "−";
// a new line comment's draft key, new:<slug>/<n>:<item>:<side>:<line>:<path> (ui-spec.md section 12); a slug has no ":"
const NEW_KEY = /^new:([^:]+\/\d+):(\d+):(old|new):(\d+):(.*)$/;
const KIND = { insert: "added", delete: "deleted", context: "unchanged" };
const shallowEqual = (a, b) => a.length === b.length && a.every((x, i) => x === b[i]);
// a file without passage notes
const NO_NOTES = [];

// A markdown file drawn rendered (ui-spec.md section 31), its own chunk, loaded when a card first shows one
const ReviewText = lazy(() => import("./text/ReviewText.jsx"));
const isMarkdown = (path) => /\.(md|markdown)$/i.test(path);
// ?rendered=<path> in the address: the file a card shows rendered, followed as the address changes
const urlRendered = () => new URLSearchParams(location.search).get("rendered");
const onAddress = (change) => {
  addEventListener("popstate", change);
  return () => removeEventListener("popstate", change);
};
// the address with ?rendered= set to `path`, or without it for null, its other keys and its hash kept
function withRendered(path) {
  const q = new URLSearchParams(location.search);
  if (path) q.set("rendered", path);
  else q.delete("rendered");
  const search = q.toString();
  return `${location.pathname}${search ? `?${search}` : ""}${location.hash}`;
}

// Collapsed and loaded states of each file, kept while the tab is switched away and back.
const fileStates = new Map();
const viewedKey = (slug, index, file) => `spiffa:viewed:${slug}:${index}:${file.path}:${file.blob}`;

// The paths of the drawn files marked viewed. A file's key holds its blobs, so a new diff of it is unviewed again,
// and the same diff in another version stays viewed.
export function useViewed(slug, index, files) {
  const [changes, setChanges] = useState(0);
  const viewed = useMemo(
    () => new Set((files ?? []).filter((f) => localStorage.getItem(viewedKey(slug, index, f))).map((f) => f.path)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [slug, index, files, changes],
  );
  const onViewed = useCallback(
    (file, value) => {
      const key = viewedKey(slug, index, file);
      if (value) localStorage.setItem(key, "1");
      else localStorage.removeItem(key);
      setChanges((v) => v + 1);
    },
    [slug, index],
  );
  return [viewed, onViewed];
}

// A code review's Files changed. `at` is "<slug>/<n>", the version on screen, which line drafts name; `item` what the
// version recorded of the item. `compare` is set in a comparison; `pinned` when it ends before the head, so no line
// takes a comment.
export default function Files({ at, index, item, diff, compare, pinned, threads, open, focus, jump, onJumped, viewed, onViewed, onCurrent, onLeave, retry }) {
  if (compare && diff?.error) return <p className="text-sm text-muted">Nothing to show for this comparison.</p>;
  if (!diff || diff.loading) {
    return (
      <div className="flex flex-col gap-4" aria-busy="true">
        <div role="status" className="flex items-center gap-2 text-sm text-muted">
          <Spinner size="sm" />
          Loading the diff
        </div>
        {[0, 1, 2].map((i) => (
          <Card key={i} className="gap-0 p-0">
            <div className="flex min-h-13 items-center px-4">
              <Skeleton className="h-4 w-80 max-w-full rounded-lg" />
            </div>
            <div className="flex flex-col gap-3 p-4">
              {["w-2/3", "w-1/2", "w-3/4", "w-2/5", "w-3/5"].map((w) => (
                <Skeleton key={w} className={`h-3 ${w} rounded-lg`} />
              ))}
            </div>
          </Card>
        ))}
      </div>
    );
  }
  if (diff.error) {
    return (
      <Alert status="danger">
        <Alert.Indicator />
        <Alert.Content>
          <Alert.Title>Couldn't load the diff</Alert.Title>
          <Alert.Description>{diff.error}</Alert.Description>
        </Alert.Content>
        <Button size="sm" variant="secondary" onPress={retry}>
          Try again
        </Button>
      </Alert>
    );
  }
  if (diff.files.length === 0) {
    if (compare) {
      const from = fromLabel(compare.from);
      return (
        <StateCard icon={CodeCompare} title={`No changes since ${from}`} description={`${item.head} has the same files as ${from}.`}>
          <Button size="sm" variant="secondary" onPress={onLeave}>
            Show full PR
          </Button>
        </StateCard>
      );
    }
    return <StateCard icon={CircleCheck} title="No changes" description={`${item.head} has no changes against ${item.base}.`} />;
  }
  return (
    <FilesView
      key={`${at}:${index}:${compare?.from ?? ""}:${diff.sha}`}
      at={at}
      index={index}
      item={item}
      diff={diff}
      compare={compare}
      pinned={pinned}
      threads={threads}
      open={open}
      focus={focus}
      jump={jump}
      onJumped={onJumped}
      viewed={viewed}
      onViewed={onViewed}
      onCurrent={onCurrent}
    />
  );
}

function FilesView({ at, index, item, diff, compare, pinned, threads, open, focus, jump, onJumped, viewed, onViewed, onCurrent }) {
  const { files, sha } = diff;
  const from = compare?.from ?? null;
  // the same head file has other rows in a comparison, so its highlighting is cached apart
  const cacheKey = from ? `${from}..${sha}` : sha;

  // A file's rows render once its card comes within two screen heights, then stay.
  const observers = useMemo(() => {
    const near = new Map();
    const nearObserver = new IntersectionObserver(
      (entries) => {
        for (const e of entries) {
          if (!e.isIntersecting) continue;
          near.get(e.target)?.();
          nearObserver.unobserve(e.target);
        }
      },
      { rootMargin: "200% 0px" },
    );
    return {
      register(el, onNear) {
        near.set(el, onNear);
        nearObserver.observe(el);
        return () => {
          near.delete(el);
          nearObserver.unobserve(el);
        };
      },
      disconnect: () => nearObserver.disconnect(),
    };
  }, []);
  useEffect(() => () => observers.disconnect(), [observers]);

  // the side panel marks the last file whose card starts in the top fifth of the screen
  useEffect(() => {
    let frame = 0;
    const update = () => {
      frame = 0;
      let key = files[0].key;
      for (const card of document.querySelectorAll(".file-cards > article")) {
        if (card.getBoundingClientRect().top > innerHeight / 5) break;
        key = card.dataset.key;
      }
      onCurrent(key);
    };
    const onScroll = () => {
      frame ||= requestAnimationFrame(update);
    };
    update();
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      window.removeEventListener("scroll", onScroll);
      cancelAnimationFrame(frame);
      onCurrent(null);
    };
  }, [files, onCurrent]);

  // A file picked in the side panel; the URL's hash stays the pull request's. Files above it
  // draw their rows as they come near and push it down, so it is kept at the top for a moment.
  useEffect(() => {
    if (!jump) return undefined;
    let frame;
    const until = performance.now() + 800;
    const keep = () => {
      document.getElementById(`file-${jump.key}`)?.scrollIntoView({ block: "start" });
      if (performance.now() < until) frame = requestAnimationFrame(keep);
      else onJumped();
    };
    const stop = () => {
      cancelAnimationFrame(frame);
      onJumped();
    };
    keep();
    window.addEventListener("wheel", stop, { once: true });
    window.addEventListener("keydown", stop, { once: true });
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("wheel", stop);
      window.removeEventListener("keydown", stop);
    };
  }, [jump, onJumped]);

  const threadsByFile = new Map();
  // the file of each thread and comment here, by id, for the reply and edit composers open in them
  const fileOf = new Map();
  // each file's passage notes, on its new side drawn rendered
  const notesByFile = new Map();
  for (const t of threads) {
    const a = t.anchor;
    const file = a?.kind === "text" && a.item === index && files.find((f) => f.newName === a.path);
    if (!file) continue;
    notesByFile.set(file.key, [...(notesByFile.get(file.key) ?? []), t]);
    for (const id of [t.id, ...t.comments.map((c) => c.id)]) fileOf.set(id, file.path);
  }
  for (const t of threads) {
    // a comparison's old side is the start commit's file, so only new-side threads can sit on its rows
    if (compare && t.side !== "new") continue;
    const file = t.file !== null && files.find((f) => pathOn(f, t.side) === t.file);
    if (!file) continue;
    threadsByFile.set(file.key, [...(threadsByFile.get(file.key) ?? []), t]);
    for (const id of [t.id, ...t.comments.map((c) => c.id)]) fileOf.set(id, file.path);
  }
  const openByFile = new Map();
  for (const key of open) {
    const m = key.match(NEW_KEY);
    const path = m ? m[1] === at && Number(m[2]) === index && m[5] : fileOf.get(key.slice(key.indexOf(":") + 1));
    if (path) openByFile.set(path, `${openByFile.get(path) ?? ""}${key}\n`);
  }

  return (
    <div className="file-cards flex flex-col gap-4">
      {files.map((f) => (
        <FileCard
          key={f.key}
          file={f}
          sha={sha}
          cacheKey={cacheKey}
          at={at}
          index={index}
          compare={compare}
          pinned={pinned}
          stateKey={`${at}:${index}:${from ?? ""}:${sha}:${f.path}`}
          threads={threadsByFile.get(f.key) ?? []}
          notes={notesByFile.get(f.key) ?? NO_NOTES}
          item={item}
          open={open}
          openSig={openByFile.get(f.path) ?? ""}
          viewed={viewed.has(f.path)}
          onViewed={onViewed}
          focus={focus && pathOn(f, focus.side) === focus.file ? focus : null}
          register={observers.register}
        />
      ))}
    </div>
  );
}

// the directory muted and the name in the foreground; a rename as "old → new"
function PathLabel({ file }) {
  if (file.status === "renamed" || file.status === "copied") {
    return (
      <>
        <span className="text-muted">{file.oldName}</span>
        {" → "}
        <span className="font-medium">{file.newName}</span>
      </>
    );
  }
  const cut = file.path.lastIndexOf("/") + 1;
  return (
    <>
      <span className="text-muted">{file.path.slice(0, cut)}</span>
      <span className="font-medium">{file.path.slice(cut)}</span>
    </>
  );
}

// "1 line" or "40,000 lines"
const linesOf = (n) => `${n.toLocaleString("en")} ${n === 1 ? "line" : "lines"}`;

function BodyMessage({ text, children }) {
  return (
    <div className="flex flex-col items-center gap-3 px-4 py-8 text-center">
      <p className="text-sm text-muted">{text}</p>
      {children}
    </div>
  );
}

const FileCard = memo(
  function FileCard({ file, sha, cacheKey, at, index, item, compare, pinned, stateKey, threads, notes, open, openSig, viewed, onViewed, focus, register }) {
    const large = file.added + file.deleted > LARGE_FILE_LINES;
    const [state, setState] = useState(() => fileStates.get(stateKey) ?? { collapsed: viewed && !openSig, loaded: !large });
    const [near, setNear] = useState(false);
    const [target, setTarget] = useState(null);
    const ref = useRef(null);
    const focusFirstRow = useRef(false);
    const { collapsed, loaded } = state;
    const path = file.path;
    const status = STATUS_CHIP[file.status];
    // a markdown file shows rendered or as its diff; a comparison's old side is no base, so it is always the diff
    const renderable = isMarkdown(path) && !file.binary && !compare;
    const rendered = useSyncExternalStore(onAddress, urlRendered) === path && renderable;

    const update = (patch) => {
      setState((s) => {
        const next = { ...s, ...patch };
        fileStates.set(stateKey, next);
        return next;
      });
    };

    // A composer that opens in a collapsed card, or opens again after a reload (a draft in a Viewed file), opens the
    // card, so no draft is hidden; collapsed by hand, the composer and its draft stay, and expanding shows them.
    const [seenSig, setSeenSig] = useState(openSig);
    if (seenSig !== openSig) {
      setSeenSig(openSig);
      const before = new Set(seenSig.split("\n"));
      if (collapsed && openSig.split("\n").some((key) => key && !before.has(key))) update({ collapsed: false });
    }

    useEffect(() => register(ref.current, () => setNear(true)), [register]);

    // a jump from Conversation opens the file, draws its rows and scrolls to the line
    useEffect(() => {
      if (!focus) return;
      update({ collapsed: false, loaded: true });
      setNear(true);
      setTarget(anchorKey(focus.side, focus.line));
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [focus]);
    // files above may still draw their rows and push this one down, so the line is kept in view for a moment
    useEffect(() => {
      const row = target && !collapsed && loaded && near && ref.current.querySelector(`tr[data-anchor="${target}"]`);
      if (!row) return undefined;
      let frame;
      const until = performance.now() + 600;
      const keep = () => {
        row.scrollIntoView({ block: "center" });
        if (performance.now() < until) frame = requestAnimationFrame(keep);
      };
      const stop = () => cancelAnimationFrame(frame);
      row.focus({ preventScroll: true });
      keep();
      window.addEventListener("wheel", stop, { once: true });
      window.addEventListener("keydown", stop, { once: true });
      return () => {
        stop();
        window.removeEventListener("wheel", stop);
        window.removeEventListener("keydown", stop);
      };
    }, [target, collapsed, loaded, near, focus]);
    // the "Load diff" button goes away, so its focus moves to the first line it drew
    useEffect(() => {
      if (!focusFirstRow.current || !loaded || !near || collapsed) return;
      focusFirstRow.current = false;
      ref.current.querySelector("tr[data-i]")?.focus({ preventScroll: true });
    }, [loaded, near, collapsed]);

    let body;
    if (rendered) {
      const slash = at.lastIndexOf("/");
      body = (
        <div className="p-4">
          <Suspense fallback={<Skeleton className="h-3 w-2/3 rounded-lg" />}>
            <ReviewText
              slug={at.slice(0, slash)}
              n={Number(at.slice(slash + 1))}
              index={index}
              file={file}
              labels={{ old: item.base, new: item.head }}
              threads={notes}
              open={open}
            />
          </Suspense>
        </div>
      );
    } else if (file.binary) body = <BodyMessage text="Binary file not shown." />;
    else if (file.tooBig) body = <BodyMessage text={`Too big to show here: ${linesOf(file.added)} added, ${file.deleted.toLocaleString("en")} deleted.`} />;
    else if (file.rows.length === 0) body = <BodyMessage text={file.status === "renamed" ? "File renamed without changes." : "No changes to show."} />;
    else if (!loaded) {
      body = (
        <BodyMessage text="Large diffs are not rendered by default.">
          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              focusFirstRow.current = true;
              update({ loaded: true });
            }}
          >
            Load diff
          </Button>
        </BodyMessage>
      );
    } else if (!near) body = <div className="file-placeholder" style={{ "--rows": file.rows.length }} />;
    else {
      body = (
        <DiffTable file={file} sha={sha} cacheKey={cacheKey} at={at} index={index} compare={compare} pinned={pinned} threads={threads} open={open} target={target} register={register} />
      );
    }

    return (
      <article
        id={`file-${file.key}`}
        data-key={file.key}
        ref={ref}
        aria-labelledby={`file-${file.key}-path`}
        className="scroll-mt-[calc(var(--spiffa-sticky-h)+0.5rem)]"
      >
        <Card className="gap-0 overflow-clip p-0">
          {/* the canvas behind the rounded header hides the rows scrolling under it while it is stuck */}
          <div className="sticky top-(--spiffa-sticky-h) z-10 bg-background">
            <div
              className={`flex min-h-13 items-center gap-2 bg-surface py-2 ps-2 pe-4 ${collapsed ? "rounded-3xl" : "rounded-t-3xl border-b border-separator"}`}
            >
              <Tooltip delay={300}>
                <Button
                  isIconOnly
                  variant="ghost"
                  size="sm"
                  aria-expanded={!collapsed}
                  aria-controls={`file-${file.key}-body`}
                  aria-label={`${collapsed ? "Expand" : "Collapse"} ${path}`}
                  onPress={() => update({ collapsed: !collapsed })}
                >
                  {collapsed ? <ChevronRight aria-hidden /> : <ChevronDown aria-hidden />}
                </Button>
                <Tooltip.Content>{collapsed ? "Expand file" : "Collapse file"}</Tooltip.Content>
              </Tooltip>
              <h2 id={`file-${file.key}-path`} className="min-w-0 truncate font-mono text-sm" title={path}>
                <PathLabel file={file} />
              </h2>
              {status && (
                <Chip size="sm" variant="soft" color={status[1]} className="shrink-0">
                  {status[0]}
                </Chip>
              )}
              <span className={`shrink-0 text-xs tabular-nums ${file.added ? "text-success" : "text-muted"}`}>{`+${file.added}`}</span>
              <span className={`shrink-0 text-xs tabular-nums ${file.deleted ? "text-danger" : "text-muted"}`}>{`${MINUS}${file.deleted}`}</span>
              {renderable && (
                <Button
                  size="sm"
                  variant="ghost"
                  className="ms-auto shrink-0"
                  onPress={() => {
                    if (!rendered) update({ collapsed: false });
                    navigate(withRendered(rendered ? null : path));
                  }}
                >
                  {rendered ? <CodeCompare aria-hidden /> : <Eye aria-hidden />}
                  {rendered ? "View diff" : "View rendered"}
                </Button>
              )}
              <Checkbox
                variant="secondary"
                className={`${renderable ? "" : "ms-auto "}shrink-0`}
                isSelected={viewed}
                aria-describedby={`file-${file.key}-path`}
                onChange={(v) => {
                  onViewed(file, v);
                  update({ collapsed: v });
                }}
              >
                <Checkbox.Content className="text-sm">
                  <Checkbox.Control>
                    <Checkbox.Indicator />
                  </Checkbox.Control>
                  Viewed
                </Checkbox.Content>
              </Checkbox>
            </div>
          </div>
          <div id={`file-${file.key}-body`} hidden={collapsed}>
            {!collapsed && body}
          </div>
        </Card>
      </article>
    );
  },
  (a, b) =>
    a.file === b.file &&
    a.viewed === b.viewed &&
    a.openSig === b.openSig &&
    a.focus === b.focus &&
    a.pinned === b.pinned &&
    a.register === b.register &&
    a.item === b.item &&
    shallowEqual(a.threads, b.threads) &&
    shallowEqual(a.notes, b.notes),
);

// GitHub's blue "+": one button per file, moved to the hovered or focused line instead of one per row.
// Keyboard users press Enter on the line itself, so the button stays out of the tab order.
// On a line that can't take a comment it shows disabled, with the reason on hover.
function HoverAdd({ ref, onAdd }) {
  const [spot, setSpot] = useState(null);
  useImperativeHandle(ref, () => ({ show: setSpot, hide: () => setSpot(null) }), []);
  if (!spot) return null;
  const place = { top: spot.top, left: spot.left };
  if (spot.reason) {
    return (
      <Tooltip delay={300}>
        <Tooltip.Trigger className="add-comment" style={place} tabIndex={-1}>
          <Button isIconOnly size="sm" variant="primary" isDisabled className="size-6 min-w-0" aria-label={`Can't comment on ${spot.label}`}>
            <Plus className="size-3.5" aria-hidden />
          </Button>
        </Tooltip.Trigger>
        <Tooltip.Content className="break-normal">{spot.reason}</Tooltip.Content>
      </Tooltip>
    );
  }
  return (
    <Tooltip delay={300}>
      <Button
        isIconOnly
        size="sm"
        variant="primary"
        className="add-comment size-6 min-w-0"
        style={place}
        excludeFromTabOrder
        aria-label={`Comment on ${spot.label}`}
        onPress={() => onAdd(spot.i)}
      >
        <Plus className="size-3.5" aria-hidden />
      </Button>
      <Tooltip.Content>Add a comment</Tooltip.Content>
    </Tooltip>
  );
}

// A file's rows are drawn in chunks, each its own table with the same columns: a chunk draws its rows once it comes
// near, off-screen chunks skip layout, and a thread or composer opening redraws only its own chunk.
const CHUNK_ROWS = 500;

// the next or previous line row, skipping hunk headers and thread rows, across chunks
function stepRow(tr, down) {
  let next = tr;
  do next = down ? next.nextElementSibling : next.previousElementSibling;
  while (next && next.dataset.i === undefined);
  if (next) return next;
  const chunk = tr.closest(".diff-chunk");
  const rows = (down ? chunk.nextElementSibling : chunk.previousElementSibling)?.querySelectorAll("tr[data-i]") ?? [];
  return rows[down ? 0 : rows.length - 1] ?? null;
}

// Why a line can't take a comment in this view, or null. In a comparison the new side is the head's file, so its lines
// take comments as in the full PR; the old side is the start commit's, whose lines no PR thread can name.
function reasonFor(side, { pinned, sha, from }) {
  if (pinned) return `This comparison ends at ${sha}, not at the head. Comments go on the head's lines.`;
  if (from && side === "old") return `Lines removed since ${fromLabel(from)} can't take comments here. Comment on them in the full PR.`;
  return null;
}

const newKey = (at, index, side, line, path) => `new:${at}:${index}:${side}:${line}:${path}`;

function DiffTable({ file, sha, cacheKey, at, index, compare, pinned, threads, open, target, register }) {
  const actions = useContext(Actions);
  const html = highlightFile(cacheKey, file);
  const wrapper = useRef(null);
  const hover = useRef(null);
  const path = file.path;
  const view = { pinned, sha, from: compare?.from ?? null };
  // a redraw (a thread or composer opening) moves the rows out from under the "+"
  useLayoutEffect(() => hover.current?.hide());

  // the row of each line, which places threads and composers in their chunks
  const rowOf = useMemo(() => {
    const rows = new Map();
    file.rows.forEach((row, i) => {
      if (row.kind === "hunk") return;
      const { side, line } = anchorOf(row);
      rows.set(anchorKey(side, line), i);
    });
    return rows;
  }, [file]);
  const chunks = Array.from({ length: Math.ceil(file.rows.length / CHUNK_ROWS) }, (_, c) => ({ start: c * CHUNK_ROWS, threads: [], open: "" }));
  const chunkAt = (key) => chunks[Math.floor(rowOf.get(key) / CHUNK_ROWS)];
  // the chunk of each thread and comment here, by id, for the reply and edit composers open in them
  const chunkOf = new Map();
  for (const t of threads) {
    if (!isOnLine(file, t)) continue;
    const chunk = chunkAt(anchorKey(t.side, t.line));
    chunk.threads.push(t);
    for (const id of [t.id, ...t.comments.map((c) => c.id)]) chunkOf.set(id, chunk);
  }
  // A chunk's open composers: new comments on its lines, and replies and edits in its threads.
  // A composer opened on a line this view can't comment on stays open, with its draft, for the full PR.
  for (const key of open) {
    const m = key.match(NEW_KEY);
    const chunk = m
      ? m[1] === at && Number(m[2]) === index && m[5] === path && !reasonFor(m[3], view) && chunkAt(anchorKey(m[3], m[4]))
      : chunkOf.get(key.slice(key.indexOf(":") + 1));
    if (chunk) chunk.open += `${key}\n`;
  }
  const targetRow = target ? rowOf.get(target) : undefined;

  const openNew = (i) => {
    const { side, line } = anchorOf(file.rows[i]);
    if (!reasonFor(side, view)) actions.open(newKey(at, index, side, line, path));
  };
  const lineRow = (e) => {
    const tr = e.target.closest("tr[data-i]");
    return tr && wrapper.current.contains(tr) ? tr : null;
  };
  const showAdd = (tr) => {
    const i = Number(tr.dataset.i);
    const box = wrapper.current.getBoundingClientRect();
    const mark = tr.cells[2].getBoundingClientRect();
    const { side, line } = anchorOf(file.rows[i]);
    hover.current.show({
      i,
      top: mark.top - box.top + mark.height / 2,
      left: mark.left - box.left + mark.width / 2,
      label: `${path} ${side} line ${line}`,
      reason: reasonFor(side, view),
    });
  };
  const onMouseOver = (e) => {
    const tr = lineRow(e);
    if (tr) showAdd(tr);
  };
  const onFocus = (e) => {
    if (e.target.matches("tr[data-i]")) showAdd(e.target);
  };
  const onBlur = (e) => {
    if (!wrapper.current.contains(e.relatedTarget)) hover.current?.hide();
  };
  const onKeyDown = (e) => {
    if (!e.target.matches("tr[data-i]")) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      stepRow(e.target, e.key === "ArrowDown")?.focus();
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      openNew(Number(e.target.dataset.i));
    }
  };
  const onClick = (e) => {
    const tr = lineRow(e);
    if (tr && e.target.closest("td.num")) openNew(Number(tr.dataset.i));
  };

  return (
    <div
      className="diff-body"
      ref={wrapper}
      style={{ "--rows": file.rows.length }}
      onMouseLeave={() => hover.current?.hide()}
      onMouseOver={onMouseOver}
      onClick={onClick}
      onFocus={onFocus}
      onBlur={onBlur}
      onKeyDown={onKeyDown}
    >
      {chunks.map((c) => (
        <DiffChunk
          key={c.start}
          file={file}
          start={c.start}
          html={html}
          at={at}
          index={index}
          sha={sha}
          from={view.from}
          pinned={pinned}
          threads={c.threads}
          openSig={c.open}
          open={open}
          target={targetRow >= c.start && targetRow < c.start + CHUNK_ROWS ? target : null}
          register={register}
        />
      ))}
      <HoverAdd ref={hover} onAdd={openNew} />
    </div>
  );
}

// `openSig` lists the chunk's open composers, one key a line; `target` is a line in this chunk to show, or null.
const DiffChunk = memo(
  function DiffChunk({ file, start, html, at, index, sha, from, pinned, threads, openSig, open, target, register }) {
    const actions = useContext(Actions);
    const ref = useRef(null);
    const [near, setNear] = useState(start === 0);
    // a line to show draws its chunk at once
    if (target && !near) setNear(true);
    useEffect(() => (near ? undefined : register(ref.current, () => setNear(true))), [near, register]);
    const end = Math.min(start + CHUNK_ROWS, file.rows.length);
    if (!near) return <div ref={ref} className="file-placeholder" style={{ "--rows": end - start }} />;

    const view = { pinned, sha, from };
    const path = file.path;
    const firstLine = file.rows.findIndex((row) => row.kind !== "hunk");
    const byAnchor = new Map();
    for (const t of threads) {
      const key = anchorKey(t.side, t.line);
      byAnchor.set(key, [...(byAnchor.get(key) ?? []), t]);
    }
    const composing = new Set();
    for (const key of openSig.split("\n")) {
      const m = key.match(NEW_KEY);
      if (m) composing.add(anchorKey(m[3], m[4]));
    }

    const body = [];
    for (let i = start; i < end; i++) {
      const row = file.rows[i];
      if (row.kind === "hunk") {
        body.push(
          <tr className="hunk" key={i}>
            <td className="num" colSpan={2} />
            <td className="mark" />
            <td className="code">{row.text}</td>
          </tr>,
        );
        continue;
      }
      const { side, line } = anchorOf(row);
      const key = anchorKey(side, line);
      const here = byAnchor.get(key);
      const writing = composing.has(key);
      const blocked = Boolean(reasonFor(side, view));
      const draftKey = newKey(at, index, side, line, path);
      body.push(
        <tr
          className={`${row.kind}${writing || key === target ? " selected" : ""}${blocked ? " nocomment" : ""}`}
          key={i}
          data-i={i}
          data-anchor={key}
          tabIndex={i === firstLine ? 0 : -1}
          aria-label={`${side} line ${line}, ${KIND[row.kind]}: ${row.code}${blocked ? ", can't be commented in this comparison" : ""}`}
        >
          <td className="num">{row.old}</td>
          <td className="num">{row.new}</td>
          <td className="mark">{row.mark === "-" ? MINUS : row.mark}</td>
          {html[i] === null ? <td className="code">{row.code}</td> : <td className="code" dangerouslySetInnerHTML={{ __html: html[i] }} />}
        </tr>,
      );
      if (!here && !writing) continue;
      body.push(
        <tr className="threads" key={`t${i}`}>
          <td colSpan={4}>
            <div className="flex flex-col gap-2">
              {(here ?? []).map((t) => (
                <Thread key={t.id} thread={t} open={open} surface="inset" />
              ))}
              {writing && (
                <Surface variant="secondary" className="rounded-2xl p-4">
                  <Composer
                    key={draftKey}
                    draftKey={draftKey}
                    where={{ ...actions.at, anchor: { kind: "code", item: index, file: pathOn(file, side), side, line } }}
                    verb="Comment"
                    label={`Comment on ${side} line ${line}`}
                    placeholder="Leave a comment"
                    onSave={(text, clientId, files, draft) =>
                      actions.newThread({ kind: "code", item: index, file: pathOn(file, side), side, line, code: lineCode(row), sha }, text, clientId, files, { draft })
                    }
                    onCancel={() => actions.close(draftKey)}
                    returnFocus={() => ref.current?.querySelector(`tr[data-anchor="${key}"]`)}
                  />
                </Surface>
              )}
            </div>
          </td>
        </tr>,
      );
    }

    return (
      <div ref={ref} className="diff-chunk" style={{ "--rows": end - start }}>
        <table className="diff" aria-labelledby={`file-${file.key}-path`}>
          <colgroup>
            <col className="ln" />
            <col className="ln" />
            <col className="mk" />
            <col />
          </colgroup>
          <tbody>{body}</tbody>
        </table>
      </div>
    );
  },
  // `open` is left out: `openSig` changes whenever one of this chunk's composers opens or closes
  (a, b) =>
    a.file === b.file &&
    a.start === b.start &&
    a.html === b.html &&
    a.at === b.at &&
    a.index === b.index &&
    a.sha === b.sha &&
    a.from === b.from &&
    a.pinned === b.pinned &&
    a.openSig === b.openSig &&
    a.target === b.target &&
    a.register === b.register &&
    shallowEqual(a.threads, b.threads),
);
