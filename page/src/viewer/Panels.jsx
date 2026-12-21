import { useEffect, useMemo, useRef, useState } from "react";
import { Button, Label, ProgressBar } from "@heroui/react";
import { TriangleExclamation } from "@gravity-ui/icons";
import { api, sentence } from "../api.js";
import { FittedPicture } from "../image/Panels.jsx";
import { openProfile } from "../render/panel.js";
import { StateCard } from "../ui.jsx";
import { clipProps } from "./compare.js";
import { cameraSender } from "./camera-sender.js";
import { amountWords } from "./sizes.js";
import { assetName } from "../project.js";

// The viewer's panels (ui-spec.md section 18, Panels): one PanelSlot per panel, each opening its panel from the panel
// pool (renderers.js) on a canvas of its own and drawing its source's content into it through the viewer's content
// (content.js load), all turned by the viewer's one camera rig (the wipe divider and the A/B flip's Chip are
// CompareControls.jsx's). A slot's load states show in the slot: the ProgressBar until the first frame, the StateCard of
// content that failed to load, and what the content's slot shows in their place (content.js useSlot: for a model, its
// picture, its light copy's cards and a file Spiffa has no bytes of).

// a panel's states (docs/automation.md, Panel states) that are not its content's words
const LOADING = { state: "loading", alert: null };
const READY = { state: "ready", alert: null };
const LOST = { state: "device-lost", alert: "The graphics device was lost" };

// the rig's camera as the panel takes it
const lens = ({ position, target, fov, projection, up }) => ({ position, target, fov, projection, ...(up && { up }) });

// onProgress(bytes) at most once a display frame, with the newest bytes (a file comes in thousands of chunks, and each
// would draw the viewer again); stop() drops one asked for and not given yet
function perFrame(onProgress) {
  let frame = 0;
  let newest = null;
  return {
    give(bytes) {
      newest = bytes;
      frame ||= requestAnimationFrame(() => {
        frame = 0;
        onProgress(newest);
      });
    },
    stop: () => cancelAnimationFrame(frame),
  };
}

function Loading({ label, progress }) {
  const known = progress?.total > 0;
  return (
    <div className="absolute inset-0 z-10 grid place-items-center p-6">
      <ProgressBar
        size="sm"
        isIndeterminate={!known}
        value={known ? progress.loaded : undefined}
        maxValue={known ? progress.total : undefined}
        valueLabel={known ? amountWords(progress) : undefined}
        className="w-full max-w-64"
      >
        <Label className="text-sm">{label}</Label>
        {known && <ProgressBar.Output className="text-xs text-muted tabular-nums" />}
        <ProgressBar.Track>
          <ProgressBar.Fill />
        </ProgressBar.Track>
      </ProgressBar>
    </div>
  );
}

// The slot of a content without a slot of its own (content.js useSlot): its source's version as the slot read it
// (`base`, null while it is read), loaded once it is in; a version it cannot read fails it
function plainSlot({ source, base, read, wanted, onScreen }) {
  const missing = (!onScreen && read?.of === wanted && read.error) || null;
  return {
    key: base ? "in" : "reading",
    role: source.role,
    look: null,
    wait: !base,
    refusal: missing,
    missing,
    canvas: `${assetName(source.asset)} v${source.version}`,
    failure: (e) => ({ title: "Couldn't load this view", description: `Spiffa couldn't read ${assetName(source.asset)} v${source.version}: ${sentence(e.message)}` }),
    loading: "Loading",
  };
}

// A panel's slot. source is {asset, version, role, profile} (profile null while the look it names is not known: the
// slot waits); `version` is the version on screen, whose live updates the slot takes when the source is that version
// (others it reads itself). ctx is the viewer's, for all its slots: {content, own (the content's state, content.js
// use), asset (the asset on screen, Viewer.jsx's), pool, rig, placed, seen, view (a ref of the view), host(index, h), say(label, panel), stop(h, error, override),
// lost(), again(), look(index, look), moved(), state(index, state), held() (whether spiffaViewer.step holds the clock)};
// moved() once the panel has drawn the camera it was sent. The content's
// slot (content.js useSlot; plainSlot without one) tells what the slot shows: {key (what it loads, in the run key),
// role (its file's), look (the look it draws, renderers.js: null for Spiffa's own Three.js, the same for two panels that
// draw one build, undefined while it is not known), wait (nothing loads yet: spiffaViewer.ready() waits), refusal
// (nothing loads and ready() fails with it), missing (a failure shown before anything loads), phase (a load state in
// place of the slot's), state ({state, alert}: the panel's state in place of its load's, such as a file with no bytes),
// picture ({file, of, local, alt}: a picture of version `of` shown with no panel, image/Panels.jsx FittedPicture's),
// host (what the content keeps on the host),
// options (what load takes besides), canvas (the canvas's name), card (shown in the canvas's place), foot (at the
// canvas's foot), failure(error) ({title, description} of content that failed to load), loading (the ProgressBar's
// label), loadingView (shown in the ProgressBar's place while the content loads), roles (the header's)}. The host h
// it gives the viewer, content.js's view, is {label, panel, shown, send, stopped, role, roles, box (the slot's
// element, which shows whichever canvas draws the panel: its own, or the one an override view, a renderer export or a
// stand-in hides it behind), picture} and what the content keeps on it. The slot's load state goes to onPhase(index,
// phase); `together` is the viewer's answer, whether the panel shares its look's canvas with the other panel
// (undefined while the viewer cannot tell yet: the panel waits). Its canvas holds `clip` (compare.js clips),
// `header(picture, roles)` (told whether the panel shows a picture, and the slot's roles) and `overlay` show over it,
// B's header at the right while the 2 panels are `stacked` in one place. `hits`: the viewer's notes need hits on the
// panel (Pin mode, or pins on it), so its panel builds their index in idle time (render/panel.js indexHits); data-hits
// says so. Its state (docs/automation.md, Panel states: {state, alert}) is its slot's own (the content slot's `state`),
// else its load's: a device `lost` comes before it, and the viewer's `over` (a view that stopped, or the content's,
// such as panel A's look with no build) takes the place of one drawn. It is on the slot's element as data-spiffa-state,
// and goes to ctx.state(index, state).
export function PanelSlot({ index, label, source, slug, version, view, attempt, together, clip, stacked, ctx, onPhase, lost, over, header, overlay, hits, className }) {
  const { content } = ctx;
  const slot = useRef(null);
  const canvas = useRef(null);
  // the host of the panel the slot opened last
  const opened = useRef(null);
  const [phase, setPhase] = useState("loading");
  const [failure, setFailure] = useState(null);
  const [progress, setProgress] = useState(null);
  // the version as this slot reads it: the one on screen, else its own read
  const onScreen = source.asset === slug && source.version === version.number;
  const wanted = `${source.asset}@${source.version}`;
  const [read, setRead] = useState(null);
  useEffect(() => {
    if (onScreen) return undefined;
    let live = true;
    setRead(null);
    api("GET", `/api/assets/${source.asset}/-/versions/${source.version}`).then(
      (v) => live && setRead({ of: wanted, version: v }),
      (e) => live && setRead({ of: wanted, error: e }),
    );
    return () => {
      live = false;
    };
    // wanted names the source's version
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wanted, onScreen]);
  const base = onScreen ? version : read?.of === wanted ? read.version : null;
  const own = (content.useSlot ?? plainSlot)({ index, label, source, version, base, read, wanted, onScreen, view, ctx });
  const run = `${wanted}:${own.key}:${attempt}:${together}`;
  // a picture's run shows once its FittedPicture says so (settle(error?))
  const pictureShown = useMemo(() => {
    let settle;
    const promise = new Promise((resolve, reject) => (settle = (e) => (e ? reject(e) : resolve())));
    return { promise, settle };
  }, [run]);

  useEffect(() => onPhase(index, own.phase ?? phase), [index, phase, own.phase, onPhase]);

  // the slot's look (null: Spiffa's own Three.js; undefined while it is not known), and none once the slot goes
  useEffect(() => ctx.look(index, own.look), [ctx, index, own.look]);
  useEffect(() => () => ctx.look(index, undefined), [ctx, index]);

  // the panel: opened from the pool on a fresh canvas for each run, and the content drawn into it with the rig's camera
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const h = { label, panel: null, send: null, role: own.role, roles: [own.role], box: slot.current, ...own.host };
    opened.current = h;
    ctx.host(index, h);
    setPhase("loading");
    setProgress(null);
    setFailure(null);
    if (!own.picture && (own.wait || own.refusal || together === undefined)) {
      // nothing loads: spiffaViewer.ready() waits while the content's slot waits or the viewer cannot tell yet whether the
      // panel shares its look's canvas, and fails with the slot's refusal
      let next;
      h.shown = own.refusal ? Promise.reject(own.refusal) : new Promise((resolve) => (next = resolve));
      h.shown.catch(() => {});
      return () => {
        controller.abort();
        next?.();
      };
    }
    const progressed = perFrame((bytes) => !signal.aborted && setProgress(bytes));
    // the content opens the panel from the pool (no profile: Spiffa's own Three.js), which takes the rig's camera
    // changes from then on, and draws the camera the rig has once it has its place
    const open = async (profile, settings = {}) => {
      h.panel = await ctx.pool.open(profile ?? (await openProfile("three")), canvas.current, settings, {
        onLost: () => !signal.aborted && ctx.lost(),
        // the GPU refused a frame of the panel's (render/gpu-errors.js): the view stops, as with any frame that failed
        onGpuError: (e) => !signal.aborted && ctx.stop(h, e),
        onProgress: progressed.give,
        together,
      });
      if (signal.aborted) return h.panel;
      // once spiffaViewer.step has held the clock, a panel made anew (setView, Reload, Try again, a panel added) starts
      // held too, before its stage is made, so its stage and stand move only by steps
      if (ctx.held()) h.panel.setClock(0);
      h.send = cameraSender(h.panel, lens, {
        drew: () => !signal.aborted && ctx.moved(),
        after: () => !signal.aborted && ctx.say(label, h.panel),
        failed: (e) => !signal.aborted && ctx.stop(h, e),
      });
      if (ctx.placed.current) await h.panel.setCamera(lens(ctx.rig.current.get()));
      return h.panel;
    };
    // the first view of the first content in, for the panel's own shape: its slot's, which shows it whichever canvas
    // draws it (one hidden behind an override view has no size); else the rig's camera
    let placedHere = false;
    const place = async (info) => {
      placedHere = true;
      h.info = info;
      if (ctx.placed.current) return h.panel.setCamera(lens(ctx.rig.current.get()));
      const { clientWidth: width, clientHeight: height } = slot.current;
      const rig = ctx.rig.current;
      // the named view or the bookmark the address chose (Viewer.jsx presetCamera), else the content's first view
      const { preset } = ctx.view.current;
      const named = preset ? ctx.presetCamera(preset, h) : null;
      rig.set(named ?? content.frame(info, { aspect: width && height ? width / height : ctx.aspect(), projection: rig.get().projection }));
      ctx.placed.current = true;
      ctx.seen.current = rig.get();
      return undefined;
    };
    const show = async () => {
      const info = await content.load(h, source, { signal, onProgress: progressed.give, open, place, ctx, ...own.options });
      if (signal.aborted || !info) return;
      if (!placedHere) await place(info);
      // a frame the GPU refused (render/gpu-errors.js) is a view that stopped, its model loaded: the viewer's Alert
      await h.panel.settle().catch((e) => {
        if (!e?.gpu) throw e;
        ctx.stop(h, e);
      });
    };
    // a picture shows with no panel, once it is drawn or its card shows
    h.picture = Boolean(own.picture);
    h.shown = own.picture ? pictureShown.promise : show();
    h.shown.then(
      () => {
        if (signal.aborted) return;
        setPhase("shown");
        ctx.say(label, h.panel);
        ctx.host(index, h);
      },
      (e) => {
        if (signal.aborted) return;
        setFailure(e);
        setPhase("failed");
      },
    );
    return () => {
      controller.abort();
      progressed.stop();
      h.shown
        .catch(() => {})
        .then(() => h.panel && ctx.pool.release(h.panel))
        .then(() => ctx.host(index, null, h));
    };
    // run names the source, what the content loads, the attempt and whether the panel shares its look's canvas
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [run]);

  // the hits' index, once the panel shows and the notes need hits on it
  useEffect(() => {
    if (hits && phase === "shown") opened.current?.panel?.indexHits().catch(() => {});
  }, [hits, phase]);

  const again = () => ctx.again();
  const shows = clip[1] > clip[0];
  const failed = own.missing || (phase === "failed" && failure);
  const loaded = own.state ?? (failed ? { state: "model-failed", alert: own.failure(failed).title } : phase === "shown" ? READY : LOADING);
  const { state, alert } = lost ? LOST : over && loaded.state === "ready" ? over : loaded;
  useEffect(() => {
    ctx.state(index, { state, alert });
  }, [ctx, index, state, alert]);
  return (
    <div
      ref={slot}
      data-panel={label}
      data-spiffa-state={state}
      data-hits={hits ? "on" : undefined}
      role="group"
      aria-label={`Panel ${label}`}
      className={`relative min-h-0 min-w-0 ${className}`}
    >
      {/* the panel's canvases: its own, and the stand-in or override view's it puts after it; or its picture, fitted
          under the header */}
      <div className="absolute inset-0" {...clipProps(clip)}>
        {own.picture ? (
          <div data-picture={own.picture.alt} className="absolute inset-0 grid px-2 pt-12 pb-2">
            <FittedPicture key={run} file={own.picture.file} of={own.picture.of} local={own.picture.local} onShown={pictureShown.settle} />
          </div>
        ) : (
          <canvas key={run} ref={canvas} role="img" aria-label={own.canvas} className="absolute inset-0 size-full" />
        )}
      </div>
      {/* over the canvas, as clipped as it: the content's layers, the notes layer and the pins */}
      {shows && overlay && (
        <div className="pointer-events-none absolute inset-0 z-10" style={clipProps(clip).style}>
          {overlay}
        </div>
      )}
      {/* over the slot's cards, which leave room for it, so a panel that failed or waits can still change its source */}
      {header && (
        <div className={`absolute top-2 z-20 ${stacked && index === 1 ? "right-2" : "left-2"} max-w-[calc(100%-1rem)]`}>
          {header(Boolean(own.picture), own.roles ?? null)}
        </div>
      )}
      {shows && own.foot}
      {shows && (own.card || failed) && (
        <div className={`absolute inset-0 z-10 grid place-items-center overflow-auto bg-surface-secondary p-4 ${header ? "pt-12" : ""}`}>
          {own.card ?? (
            <StateCard icon={TriangleExclamation} tone="danger" {...own.failure(own.missing || failure)}>
              <Button size="sm" onPress={again}>
                Try again
              </Button>
            </StateCard>
          )}
        </div>
      )}
      {shows && phase === "loading" && !own.card && !own.missing && !own.picture && (own.loadingView ?? <Loading label={own.loading} progress={progress} />)}
    </div>
  );
}
