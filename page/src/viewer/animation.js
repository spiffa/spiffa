// A model's clips, played by one clock for every panel (ui-spec.md section 25): Spiffa owns the clock, the
// clips and the rest pose. createAnimationClock is the clock; useAnimation drives it, poses each panel through its
// panel's setPose each frame (render/panel.js: Spiffa's AnimationMixer, then the look's poseModel under its rules) and
// keeps the pose in the address (url.js: clip, t, play, speed, loop, shapes, mo). AnimationBar.jsx draws it.
import { useEffect, useRef, useState } from "react";
import { toast } from "@heroui/react";
import { holdMode } from "./automation.js";

// the speeds offered, and one step of ← and → while paused
export const SPEEDS = [0.25, 0.5, 1];
export const STEP = 1 / 30;
// the scrub Slider's range across the clip
export const SCRUB = 1000;
// why a recorded legacy build's panel stays at the rest pose
export const LEGACY_POSE = "This recorded build keeps its own pose: switch to Three.js to play clips";
// the muted line of a look that names no ruled shapes
export const NO_RULED = "This look does not say which shapes its rules drive: those follow the rules";
export const noClip = (clip) => `No clip ${clip}`;
// Go to this note's view on a panel whose model lacks the note's clip (ui-spec.md section 18, Pins)
export const noClipShown = (clip) => `This version has no clip ${clip}: showing the rest pose`;

// "wave · 2.00 s", and "1.24 / 2.00 s"
export const clipWords = ({ name, duration }) => `${name} · ${duration.toFixed(2)} s`;
export const timeWords = (time, duration) => `${time.toFixed(2)} / ${duration.toFixed(2)} s`;

// createAnimationClock() → {get(), set(patch), advance(dt), onChange(fn)}. The state is {clip (null: the rest pose),
// duration (the clip's, s), time, playing, speed, loop}. set(patch) changes it as a jump: another clip starts at 0
// unless the patch gives a time. advance(dt) adds dt·speed while a clip plays and answers how far it went: at the
// clip's end it wraps with loop on, else it stops there and stops playing. onChange(fn) hears fn(state, jump) after
// each change, jump false for an advance, and answers the call that stops it.
export function createAnimationClock() {
  let state = { clip: null, duration: 0, time: 0, playing: false, speed: 1, loop: true };
  const heard = new Set();
  const emit = (jump) => heard.forEach((fn) => fn(state, jump));
  return {
    get: () => state,
    set(patch) {
      const next = { ...state, ...patch };
      if ("clip" in patch && patch.clip !== state.clip && !("time" in patch)) next.time = 0;
      if (next.clip === null) Object.assign(next, { time: 0, playing: false });
      state = next;
      emit(true);
    },
    advance(dt) {
      const { clip, duration, time, playing, speed, loop } = state;
      if (!playing || clip === null || !(duration > 0)) return 0;
      const step = dt * speed;
      if (time + step < duration) state = { ...state, time: time + step };
      else if (loop) state = { ...state, time: (time + step) % duration };
      else {
        state = { ...state, time: duration, playing: false };
        emit(false);
        return duration - time;
      }
      emit(false);
      return step;
    },
    onChange(fn) {
      heard.add(fn);
      return () => heard.delete(fn);
    },
  };
}

// the morph names a panel's look rules (its ruledMorphs, a list or a function of the model's root), null when the look
// names none; kept on the host
export function ruledOf(h) {
  if (!("ruled" in h)) {
    const r = h.found?.ruled ?? null;
    h.ruled = typeof r === "function" ? r(h.panel.objects().roots[0]) : r;
  }
  return h.ruled;
}

// whether the panel's look rules its shapes: it draws a look with poseModel (a recorded legacy build has none)
const ruling = (h) => h.rules && !h.ref?.legacy;

// the pose a panel takes ({clip, time, morphs, shapes, dt?}, render/panel.js setPose) at the clock's `state`, with
// the address's `shapes` and `mo`: a recorded legacy build stays at the rest pose; a model without the clip at the rest
// pose with the shapes; else the clip at the clock's time, with the look's rules (the shapes they leave alone from mo,
// all of them when the look names none) or the manual weights. The rest pose never calls poseModel. dt only with an
// advance of the clock.
function poseOf(h, { clip, time }, { shapes, mo }, dt) {
  if (h.ref?.legacy) return { clip: null };
  const rules = shapes !== "manual" && ruling(h);
  const ruled = rules ? (ruledOf(h) ?? []) : [];
  const morphs = Object.fromEntries(Object.entries(mo).filter(([name]) => !ruled.includes(name)));
  const some = Object.keys(morphs).length > 0;
  if (clip === null || !h.clips.some((c) => c.name === clip)) return some ? { clip: null, morphs, shapes: "manual" } : { clip: null };
  return { clip, time, morphs, shapes: rules ? "rules" : "manual", ...(dt !== undefined && { dt }) };
}

const REST = JSON.stringify({ clip: null });
const keyOf = ({ dt, ...pose }) => JSON.stringify(pose);

// sends poses to a panel, only the newest while one is on its way: advances passed over add their dt, and a jump
// among them makes the pose sent a jump; a jump to the pose the last jump sent, with no advance since, is not sent
// again (a panel starts at the rest pose). A jump after an advance to the same pose is sent: it settles the look there.
// posed(jump) after each pose the panel took.
function poser(panel, failed, posed) {
  let next = null;
  let busy = false;
  let sent = REST; // the last jump's pose, null once an advance went after it
  return async (pose) => {
    if (pose.dt === undefined && !next && keyOf(pose) === sent) return;
    if (!next) next = pose;
    else if (pose.dt !== undefined && next.dt !== undefined) next = { ...pose, dt: next.dt + pose.dt };
    else next = { ...pose, dt: undefined };
    if (busy) return;
    busy = true;
    while (next) {
      const { dt, ...rest } = next;
      next = null;
      sent = dt === undefined ? keyOf(rest) : null;
      await panel.setPose(dt === undefined ? rest : { ...rest, dt }).then(() => posed(dt === undefined), failed);
    }
    busy = false;
  };
}

// useAnimation(host) → the clips of the panels on screen and what the bar and the keys do with them. `host` is the
// viewer's (Viewer.jsx): view, viewRef, onView, hosts, hostsChanged, stop, and moved(rest), which hears each pose a
// panel took as a camera drawn (rest after a jump), so the pins follow the surface (Pins.jsx). Each panel's host keeps
// the pose it was last asked for as `posed` (setPose's), which a note made on it keeps (media.js notePose).
export function useAnimation({ view, viewRef, onView, hosts, hostsChanged, stop, moved }) {
  const clockRef = useRef(null);
  if (!clockRef.current) {
    clockRef.current = createAnimationClock();
    clockRef.current.set({ clip: view.clip, time: view.t, playing: view.play, speed: view.speed, loop: view.loop });
  }
  const clock = clockRef.current;
  const senders = useRef(new WeakMap());
  // the clock held by spiffaViewer.step (or from the start by capture mode's hold=1): display frames no longer move it,
  // only steps do
  const held = useRef(holdMode(location.search));

  // the panels on screen with a model in (each host keeps its model's clips and morphs, model.js load)
  const shown = () => hosts.current.filter((h) => h?.panel && !h.stopped && h.clips);

  // every panel posed at the clock's time; dt the clock's advance this frame, none on a jump
  const poseAll = (dt) => {
    const state = clock.get();
    for (const h of shown()) {
      let send = senders.current.get(h.panel);
      if (!send) senders.current.set(h.panel, (send = poser(h.panel, (e) => stop(h, e), moved)));
      h.posed = poseOf(h, state, viewRef.current, dt);
      send(h.posed);
    }
  };
  const poseRef = useRef(poseAll);
  poseRef.current = poseAll;

  // Go to this note's view on a panel not in yet: its clip is checked once its model is ({clip, index}; null: none)
  const asked = useRef(null);
  // the rest pose, with a toast, where the panel asked of (asked) has its model in without the clip asked for
  const checkAsked = () => {
    const h = asked.current && hosts.current[asked.current.index];
    if (!h?.clips) return;
    const { clip } = asked.current;
    asked.current = null;
    if (clip === clock.get().clip && !h.clips.some((c) => c.name === clip)) {
      toast(noClipShown(clip));
      onView({ clip: null, t: 0, play: false });
      clock.set({ clip: null });
    }
  };

  // the clips of every panel, each once in the order the panels list them, with the first panel's length; the morph
  // names likewise; whether every panel is a recorded legacy build; the panels' looks' rules
  const [clips, setClips] = useState([]);
  const [morphs, setMorphs] = useState([]);
  const [legacy, setLegacy] = useState(false);
  const [rules, setRules] = useState({ any: false, ruled: [], unnamed: false });
  useEffect(() => {
    const panels = shown();
    const byName = new Map();
    for (const c of panels.flatMap((h) => h.clips)) if (!byName.has(c.name)) byName.set(c.name, c);
    const list = [...byName.values()];
    setClips((old) => (JSON.stringify(old) === JSON.stringify(list) ? old : list));
    const names = [...new Set(panels.flatMap((h) => h.morphs ?? []))];
    setMorphs((old) => (old.join("\n") === names.join("\n") ? old : names));
    setLegacy(panels.length > 0 && panels.every((h) => h.ref?.legacy));
    const ruled = panels.filter(ruling);
    const next = { any: ruled.length > 0, ruled: [...new Set(ruled.flatMap((h) => ruledOf(h) ?? []))], unnamed: ruled.some((h) => ruledOf(h) === null) };
    setRules((old) => (JSON.stringify(old) === JSON.stringify(next) ? old : next));
    const duration = byName.get(clock.get().clip)?.duration ?? 0;
    if (duration !== clock.get().duration) clock.set({ duration });
    checkAsked();
    poseAll();
    // hosts is the viewer's ref, and poseAll reads it as it is then
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hostsChanged]);

  // the frames while a clip plays: each advances the clock by the time since the last and poses every panel with that
  // advance; a jump of the clock poses them at once. Where it stops at the clip's end, the address hears it.
  useEffect(() => {
    let frame = 0;
    let last = 0;
    const tick = (now) => {
      if (!clock.get().playing || held.current) {
        frame = 0;
        return;
      }
      const step = last ? clock.advance((now - last) / 1000) : 0;
      last = now;
      if (step > 0) poseRef.current(step);
      if (!clock.get().playing) {
        frame = 0;
        // stopped at the clip's end: a jump there settles every panel as a reload at that t would
        poseRef.current();
        onView({ play: false, t: clock.get().time });
        return;
      }
      frame = requestAnimationFrame(tick);
    };
    const off = clock.onChange((state, jump) => {
      if (jump) poseRef.current();
      if (state.playing && !frame && !held.current) {
        last = 0;
        frame = requestAnimationFrame(tick);
      }
    });
    if (clock.get().playing) frame = requestAnimationFrame(tick);
    return () => {
      off();
      cancelAnimationFrame(frame);
    };
    // onView is the viewer's for its life
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const durationOf = (clip) => clips.find((c) => c.name === clip)?.duration ?? 0;
  // the clock's change, and the address's
  const change = (patch, words) => {
    clock.set(patch);
    onView(words);
  };
  const choose = (clip) => change({ clip, duration: durationOf(clip), time: 0, ...(clip === null && { playing: false }) }, { clip, t: 0, ...(clip === null && { play: false }) });
  const names = [null, ...clips.map((c) => c.name)];
  const by = (n) => {
    const i = names.indexOf(clock.get().clip) + n;
    if (i < 0 || i >= names.length) return false;
    choose(names[i]);
    return true;
  };
  const toggle = () => {
    const { clip, playing, time, duration, loop } = clock.get();
    if (clip === null || legacy) return false;
    const from = !playing && !loop && time >= duration ? 0 : time;
    change({ playing: !playing, time: from }, { play: !playing, t: from });
    return true;
  };
  const step = (n) => {
    const { clip, playing, time, duration } = clock.get();
    if (clip === null || playing || legacy) return false;
    const t = Math.min(duration, Math.max(0, time + n * STEP));
    change({ time: t }, { t });
    return true;
  };
  const shapes = view.shapes === "manual" || !rules.any ? "manual" : "rules";

  return {
    clock,
    clips,
    legacy,
    shapes,
    // the shape sliders: under the look's rules those it leaves alone (every one when a look names none, with NO_RULED)
    sliders: shapes === "manual" ? morphs : rules.unnamed ? morphs : morphs.filter((m) => !rules.ruled.includes(m)),
    unnamed: shapes === "rules" && rules.unnamed,
    hasRules: rules.any,
    // the muted line in a panel's header: a recorded legacy build's, or a model without the clip
    note(h) {
      if (!h?.clips) return null;
      if (h.ref?.legacy) return LEGACY_POSE;
      const { clip } = view;
      return clip !== null && !h.clips.some((c) => c.name === clip) ? noClip(clip) : null;
    },
    choose,
    toggle,
    scrub: (v) => change({ time: (v / SCRUB) * clock.get().duration }, { t: (v / SCRUB) * clock.get().duration }),
    setSpeed: (speed) => change({ speed }, { speed }),
    setLoop: (loop) => change({ loop }, { loop }),
    setShapes(next) {
      onView({ shapes: next === "manual" ? "manual" : null });
      poseAll();
    },
    setMorph(name, weight) {
      onView({ mo: { ...viewRef.current.mo, [name]: weight } });
      poseAll();
    },
    // Go to this note's view (ui-spec.md section 18, Pins): the note's pose ({clip, time, shapes, morphs?}; none: the
    // rest pose) paused on every panel, with its shapes and morphs; where the panel of that index has its model in
    // without the clip, the rest pose with a toast (checkAsked), and where it is not in yet, once it is
    goTo(pose, index) {
      const at = pose ? { clip: pose.clip, t: pose.time, play: false, shapes: pose.shapes === "manual" ? "manual" : null, mo: pose.morphs ?? {} } : { clip: null, t: 0, play: false };
      onView(at);
      clock.set({ clip: at.clip, duration: durationOf(at.clip), time: at.t, playing: false });
      asked.current = pose ? { clip: pose.clip, index } : null;
      checkAsked();
    },
    // spiffaViewer.setView's clip keys (the view `next`), on the clock as the address would set it
    fromView(next) {
      clock.set({ clip: next.clip, duration: durationOf(next.clip), time: next.t, playing: next.play, speed: next.speed, loop: next.loop });
      poseAll();
    },
    // the clock's time and whether it plays now, which the address has only while it is paused
    live: () => ({ t: clock.get().time, play: clock.get().playing }),
    // spiffaViewer.step: the clock held from now on, then moved on by `seconds`: a playing clip advances, every panel
    // posed with that advance as dt; a paused one, or one that stops at its end, posed where it is
    step(seconds) {
      held.current = true;
      const was = clock.get().playing;
      const advanced = clock.advance(seconds);
      if (was && !clock.get().playing) {
        poseAll();
        onView({ play: false, t: clock.get().time });
      } else if (advanced > 0) {
        poseAll(advanced);
      } else {
        poseAll();
      }
    },
    // K plays and pauses; on the canvas ↑ and ↓ the previous and next clip, ← and → a step while paused
    key(name) {
      if (clips.length === 0) return false;
      if (name === "k") return toggle();
      if (legacy) return false;
      if (name === "ArrowUp") return by(-1);
      if (name === "ArrowDown") return by(1);
      if (name === "ArrowLeft") return step(-1);
      if (name === "ArrowRight") return step(1);
      return false;
    },
  };
}
