import { useEffect, useRef, useState } from "react";
import { Button, Chip, Description, Header, Label, ListBox, Select, Spinner, toast } from "@heroui/react";
import { FileXmark, Picture, TriangleExclamation } from "@gravity-ui/icons";
import { api, PENDING_POLL, sentence } from "../api.js";
import { MissingFile, StateCard } from "../ui.jsx";
import { candidatesOf, isCandidate } from "../Verdict.jsx";
import { versionWords } from "../VersionPicker.jsx";
import { LABELS } from "../viewer/compare.js";
import { image, vrWords } from "../viewer/content/image.js";
import PickControl from "../viewer/PickControl.jsx";
import { sizeWords } from "../viewer/sizes.js";
import { fileParam } from "../views/index.js";
import { channelFilter } from "./channels.jsx";
import { firstPicture, picturesOf } from "./pictures.js";
import { pixelAt } from "./readout.js";
import { pictureSource } from "./source.js";
import { tile3x3, untile } from "./tiling.js";
import { assetName } from "../project.js";

// The 2D viewer's panels (ui-spec.md section 29, Compare): each an OpenSeadragon viewer of its own (osd.js) in a
// container of its own, drawing a picture of a version: the version on screen's, another version's of the asset, or a
// linked asset's. ImageViewer.jsx lays them out side by side, or stacks 2 for a compare mode (stack.js), and gives them
// one view (sync.js).

// the 16 px checker transparent pixels show over, under the picture only (ui-spec.md section 29, The canvas); a panel
// stacked to be seen through (stack.js) has none, so the panel under it shows
const CHECKER =
  "bg-[conic-gradient(var(--default)_25%,var(--surface-secondary)_0_50%,var(--default)_0_75%,var(--surface-secondary)_0)] bg-size-[2rem_2rem] group-data-[stacked=through]:hidden";
// how long the mouse rests on a pixel before Read colour reads it
const HOVER = 250;
// why the canvas cannot serve, by what the panel shows
export const NOT_DRAWN = {
  pending: "The zoom tiles are being made",
  failed: "Couldn't make zoom tiles",
  large: "This picture is too large to load here",
  unsupported: "This picture can't be shown here",
  loading: "The picture is loading",
  error: "Couldn't load this picture",
};

// ---- A panel's source: {asset, version, role, profile: '', name} (viewer/compare.js parseSource)

// the source of `file` of version `n` of `asset`
export const sourceOf = (asset, n, file) => ({ asset, version: n, role: file.role, profile: "", name: file.name });
export const sameSource = (a, b) => Boolean(a && b) && a.asset === b.asset && a.version === b.version && a.role === b.role && a.name === b.name;

// the picture of `version` a source shows: the file of its role and name, else of its name, else the first of its role,
// else the version's first picture (a source from the older `vs` key, or of the four-field <slug>~<n>~image~three,
// names none); null for a version without pictures
export function pictureOf(version, { role, name }) {
  const pictures = picturesOf(version);
  return (
    (name && pictures.find((f) => f.role === role && f.name === name)) ||
    (name && pictures.find((f) => f.name === name)) ||
    pictures.find((f) => f.role === role) ||
    firstPicture(version)
  );
}

// The versions the panels' sources name that are not the version on screen, read once each by `<slug>@<n>`, and read
// again while one of their pictures' zoom tiles is being made: {key: version | {error}}
export function usePanelVersions(keys) {
  const [read, setRead] = useState({});
  const held = useRef(read);
  held.current = read;
  const wanted = [...new Set(keys)].sort().join(" ");
  useEffect(() => {
    if (!wanted) return undefined;
    let live = true;
    const load = (key) => {
      const at = key.lastIndexOf("@");
      api("GET", `/api/assets/${key.slice(0, at)}/-/versions/${key.slice(at + 1)}`).then(
        (v) => live && setRead((old) => ({ ...old, [key]: v })),
        (e) => live && setRead((old) => ({ ...old, [key]: { error: e.message } })),
      );
    };
    for (const key of wanted.split(" ")) if (!held.current[key]) load(key);
    const making = (v) => v?.files?.some((f) => f.tiles && (f.tiles.state === "queued" || f.tiles.state === "running"));
    const timer = setInterval(() => {
      for (const key of wanted.split(" ")) if (making(held.current[key])) load(key);
    }, PENDING_POLL);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [wanted]);
  return read;
}

// While the zoom tiles are queued or running (`source` pending) the picture's thumbnail fitted, with "Making zoom
// tiles" and, locally, Load original (onOriginal), the two in the middle before the thumbnail is made; after they
// failed (`source` failed) the failure card with the reason, Retry (onRetry) and Load original. A picture without
// tiles that is too large to load remotely (`source` large), or of a type the browser cannot draw (`source`
// unsupported), shows a card and loads nothing.
function Waiting({ file, source, onOriginal, onRetry }) {
  if (source.type === "large" || source.type === "unsupported") {
    const description =
      source.type === "large"
        ? `It has no zoom tiles, and at ${sizeWords(file.size)} it loads only locally.`
        : `The browser can't draw ${file.mime} pictures, and it has no zoom tiles.`;
    return (
      <div className="grid size-full place-items-center p-4">
        <StateCard icon={Picture} title={NOT_DRAWN[source.type]} description={description} />
      </div>
    );
  }
  const original = source.original && (
    <Button size="sm" variant="tertiary" onPress={onOriginal}>
      {`Load original (${sizeWords(source.original.size)})`}
    </Button>
  );
  if (source.type === "failed") {
    return (
      <div className="grid size-full place-items-center p-4">
        <StateCard icon={TriangleExclamation} tone="danger" title={NOT_DRAWN.failed} description={sentence(source.error || "The tiles failed")}>
          <div className="flex flex-wrap justify-center gap-2">
            <Button size="sm" variant="secondary" onPress={onRetry}>
              Retry
            </Button>
            {original}
          </div>
        </StateCard>
      </div>
    );
  }
  const making = (
    <Chip size="sm">
      <Spinner size="sm" color="current" />
      <Chip.Label>Making zoom tiles</Chip.Label>
    </Chip>
  );
  // before the thumbnail is made, the state alone in the canvas's middle, where it is in view
  if (!source.thumb) {
    return (
      <div className="grid size-full place-items-center p-4">
        <div className="flex flex-wrap items-center justify-center gap-2">
          {making}
          {original}
        </div>
      </div>
    );
  }
  return (
    <>
      <img src={source.thumb} alt={`${file.name} thumbnail`} className="absolute inset-0 size-full object-contain" />
      <div className="absolute bottom-2 left-2 z-10 flex flex-wrap items-center gap-2">
        {making}
        {original}
      </div>
    </>
  );
}

// A panel's card in place of its picture: the version being read, its files purged, no picture in it, its file
// missing, or the version not read (`problem`, {reading} | {purged} | {none} | {missing} | {error})
function Unshown({ problem }) {
  return (
    <div className="grid size-full place-items-center overflow-auto p-4 pt-12">
      {problem.reading && <Spinner aria-label="Reading the version" />}
      {problem.purged && <StateCard icon={FileXmark} title="This version's files were removed" description="Its threads stay." />}
      {problem.none && <StateCard icon={Picture} title="No picture in this version" description="Its files are in the side panel." />}
      {problem.missing && <MissingFile what="picture" reason={problem.missing} />}
      {problem.error && <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't read this version" description={sentence(problem.error)} />}
    </div>
  );
}

// A panel: `file` drawn from `source` (source.js pictureSource), or the card of `problem` (Unshown) or of a source not
// drawn (Waiting: onOriginal, onRetry), with `overlay` (the notes' layers) and `header` over it. Its cell (data-panel
// `label`, data-phase, data-view: the view as vr words) holds three layers: the picture's (`ref`, the element stack.js
// styles for a compare mode), the overlay's and the header's over it, outside the picture's, so no mode clips, fades
// or blends the pins or the source Select. It opens on the view
// `at` (none: fitted), with the channel `channel` on its canvas and the 3 × 3 copies while `tiled`; onPhase(phase) hears
// "loading", "ready" or {error}; onOpen(handle, info) once it is drawn and onClose(handle) when it closes;
// onViewport({rest}) each change of its view; onPoint([px, py], tapped) a click, a tap or the resting mouse on a pixel
// of its picture while `pointing`. While it is `stacked` with another panel its cell lets the pointer through to the
// panel under it wherever its picture's layer is clipped or hidden, and its header takes half the width at most, B's
// at the right.
export function ImagePanel(props) {
  const { ref, label, file, source, problem, at, channel, tiled, pointing, stacked, overlay, header, className } = props;
  const { onOriginal, onRetry, onPhase, onOpen, onClose, onViewport, onPoint } = props;
  const box = useRef(null);
  const canvas = useRef(null);
  const checker = useRef(null);
  const [phase, setPhase] = useState("loading");
  const handle = useRef(null);
  const pixels = useRef(null);
  const tiledNow = useRef(false);
  // the callbacks as the latest render gave them, which the viewer's handlers call
  const latest = useRef(null);
  latest.current = { onPhase, onOpen, onClose, onViewport, onPoint: pointing ? onPoint : null };
  const drawable = source?.type === "dzi" || source?.type === "image";
  const shown = drawable ? source.url : null;

  const setRef = (el) => {
    if (typeof ref === "function") ref(el);
    else if (ref) ref.current = el;
  };

  // the checker and the canvas's clip follow the picture, or its nine copies, so a channel's filter (which makes alpha
  // opaque) shows nothing round them
  const place = (h) => {
    const [from, to] = tiledNow.current ? [-1, 2] : [0, 1];
    const [left, top] = h.imageToScreen([from, from]);
    const [right, bottom] = h.imageToScreen([to, to]);
    Object.assign(checker.current.style, { left: `${left}px`, top: `${top}px`, width: `${right - left}px`, height: `${bottom - top}px` });
    const { clientWidth: w, clientHeight: hh } = canvas.current;
    canvas.current.style.clipPath = `inset(${top}px ${w - right}px ${hh - bottom}px ${left}px)`;
  };
  const toPixel = (at) => handle.current && pixelAt(handle.current.screenToImage(at), pixels.current, tiledNow.current);

  useEffect(() => {
    if (!shown) return undefined;
    const ac = new AbortController();
    const view = { box: canvas.current };
    const onViewport = ({ rest }) => {
      const h = view.handle;
      if (!h.viewer.world.getItemAt(0)) return;
      place(h);
      if (box.current) box.current.dataset.view = vrWords(h.getView());
      if (handle.current === h) latest.current.onViewport?.({ rest });
    };
    const phaseIs = (p) => {
      setPhase(p);
      latest.current.onPhase?.(p);
    };
    phaseIs("loading");
    tiledNow.current = false;
    image
      .load(view, source, { signal: ac.signal, at, onViewport })
      .then(async (info) => {
        if (!info) return;
        const h = view.handle;
        pixels.current = info.pixels;
        h.viewer.addHandler("canvas-click", (e) => {
          const point = e.quick && latest.current.onPoint && toPixel([e.position.x, e.position.y]);
          if (point) latest.current.onPoint(point, true);
        });
        // a tiled picture opens tiled: fitted to the nine copies unless it opens on a view
        if (tiled) {
          await tile3x3(h.viewer, h.viewer.world.getItemAt(0).source);
          if (ac.signal.aborted) return;
          tiledNow.current = true;
          if (!at) h.viewer.viewport.goHome(true);
        }
        handle.current = h;
        latest.current.onOpen?.(h, info);
        onViewport({ rest: false });
        phaseIs("ready");
      })
      .catch((e) => !ac.signal.aborted && phaseIs({ error: e.message }));
    return () => {
      ac.abort();
      const h = handle.current;
      handle.current = null;
      if (h) latest.current.onClose?.(h);
    };
    // the source is its url's; the view it opens on and its tiling are read when it opens
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shown]);

  // Tile 3 × 3 switched on the drawn picture: the copies added or taken out, and the view fitted to what then shows
  useEffect(() => {
    const h = handle.current;
    if (phase !== "ready" || !h || tiled === tiledNow.current) return;
    tiledNow.current = tiled;
    if (tiled) {
      tile3x3(h.viewer, h.viewer.world.getItemAt(0).source).then(
        () => handle.current === h && (place(h), h.fit()),
        (e) => toast.danger("Couldn't tile the picture", { description: e.message, timeout: 10000 }),
      );
    } else {
      untile(h.viewer);
      place(h);
      h.fit();
    }
    // the handle is the drawn picture's
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tiled, phase]);

  // the mouse resting on the canvas reads the pixel under it, as a click or tap does
  useEffect(() => {
    const element = canvas.current;
    if (!shown || !element) return undefined;
    let timer;
    const onMove = (e) => {
      clearTimeout(timer);
      if (e.pointerType !== "mouse") return;
      const { left, top } = element.getBoundingClientRect();
      const at = [e.clientX - left, e.clientY - top];
      timer = setTimeout(() => {
        const point = latest.current.onPoint && toPixel(at);
        if (point) latest.current.onPoint(point, false);
      }, HOVER);
    };
    const onLeave = () => clearTimeout(timer);
    element.addEventListener("pointermove", onMove);
    element.addEventListener("pointerleave", onLeave);
    return () => {
      clearTimeout(timer);
      element.removeEventListener("pointermove", onMove);
      element.removeEventListener("pointerleave", onLeave);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shown]);

  const ready = drawable && phase === "ready";
  const right = stacked && label !== LABELS[0];
  return (
    <div
      ref={box}
      data-panel={label}
      data-phase={problem ? "none" : ready ? "ready" : phase.error ? "error" : "loading"}
      className={`relative min-h-0 min-w-0 ${stacked ? "pointer-events-none" : ""} ${className ?? ""}`}
    >
      {/* the picture's layer, which a compare mode styles */}
      <div ref={setRef} className="group pointer-events-auto absolute inset-0 overflow-hidden rounded-3xl bg-surface-secondary data-[stacked=through]:bg-transparent">
        {problem ? (
          <Unshown problem={problem} />
        ) : drawable ? (
          <>
            <div ref={checker} className={`absolute ${CHECKER}`} aria-hidden />
            <div ref={canvas} className="absolute inset-0" style={{ filter: channelFilter(channel) }} />
            {ready && tiled && (
              <Chip size="sm" className="absolute bottom-2 left-2 z-10">
                Tiled 3 × 3
              </Chip>
            )}
            {phase.error && (
              <div className="absolute inset-0 grid place-items-center p-4">
                <StateCard icon={TriangleExclamation} tone="danger" title={NOT_DRAWN.error} description={sentence(phase.error)} />
              </div>
            )}
          </>
        ) : (
          <Waiting file={file} source={source} onOriginal={onOriginal} onRetry={onRetry} />
        )}
      </div>
      {ready && overlay && <div className="pointer-events-none absolute inset-0 z-10 overflow-hidden rounded-3xl">{overlay}</div>}
      {header && (
        <div className={`pointer-events-auto absolute top-2 z-20 ${right ? "right-2" : "left-2"} ${stacked ? "max-w-[calc(50%-0.75rem)]" : "max-w-[calc(100%-1rem)]"}`}>
          {header}
        </div>
      )}
    </div>
  );
}

// ---- A picture in another viewer's panel

// A picture of version `of` ({asset, version}) fitted in a panel of the 3D viewer (viewer/Panels.jsx: a linked image's
// picture as its panel B), drawn as a 2D panel draws it (ImagePanel: source.js pictureSource on `local`, Chrome.jsx
// useLocal's), so a large picture loads from its zoom tiles and never whole remotely; while its tiles are made its
// version is read again, and Load original and Retry act as in the 2D viewer. onShown(error?) once it shows: drawn, or
// its thumbnail or card in place of a drawing; with the error when it could not be drawn.
export function FittedPicture({ file, of, local, onShown }) {
  const [fresh, setFresh] = useState(file);
  const [original, setOriginal] = useState(false);
  const making = fresh.tiles?.state === "queued" || fresh.tiles?.state === "running";
  useEffect(() => {
    if (!making) return undefined;
    let live = true;
    const timer = setInterval(() => {
      api("GET", `/api/assets/${of.asset}/-/versions/${of.version}`).then(
        (v) => live && setFresh((now) => v.files.find((f) => f.role === now.role && f.name === now.name) ?? now),
        () => {},
      );
    }, PENDING_POLL);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [making, of.asset, of.version]);
  const retry = () =>
    api("POST", `/api/derivatives/image-tiles/${fresh.hash}/retry`).then(
      () => setFresh((now) => ({ ...now, tiles: { ...now.tiles, state: "queued", error: "" } })),
      (e) => toast.danger("Couldn't retry the zoom tiles", { description: e.message, timeout: 10000 }),
    );
  let source = pictureSource(fresh, { local });
  if (source.original && original) source = { type: "image", url: source.original.url };
  const drawable = source.type === "dzi" || source.type === "image";
  useEffect(() => {
    if (!drawable) onShown();
  }, [drawable, onShown]);
  return (
    <ImagePanel
      file={fresh}
      source={source}
      problem={null}
      at={null}
      channel={null}
      tiled={false}
      pointing={false}
      stacked={false}
      onOriginal={() => setOriginal(true)}
      onRetry={retry}
      onPhase={(phase) => (phase === "ready" ? onShown() : phase.error && onShown(new Error(phase.error)))}
      className="size-full"
    />
  );
}

// ---- A panel's header: its label, its source Select and a candidate's Pick

// one item of the source list: its label, and its description under it
function Item({ id, label, description }) {
  return (
    <ListBox.Item id={id} textValue={label}>
      <div className="flex min-w-0 flex-col">
        <Label elementType="span" className="truncate">
          {label}
        </Label>
        {description && <Description className="truncate">{description}</Description>}
      </div>
      <ListBox.ItemIndicator />
    </ListBox.Item>
  );
}

// a version's item id, and a picture's of the version on screen
const versionKey = (slug, n) => `v:${slug}@${n}`;
const pictureKey = (file) => `f:${fileParam(file)}`;

// The header of panel `label` while more than one panel shows (ui-spec.md section 29, Compare): its label Chip; the
// source Select of this asset's versions, the linked assets' versions (made_from first, "Concept · <slug> v<n>") and
// the version on screen's pictures; then, for a candidate of the version on screen, Pick (viewer/PickControl.jsx).
//   source: the panel's; file: the picture it shows (null while it is not known); asset: the asset on screen
//     ({slug, versions}); version: the version on screen in full; linked: [{slug, words, versions}], in their order
//   onSource(next) changes the source: a version keeps the panel's role and name, which pictureOf matches there
export function PanelHeader({ label, source, file, asset, version, linked, onSource }) {
  const onScreen = source.asset === asset.slug && source.version === version.number;
  const own = asset.versions.filter((v) => !v.draft || (source.asset === asset.slug && v.number === source.version));
  // the version on screen's pictures, listed when it has more than one
  const pictures = picturesOf(version);
  const several = pictures.length > 1;
  const selected = onScreen && file && several ? pictureKey(file) : versionKey(source.asset, source.version);
  const listed = [
    ...own.map((v) => versionKey(asset.slug, v.number)),
    ...linked.flatMap((l) => l.versions.map((v) => versionKey(l.slug, v.number))),
    ...(several ? pictures.map(pictureKey) : []),
  ];
  const name = (slug, n) => (slug === asset.slug ? `v${n}` : `${assetName(slug)} v${n}`);
  const choose = (picked) => {
    if (picked === null || picked === selected) return;
    const key = String(picked);
    if (key.startsWith("f:")) {
      const chosen = pictures.find((f) => pictureKey(f) === key);
      if (chosen) onSource(sourceOf(asset.slug, version.number, chosen));
      return;
    }
    const at = key.lastIndexOf("@");
    onSource({ ...source, asset: key.slice(2, at), version: Number(key.slice(at + 1)) });
  };
  const candidate = onScreen && file && isCandidate(file.role) ? file : null;
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2 sm:flex-nowrap">
      <Chip size="sm" variant="secondary" className="shrink-0">
        <Chip.Label>{label}</Chip.Label>
      </Chip>
      {/* 240 px, giving way from 640 px so Pick and Picked keep to its row */}
      <Select aria-label={`Panel ${label} source`} selectedKey={selected} onSelectionChange={choose} className="w-60 max-w-full min-w-0">
        <Select.Trigger className="h-8 min-h-0 items-center py-0">
          <Select.Value className="truncate" />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover className="w-72">
          <ListBox aria-label={`Panel ${label} sources`}>
            <ListBox.Section>
              <Header>Versions</Header>
              {own.map((v) => (
                <Item key={v.number} id={versionKey(asset.slug, v.number)} label={`v${v.number}`} description={versionWords(v)} />
              ))}
            </ListBox.Section>
            {linked.length > 0 && (
              <ListBox.Section>
                <Header>Linked</Header>
                {linked.flatMap((l) =>
                  l.versions.map((v) => (
                    <Item key={versionKey(l.slug, v.number)} id={versionKey(l.slug, v.number)} label={`${l.words} · ${name(l.slug, v.number)}`} description={versionWords(v)} />
                  )),
                )}
              </ListBox.Section>
            )}
            {several && (
              <ListBox.Section>
                <Header>{`Pictures of v${version.number}`}</Header>
                {pictures.map((f) => (
                  <Item key={pictureKey(f)} id={pictureKey(f)} label={f.name} description={f.role} />
                ))}
              </ListBox.Section>
            )}
            {/* a source the lists do not hold (a linked asset still being read, say) */}
            {!listed.includes(selected) && <Item id={selected} label={onScreen && file ? file.name : name(source.asset, source.version)} />}
          </ListBox>
        </Select.Popover>
      </Select>
      {candidate && <PickControl slug={asset.slug} version={version} file={candidate} />}
    </div>
  );
}

// the candidates of the version on screen that are pictures, A to D
export const pictureCandidates = (version) => {
  const pictures = picturesOf(version);
  return candidatesOf(version.files).filter((f) => pictures.includes(f)).slice(0, 4);
};
