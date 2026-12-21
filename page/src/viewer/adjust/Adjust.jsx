import { useContext, useEffect, useId, useRef, useState, useSyncExternalStore } from "react";
import { Button, Card, Kbd, Label, ListBox, Select, Switch, TextArea, ToggleButton, ToggleButtonGroup, Tooltip } from "@heroui/react";
import { Minus, Plus } from "@gravity-ui/icons";
import { api, PENDING_POLL } from "../../api.js";
import { noteDraftKey, noteDraftOf } from "../../notes/keys.js";
import { sendFailed, unansweredWords } from "../../notes/send.js";
import { Actions, ComposerHint } from "../../Thread.jsx";
import { pending } from "../../ui.jsx";
import { LABELS } from "../compare.js";
import { noteCamera } from "../media.js";
import { alongAxis, gizmoPaths, handleLength, stretch, sweep, turnAbout, turnedAxes } from "./gizmo.js";
import { clampScale, dot, eulerXYZDeg, minus, mirror, placementOf, quatToBlender, readoutCm } from "./math.js";
import { moved, partsOn, partsRead, readParts, sendAdjust, sendParts, tenth } from "./parts.js";
import { newId } from "../../ids.js";

// Adjust (ui-spec.md section 18, "Adjust"): a version's parts, as its parts file (role parts) names
// them, moved, turned and sized with mirroring, by the handles over a panel (AdjustLayer, gizmo.js) and the Card beside
// the viewer (AdjustCard), and sent as a thread whose anchor carries each part's change in glTF's and Blender's axes
// (math.js placementOf). The parts move in the panel's own models (render/panel.js setParts), so in every profile and
// override view. A version's unsent changes are its server draft, new:<slug>/<n>:adjust:<clientId>, made at its first
// change with the clientId its Send goes with, so a reload restores them and a retried Send finds the thread the first
// made: data {mirror, parts: {<name>: {t, q, s}}}, each part's change in the model's glTF space (a move, a turn about
// its pivot and a size), and `unanswered` from the moment Send goes until its answer, when the anchor sent is the
// draft's. Adjust works on this asset's versions: on panel A, the version on screen, or on the panel last pressed on;
// the handles show on the panel the pointer is over, for that panel's version. What is not drawn (the parts file, the
// parts on a panel's model, the Send and its words) is parts.js's.

// the handles' modes, with their keys; the steps a turn takes, in degrees; the turns, each about one of a part's axes
const MODES = [
  ["move", "Move", "W"],
  ["turn", "Turn", "E"],
  ["size", "Size", "R"],
];
const KEYS = { w: "move", e: "turn", r: "size" };
const STEPS = [45, 15, 5, 1];
const TURNS = [
  ["main", "Twist"],
  ["side", "Swing"],
  ["forward", "Out–in"],
];
// each axis's handle in a token's colour, as the axes of a 3D tool are red, green and blue
const TONES = { side: "stroke-danger", main: "stroke-success", forward: "stroke-accent" };
// a part's change before any: no move, no turn, its own size
const STILL = { t: [0, 0, 0], q: [0, 0, 0, 1], s: 1 };
// what the Card says while its change may be on the server and cannot change, and on a panel of another asset
const UNANSWERED = unansweredWords("Reset all to drop it");
const ELSEWHERE = "Adjust works on this asset's versions";

// the key of the Adjust draft of version n of `asset` in memory now (keys.js noteDraftKey, kind adjust), undefined for
// none
const draftKeyOf = (asset, n) =>
  api.drafts.keys().findLast((key) => {
    const of = noteDraftOf(key, "adjust");
    return of?.asset === asset && of.version === n;
  });

// ---- The state Adjust keeps in the viewer

// useAdjust({allowed, slug, version, sources, hosts, phases, viewOf}) → what the Toolbar, the layers over the panels and
// the Card share: `allowed` whether the viewer has notes (the asset page), `version` the version on screen, whose parts
// file shows the Toolbar's Adjust, `sources` the panels' and `hosts` their hosts (Panels.jsx PanelSlot), `phases` their
// load states, viewOf(h) what a panel shows, as a note's anchor keeps it.
export function useAdjust({ allowed, slug, version, sources, hosts, phases, viewOf }) {
  const [on, setOn] = useState(false);
  // the panel the Card works on (the last pressed on), and the one under the pointer
  const [pressed, setPressed] = useState(0);
  const [over, setOver] = useState(null);
  // the part chosen, the handles' mode, the step a turn takes, whether the handles are hidden, the draft being sent
  const [part, setPart] = useState(null);
  const [mode, setMode] = useState("move");
  const [step, setStep] = useState(15);
  const [hidden, setHidden] = useState(false);
  const [sending, setSending] = useState(null);
  // a parts file read draws again
  const [, setRead] = useState(0);
  // the Mirror switch of each version (by its number) while it has no draft that keeps it: on until turned off
  const [mirrors, setMirrors] = useState({});
  const keys = useSyncExternalStore(api.drafts.subscribe, api.drafts.keys);
  // the Adjust a reload left on the version on screen opens once, unless Adjust was turned on or off first
  const restored = useRef(false);
  const shown = allowed && version.files.some((f) => f.role === "parts");
  // Adjust is on only while the version on screen offers it
  const active = on && shown;

  // each panel as Adjust sees it: whether it shows this asset, its version's parts file and the parts on its model once
  // it is in, the reason Adjust cannot work there, and its version's draft
  const targets = sources.map((source, index) => {
    const h = hosts[index];
    const mine = source.asset === slug;
    const file = mine ? (h?.parts ?? null) : null;
    const entry = file && partsRead(file.hash);
    const ready = phases[index] === "shown" && Boolean(h?.panel) && !h.stopped;
    const resolved = ready && entry?.def ? partsOn(h.panel, entry.def) : null;
    const key = mine ? draftKeyOf(slug, source.version) : undefined;
    const draft = key ? api.drafts.peek(key) : undefined;
    return { index, source, h, mine, file, error: entry?.error ?? resolved?.error ?? null, resolved: resolved?.parts ? resolved : null, key, draft };
  });
  // the panels' parts files, each read again every PENDING_POLL while it cannot be read (a connection that dropped, say)
  const hashes = [...new Set(targets.flatMap((t) => (t.file ? [t.file.hash] : [])))].join(" ");
  useEffect(() => {
    if (!shown) return undefined;
    let live = true;
    const timers = new Set();
    const read = (hash) =>
      readParts(hash).then(() => {
        if (!live) return;
        setRead((n) => n + 1);
        if (partsRead(hash).failed) timers.add(setTimeout(() => read(hash), PENDING_POLL));
      });
    for (const hash of hashes.split(" ").filter(Boolean)) read(hash);
    return () => {
      live = false;
      for (const timer of timers) clearTimeout(timer);
    };
  }, [shown, hashes]);
  const waiting = shown && keys.some((key) => noteDraftOf(key, "adjust")?.asset === slug && noteDraftOf(key, "adjust").version === version.number);
  useEffect(() => {
    if (!waiting || restored.current) return;
    restored.current = true;
    setOn(true);
  }, [waiting]);

  const index = pressed < targets.length ? pressed : 0;
  // the reason Adjust cannot work on the version on screen, once it is known: panel A's, while it shows that version (a
  // candidate in another panel whose file lacks a part's node leaves Adjust on, for the panels it fits)
  const [a] = targets;
  const reason = a?.mine && a.source.version === version.number ? a.error : null;

  // the change of the draft of target t's version, made at its first change: next(draft) → draft; changeData's
  // next(data) → data
  function change(t, next) {
    const key = draftKeyOf(slug, t.source.version) ?? noteDraftKey(slug, t.source.version, "adjust", newId());
    const now = api.drafts.peek(key) ?? { body: "", asset: slug, version: t.source.version, anchor: null, data: { mirror: mirrorOf(t), parts: {} } };
    api.drafts.put(key, next(now));
  }
  const changeData = (t, next) => change(t, (draft) => ({ ...draft, data: next(draft.data) }));
  // the Mirror switch of target t's version
  const mirrorOf = (t) => t.draft?.data?.mirror ?? mirrors[t.source.version] ?? true;
  // a draft with no part moved and no note goes, with its clientId, whatever its Mirror
  function tidy(t) {
    const key = draftKeyOf(slug, t.source.version);
    const draft = key && api.drafts.peek(key);
    if (draft && !draft.body.trim() && !Object.keys(draft.data?.parts ?? {}).length) api.drafts.remove(key);
  }
  // a part's partner, whose change mirrors its own while the mirror switch is on (across the body's middle plane, x = 0:
  // a parts file with mirrorX)
  const partnerOf = (t, name, data) => {
    const partner = data.mirror && t.resolved.mirrorX ? t.resolved.byName.get(name)?.mirror : null;
    return partner && t.resolved.byName.has(partner) ? partner : null;
  };
  const deltaOf = (t, name) => t?.draft?.data?.parts?.[name] ?? STILL;
  function setDelta(t, name, delta) {
    changeData(t, (data) => {
      const parts = { ...data.parts, [name]: delta };
      const partner = partnerOf(t, name, data);
      if (partner) parts[partner] = mirror(delta);
      return { ...data, parts };
    });
  }

  return {
    on: active,
    targets,
    index,
    // the panel the handles show on: the one under the pointer, else the Card's
    handlesAt: over ?? index,
    part,
    mode,
    step,
    hidden,
    sending,
    setSending,
    deltaOf,
    setDelta,
    // the Toolbar's Adjust, while the version on screen has a parts file
    button: shown
      ? {
          on: active,
          reason,
          onChange(next) {
            restored.current = true;
            setOn(next);
          },
        }
      : undefined,
    // the panel under the pointer (null: none), and the one a press went down on
    point: (at) => active && setOver(at),
    press: (at) => active && at !== null && setPressed(at),
    // W, E and R choose the handles and show them, Esc hides them: true for a key Adjust took
    key(e) {
      if (!active) return false;
      const next = KEYS[e.key.toLowerCase()];
      if (next) {
        setMode(next);
        setHidden(false);
        return true;
      }
      if (e.key !== "Escape" || hidden || !part) return false;
      setHidden(true);
      return true;
    },
    choose(name) {
      setPart(name);
      setHidden(false);
    },
    setMode(next) {
      setMode(next);
      setHidden(false);
    },
    setStep,
    hide: () => setHidden(true),
    // a turn of the chosen part by one step about one of its axes (an Out–in turns the right side's parts the other
    // way, so + turns either side's out)
    turn(t, axis, sign) {
      const p = t.resolved.byName.get(part);
      const delta = deltaOf(t, part);
      const side = axis === "forward" && p.pivot[0] < 0 ? -1 : 1;
      setDelta(t, part, { ...delta, q: turnAbout(delta.q, turnedAxes(p.axes, delta.q)[axis], sign * side * step) });
    },
    mirrorOf,
    setMirror(t, next) {
      setMirrors((old) => ({ ...old, [t.source.version]: next }));
      if (!draftKeyOf(slug, t.source.version)) return;
      changeData(t, (data) => ({ ...data, mirror: next }));
      tidy(t);
    },
    setBody(t, body) {
      change(t, (draft) => ({ ...draft, body }));
      tidy(t);
    },
    // the chosen part back, with its partner while the mirror switch is on
    resetPart(t) {
      changeData(t, (data) => {
        const parts = { ...data.parts };
        delete parts[part];
        const partner = partnerOf(t, part, data);
        if (partner) delete parts[partner];
        return { ...data, parts };
      });
      tidy(t);
    },
    // every part back; a change whose Send got no answer goes whole, with its clientId
    resetAll(t) {
      if (t.draft?.data?.unanswered) api.drafts.remove(t.key);
      else {
        changeData(t, (data) => ({ ...data, parts: {} }));
        tidy(t);
      }
    },
    // the anchor of target t's draft as Send makes it: the camera and view of its panel, and each part it moved
    anchorOf(t, draft) {
      const { mirror: mirrored = true, parts = {} } = draft.data ?? {};
      const placed = {};
      for (const p of t.resolved.parts) if (parts[p.name] && moved(parts[p.name])) placed[p.name] = placementOf(p, parts[p.name]);
      const adjust = { mirror: mirrored && t.resolved.mirrorX, parts: placed };
      return { kind: "model", camera: noteCamera(t.h.panel.getCamera()), view: viewOf(t.h), adjust };
    },
  };
}

// ---- The handles over a panel

// The handles of the chosen part over the panel of that index (in its overlay, as clipped as its canvas), on the panel
// the pointer is over, drawn from the panel's camera (panelOf(), measured again after each camera it drew, subscribe as
// Pins.jsx's) in the mode chosen; a drag on one moves, turns or sizes the part along that axis. The panel shows its
// version's changes (render/panel.js setParts) while Adjust is on.
export function AdjustLayer({ adjust, index, panelOf, subscribe }) {
  const t = adjust.targets[index];
  const panel = t?.resolved ? t.h.panel : null;
  const box = useRef(null);
  const drag = useRef(null);
  // the gizmo drawn now: gizmoPaths' {centre, handles}, with the axes, length, pivot and camera it was drawn with
  const [shape, setShape] = useState(null);

  // the panel's parts as its version's draft moves them, and none once Adjust is off or the panel goes
  const parts = t?.draft?.data?.parts ?? {};
  const list = panel ? t.resolved.parts.filter((p) => parts[p.name]).map((p) => ({ nodes: p.nodes, pivot: p.pivot, ...parts[p.name] })) : [];
  const listKey = JSON.stringify(list);
  useEffect(() => {
    if (panel) sendParts(panel, list);
    // listKey names the list
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [panel, listKey]);
  useEffect(() => () => panel && sendParts(panel, []), [panel]);

  const name = adjust.part;
  const partDef = t?.resolved?.byName.get(name) ?? null;
  const fixed = Boolean(t?.draft?.data?.unanswered) || (t?.key !== undefined && adjust.sending === t.key);
  const shows = Boolean(panel && partDef && adjust.handlesAt === index && !adjust.hidden && !fixed);
  const delta = adjust.deltaOf(t, name);
  const deltaKey = JSON.stringify(delta);
  useEffect(() => {
    if (!shows) {
      setShape(null);
      return undefined;
    }
    let frame = 0;
    const measure = () => {
      frame = 0;
      const p = panelOf();
      if (!p || !box.current?.clientHeight) return;
      const camera = p.getCamera();
      const pivot = partDef.pivot.map((v, i) => v + delta.t[i]);
      const axes = turnedAxes(partDef.axes, delta.q);
      const length = handleLength(camera, pivot, box.current.clientHeight);
      const paths = gizmoPaths(adjust.mode, { centre: pivot, axes, length }, (points) => p.project(points));
      setShape(paths && { ...paths, axes, length, pivot, camera });
    };
    const ask = () => (frame ||= requestAnimationFrame(measure));
    ask();
    const unsubscribe = subscribe(ask);
    const observer = new ResizeObserver(ask);
    observer.observe(box.current);
    return () => {
      unsubscribe();
      observer.disconnect();
      cancelAnimationFrame(frame);
    };
    // deltaKey names the delta
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shows, panelOf, subscribe, partDef, deltaKey, adjust.mode]);

  const spotOf = (e) => {
    const r = box.current.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };
  const onDown = (e, axis) => {
    if (e.button !== 0 || !shape) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    const from = spotOf(e);
    const facing = dot(shape.axes[axis], minus(shape.camera.position, shape.pivot)) > 0;
    drag.current = { axis, mode: adjust.mode, from, last: from, start: delta, shape, facing, turned: 0 };
  };
  const onMove = (e) => {
    const d = drag.current;
    if (!d) return;
    const now = spotOf(e);
    const direction = d.shape.axes[d.axis];
    let next;
    if (d.mode === "move") {
      const tip = d.shape.handles.find((h) => h.axis === d.axis).tip;
      const metres = alongAxis(d.shape.centre, tip, d.shape.length, [now.x - d.from.x, now.y - d.from.y]);
      next = { ...d.start, t: d.start.t.map((v, i) => v + direction[i] * metres) };
    } else if (d.mode === "turn") {
      d.turned += sweep(d.shape.centre, d.last, now, d.facing);
      d.last = now;
      next = { ...d.start, q: turnAbout(d.start.q, direction, d.turned) };
    } else next = { ...d.start, s: clampScale(d.start.s * stretch(d.shape.centre, d.from, now)) };
    adjust.setDelta(t, name, next);
  };
  const onUp = () => (drag.current = null);

  return (
    <div ref={box} className="absolute inset-0">
      {shape && (
        <svg aria-hidden className="absolute inset-0 size-full overflow-visible">
          {shape.handles.map(({ axis, d }) => (
            <g key={axis} data-handle={axis} fill="none" strokeLinecap="round" strokeLinejoin="round">
              <path d={d} className="stroke-background" strokeWidth={5} />
              <path d={d} className={TONES[axis]} strokeWidth={3} />
              {/* a wider stroke to take hold of, seen by the pointer only */}
              <path
                d={d}
                stroke="transparent"
                strokeWidth={16}
                className="cursor-grab active:cursor-grabbing"
                style={{ pointerEvents: "stroke", touchAction: "none" }}
                onPointerDown={(e) => onDown(e, axis)}
                onPointerMove={onMove}
                onPointerUp={onUp}
                onPointerCancel={onUp}
              />
            </g>
          ))}
          <circle cx={shape.centre.x} cy={shape.centre.y} r={4} className="fill-foreground stroke-background" strokeWidth={2} />
        </svg>
      )}
    </div>
  );
}

// ---- The Card

// The readout of a part's change: its move forward, up and to its left, in centimetres; its turn as Blender's XYZ
// Euler angles; its size
function Readout({ delta }) {
  const { forward, up, left } = readoutCm(delta.t);
  const [x, y, z] = eulerXYZDeg(quatToBlender(delta.q));
  return (
    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
      <dt className="text-muted">Move</dt>
      <dd className="tabular-nums">
        {[`Forward ${tenth(forward)} cm`, `Up ${tenth(up)} cm`, `Left ${tenth(left)} cm`].map((words, i) => (
          <span key={words.split(" ")[0]} className="whitespace-nowrap">
            {i > 0 && " · "}
            {words}
          </span>
        ))}
      </dd>
      <dt className="text-muted">Turn</dt>
      <dd className="tabular-nums">
        {`X ${tenth(x)}° Y ${tenth(y)}° Z ${tenth(z)}°`}
        <span className="text-muted"> in Blender's axes</span>
      </dd>
      <dt className="text-muted">Size</dt>
      <dd className="tabular-nums">{delta.s.toFixed(2)}</dd>
    </dl>
  );
}

// The Adjust Card (ui-spec.md section 18, "Adjust") of the panel Adjust works on (adjust.index), in the right column or
// under the canvas: the part, the handles' mode, Mirror, the turns in steps, the readout, the resets, a note and Send.
// `many`: more than one panel shows, so it names its panel; onSent(thread, index) after Send.
export function AdjustCard({ adjust, many, onSent }) {
  const actions = useContext(Actions);
  const title = useId();
  const steps = useId();
  const sendRef = useRef(null);
  const t = adjust.targets[adjust.index];
  if (!t) return null;
  const { source, resolved, draft, key } = t;
  const header = (
    <div className="flex flex-wrap items-baseline justify-between gap-2">
      <h3 id={title} className="text-sm font-medium">
        Adjust
      </h3>
      {many && <span className="text-xs text-muted">{`Panel ${LABELS[t.index]} · ${t.mine ? "" : `${source.asset} `}v${source.version}`}</span>}
    </div>
  );
  const say = (words) => (
    <Card role="region" aria-labelledby={title} className="gap-3 p-4" data-viewer-keys="off">
      {header}
      <p className="text-sm text-muted">{words}</p>
    </Card>
  );
  if (!t.mine) return say(ELSEWHERE);
  if (!t.file) return say(`v${source.version} has no parts file`);
  if (t.error) return say(t.error);
  if (!resolved) return say("The parts show once the model is in");

  const part = resolved.byName.get(adjust.part) ?? null;
  const delta = adjust.deltaOf(t, part?.name);
  const sending = key !== undefined && adjust.sending === key;
  const unanswered = Boolean(draft?.data?.unanswered) && !sending;
  const fixed = sending || unanswered;
  const mirrored = adjust.mirrorOf(t) && resolved.mirrorX;
  const canSend = Object.values(draft?.data?.parts ?? {}).some(moved) && !sending;

  const send = async () => {
    if (!canSend) return;
    adjust.setSending(key);
    try {
      onSent(await sendAdjust(key, actions, (d) => adjust.anchorOf(t, d)), t.index);
    } catch (e) {
      sendFailed("adjustment", e, () => sendRef.current());
    }
    adjust.setSending(null);
  };
  sendRef.current = send;
  const onKeyDown = (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
      e.preventDefault();
      send();
    }
  };

  return (
    <Card role="region" aria-labelledby={title} className="gap-3 p-4" data-viewer-keys="off">
      {header}
      <Select
        placeholder="Choose a part"
        variant="secondary"
        fullWidth
        selectedKey={part?.name ?? null}
        onSelectionChange={(name) => name !== null && adjust.choose(String(name))}
      >
        <Label>Part</Label>
        <Select.Trigger>
          <Select.Value />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover>
          <ListBox aria-label="Parts">
            {resolved.parts.map((p) => (
              <ListBox.Item key={p.name} id={p.name} textValue={p.name}>
                {p.name}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            ))}
          </ListBox>
        </Select.Popover>
      </Select>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <ToggleButtonGroup
          aria-label="Handles"
          size="sm"
          selectionMode="single"
          disallowEmptySelection
          selectedKeys={[adjust.mode]}
          onSelectionChange={(keys) => {
            const [next] = [...keys];
            if (next) adjust.setMode(next);
          }}
        >
          {MODES.map(([id, name, letter], i) => (
            <Tooltip key={id} delay={300}>
              <ToggleButton id={id} aria-keyshortcuts={letter}>
                {i > 0 && <ToggleButtonGroup.Separator />}
                {name}
              </ToggleButton>
              <Tooltip.Content className="flex items-center gap-2">
                {name}
                <Kbd>
                  <Kbd.Content>{letter}</Kbd.Content>
                </Kbd>
              </Tooltip.Content>
            </Tooltip>
          ))}
        </ToggleButtonGroup>
        <Switch size="sm" isSelected={mirrored} isDisabled={fixed || !resolved.mirrorX} onChange={(next) => adjust.setMirror(t, next)}>
          <Switch.Content>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>
            <Label className="text-sm">Mirror</Label>
          </Switch.Content>
        </Switch>
      </div>
      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span id={steps} className="text-sm">
            Turn in steps
          </span>
          <ToggleButtonGroup
            aria-labelledby={steps}
            size="sm"
            selectionMode="single"
            disallowEmptySelection
            selectedKeys={[String(adjust.step)]}
            onSelectionChange={(keys) => {
              const [next] = [...keys];
              if (next) adjust.setStep(Number(next));
            }}
          >
            {STEPS.map((n, i) => (
              <ToggleButton key={n} id={String(n)}>
                {i > 0 && <ToggleButtonGroup.Separator />}
                {`${n}°`}
              </ToggleButton>
            ))}
          </ToggleButtonGroup>
        </div>
        <div className="grid grid-cols-3 gap-2">
          {TURNS.map(([axis, name]) => (
            <div key={axis} className="flex flex-wrap items-center gap-1">
              <span className="w-full text-xs text-muted">{name}</span>
              {[
                [-1, "−", Minus],
                [1, "+", Plus],
              ].map(([sign, mark, Icon]) => (
                <Button
                  key={mark}
                  size="sm"
                  variant="secondary"
                  isIconOnly
                  aria-label={`${name} ${mark}`}
                  isDisabled={!part || fixed}
                  onPress={() => adjust.turn(t, axis, sign)}
                >
                  <Icon aria-hidden />
                </Button>
              ))}
            </div>
          ))}
        </div>
      </div>
      {part ? <Readout delta={delta} /> : <p className="text-sm text-muted">Choose a part to move, turn or size it.</p>}
      <div className="flex flex-wrap gap-2">
        <Button size="sm" variant="tertiary" isDisabled={!part || fixed || !moved(delta)} onPress={() => adjust.resetPart(t)}>
          Reset part
        </Button>
        <Button size="sm" variant="tertiary" isDisabled={sending || !Object.keys(draft?.data?.parts ?? {}).length} onPress={() => adjust.resetAll(t)}>
          Reset all
        </Button>
        <Button size="sm" variant="tertiary" isDisabled={!part || adjust.hidden} onPress={adjust.hide}>
          Hide handles
        </Button>
      </div>
      <TextArea
        aria-label="Note"
        placeholder="Leave a note"
        rows={2}
        fullWidth
        variant="secondary"
        value={draft?.body ?? ""}
        readOnly={fixed}
        onChange={(e) => adjust.setBody(t, e.target.value)}
        onKeyDown={onKeyDown}
      />
      {unanswered && <p className="text-sm text-muted">{UNANSWERED}</p>}
      <div className="flex flex-wrap items-center gap-2">
        {key && <ComposerHint draftKey={key} verb="Send" />}
        <Button size="sm" className="ms-auto" isPending={sending} isDisabled={!canSend} onPress={send}>
          {pending("Send")}
        </Button>
      </div>
    </Card>
  );
}
