// The listening room's engine (ui-spec.md section 34): every sound decoded into an AudioBuffer of one
// AudioContext (decodeAudioData resamples it to the context's rate) and played on that context's clock. A play starts
// two AudioBufferSourceNodes at the same moment, the current sound and the last other one, each through its own gain;
// a switch only moves the gains, an equal-power crossfade over FADE at one moment, so the playhead never moves and
// nothing is silent between. A sound not decoded yet is decoded first while the current one plays on, then switched to.
// The loop is the sources' own loopStart and loopEnd. Decoded audio stays within a budget: an LRU drops the least
// recently heard buffer that is not playing (decoding again when it is wanted).
//
// A sound shorter than the playhead says nothing while the playhead runs on: a play ends at the end of the longest
// sound heard since the playhead last started from 0 (any number of shorter ones switched to in a row), and a play from
// that end starts again from 0. A sound that cannot be fetched or decoded is told to the onError listeners, once per
// try.
//
// createEngine({budgetBytes}) → {load(id, url, size?), has(id), play(at?), pause(), playing(), seek(t), time(),
// switchTo(id), current(), setGain(id, db), setLoop(range|null), onTime(fn) → off, onError(fn(id, error)) → off,
// budget(), decodedBytes(), output, dispose()}. `output` is the GainNode everything plays through, for a test's
// AnalyserNode.

import { dbToGain } from "./levels.js";

// the crossfade's length, and how far ahead of the clock a start or a crossfade is put so it is never late
const FADE = 0.04;
const LEAD = 0.01;
// how far before its end a sound shorter than the playhead starts, so it says nothing
const SHORT_END = 0.01;
// the decoded-audio budgets: a phone's, and a computer's
export const PHONE_BUDGET = 200 * 1024 ** 2;
export const BUDGET = 1024 ** 3;
const PHONE = "(max-width: 767px), (pointer: coarse)";
// the points of a crossfade's gain curves
const CURVE_POINTS = 64;

// equalPowerGains(progress) → [a, b]: the gains of the sound faded out and the one faded in at `progress` (0 to 1)
// of a crossfade, whose powers add to one
export function equalPowerGains(progress) {
  return [Math.cos((progress * Math.PI) / 2), Math.sin((progress * Math.PI) / 2)];
}

// positionAt({at, offset}, now, loop?) → seconds: the playhead of a play started at clock time `at` from `offset`
// seconds, at clock time `now`; within `loop` ([start, end]) once it passes its end, when it started before that end,
// as an AudioBufferSourceNode loops.
export function positionAt({ at, offset }, now, loop = null) {
  const p = offset + Math.max(0, now - at);
  if (!loop || offset >= loop[1] || p < loop[1]) return p;
  return loop[0] + ((p - loop[0]) % (loop[1] - loop[0]));
}

// where a sound of `duration` seconds starts at the playhead `position`: there, or just before its end when it is
// shorter, so it says nothing
export const startOffset = (position, duration) => (position < duration ? position : Math.max(0, duration - SHORT_END));

// where a play from the playhead `position` starts, when the longest sound playing lasts `end` seconds: from 0 once
// the playhead is at that end (within SHORT_END) and no loop is on, else from the playhead
export const replayFrom = (position, end, loop) => (!loop && position >= end - SHORT_END ? 0 : position);

// planEvictions(entries [{id, bytes, lastHeard, playing}], budget) → the ids to drop, least recently heard first,
// until the rest fits the budget; one playing is never dropped
export function planEvictions(entries, budget) {
  let total = entries.reduce((sum, e) => sum + e.bytes, 0);
  const evicted = [];
  for (const e of entries.filter((e) => !e.playing).sort((a, b) => a.lastHeard - b.lastHeard)) {
    if (total <= budget) break;
    evicted.push(e.id);
    total -= e.bytes;
  }
  return evicted;
}

const bytesOf = (buffer) => buffer.length * buffer.numberOfChannels * 4;

export function createEngine({ budgetBytes } = {}) {
  const budget = budgetBytes ?? (matchMedia(PHONE).matches ? PHONE_BUDGET : BUDGET);
  const ctx = new AudioContext();
  const output = ctx.createGain();
  output.connect(ctx.destination);

  // id → {url, size, buffer, bytes, decoding, lastHeard}, and id → the gain in dB it plays at
  const sources = new Map();
  const gains = new Map();
  // id → {source, level, fade}: the sounds playing now, at most the current one and the last other one
  const voices = new Map();
  const listeners = new Set();
  const failures = new Set();
  let heard = 0;
  let current = null;
  let previous = null;
  // the sound a switch waits for, so only the last asked for is switched to
  let wanted = null;
  // the playhead while paused, and the play while playing: {at, offset, before}, `before` the play it took over from
  // until `at`
  let position = 0;
  let schedule = null;
  let wantsPlay = false;
  let loop = null;
  let fadeEnd = 0;
  let frame = 0;
  // the length of the longest sound heard since the playhead last started from 0
  let reach = 0;

  const durationOf = (id) => sources.get(id)?.buffer?.duration ?? Infinity;
  const decodedLength = (id) => sources.get(id)?.buffer?.duration ?? 0;
  // where a play ends: the end of the longest sound heard since the playhead last started from 0, the current one and
  // the last other one among them, so a run of shorter sounds switched to never cuts the play short
  const end = () => Math.max(reach, decodedLength(current), decodedLength(previous));
  const hearLength = (id) => {
    reach = Math.max(reach, decodedLength(id));
  };
  // the loop within the current sound
  const loopNow = () => (loop ? [loop[0], Math.min(loop[1], durationOf(current))] : null);
  const time = () => {
    if (!schedule) return position;
    const now = ctx.currentTime;
    return positionAt(now < schedule.at && schedule.before ? schedule.before : schedule, now, loopNow());
  };
  const notify = () => {
    const t = time();
    listeners.forEach((fn) => fn(t));
  };
  const hear = (id) => {
    const s = sources.get(id);
    if (s) s.lastHeard = ++heard;
  };

  // the sound `id` stopped at clock time `when` (now: 0), its nodes let go once it has
  function stopVoice(id, when = 0) {
    const v = voices.get(id);
    if (!v) return;
    voices.delete(id);
    v.source.onended = () => v.fade.disconnect();
    v.source.stop(when);
  }

  // a sound started at clock time `at` from the playhead `offset`, heard at `gain`
  function startVoice(id, at, offset, gain) {
    const { buffer } = sources.get(id);
    const source = new AudioBufferSourceNode(ctx, { buffer });
    const range = loopNow();
    if (range) Object.assign(source, { loop: true, loopStart: range[0], loopEnd: Math.min(range[1], buffer.duration) });
    const level = new GainNode(ctx, { gain: dbToGain(gains.get(id) ?? 0) });
    const fade = new GainNode(ctx, { gain });
    source.connect(level).connect(fade).connect(output);
    source.start(at, startOffset(offset, buffer.duration));
    voices.set(id, { source, level, fade });
  }

  // the current sound and the last other one started together from the playhead `from` (In when a loop is on and it
  // is past Out); the play before stays the playhead's until the new one starts
  function start(from) {
    const at = ctx.currentTime + LEAD;
    const range = loopNow();
    const offset = range && from >= range[1] ? range[0] : from;
    if (offset === 0) reach = 0;
    hearLength(current);
    hearLength(previous);
    for (const id of [...voices.keys()]) stopVoice(id, at);
    schedule = { at, offset, before: schedule && { ...schedule, before: null } };
    startVoice(current, at, offset, 1);
    if (previous && previous !== current && sources.get(previous)?.buffer) startVoice(previous, at, offset, 0);
    fadeEnd = at;
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(tick);
    notify();
  }

  function tick() {
    if (!schedule) return;
    if (!loop && time() >= end()) {
      position = end();
      halt();
      wantsPlay = false;
      notify();
      return;
    }
    notify();
    frame = requestAnimationFrame(tick);
  }

  function halt() {
    for (const id of [...voices.keys()]) stopVoice(id);
    schedule = null;
    cancelAnimationFrame(frame);
  }

  // drops decoded buffers until `incoming` more bytes fit, never the current sound's, `keep`'s or one still fading out
  function evict(incoming, keep) {
    const fading = ctx.currentTime < fadeEnd;
    const playing = (id) => id === current || id === keep || (fading && voices.has(id));
    const entries = [...sources].filter(([, s]) => s.buffer).map(([id, s]) => ({ id, bytes: s.bytes, lastHeard: s.lastHeard, playing: playing(id) }));
    for (const id of planEvictions(entries, budget - incoming)) {
      stopVoice(id);
      sources.get(id).buffer = null;
    }
  }

  // the sound `id` decoded, within the budget
  function decode(id) {
    const s = sources.get(id);
    if (s.buffer) return Promise.resolve();
    s.decoding ??= (async () => {
      const largest = Math.max(0, ...[...sources.values()].map((o) => o.bytes ?? 0));
      evict(s.bytes ?? s.size ?? largest, id);
      const res = await fetch(s.url);
      if (!res.ok) throw new Error(`The server answered ${res.status} ${res.statusText}`);
      const buffer = await ctx.decodeAudioData(await res.arrayBuffer());
      s.bytes = bytesOf(buffer);
      evict(s.bytes, id);
      s.buffer = buffer;
    })().catch((e) => {
      failures.forEach((fn) => fn(id, e));
      throw e;
    }).finally(() => {
      s.decoding = null;
    });
    return s.decoding;
  }

  // from the current sound to `id` at one moment: the gains crossfade, the playhead runs on
  function crossfade(id) {
    const at = Math.max(ctx.currentTime + LEAD, fadeEnd);
    if (!voices.has(id)) startVoice(id, at, positionAt(schedule, at, loopNow()), 0);
    const out = voices.get(current);
    const into = voices.get(id);
    const curves = [new Float32Array(CURVE_POINTS), new Float32Array(CURVE_POINTS)];
    for (let i = 0; i < CURVE_POINTS; i++) [curves[0][i], curves[1][i]] = equalPowerGains(i / (CURVE_POINTS - 1));
    out?.fade.gain.setValueCurveAtTime(curves[0], at, FADE);
    into.fade.gain.setValueCurveAtTime(curves[1], at, FADE);
    for (const other of [...voices.keys()]) if (other !== id && other !== current) stopVoice(other, at);
    fadeEnd = at + FADE;
  }

  const engine = {
    output,
    // registers the sound `id` at `url` (`size`: its decoded bytes when known) and decodes it
    load(id, url, size) {
      if (!sources.has(id)) sources.set(id, { url, size, buffer: null, bytes: null, decoding: null, lastHeard: 0 });
      return decode(id);
    },
    has: (id) => Boolean(sources.get(id)?.buffer),
    // plays from `at` seconds, else from the playhead, once the current sound is decoded (a sound that cannot be
    // decoded does not play)
    async play(at) {
      if (at !== undefined) engine.seek(at);
      wantsPlay = true;
      await ctx.resume();
      if (!current || schedule) return;
      try {
        await decode(current);
      } catch {
        // told to the onError listeners; nothing plays
        wantsPlay = false;
        return;
      }
      if (!wantsPlay || schedule) return;
      position = replayFrom(position, end(), loop);
      start(position);
    },
    pause() {
      wantsPlay = false;
      if (!schedule) return;
      position = time();
      halt();
      notify();
    },
    playing: () => schedule !== null,
    seek(t) {
      position = Math.max(0, t);
      if (schedule) start(position);
      else notify();
    },
    time,
    // switches to the sound `id` (loaded) once it is decoded, the current one playing on meanwhile
    // (a sound that cannot be decoded rejects, told to the onError listeners, and a play asked for before anything
    // played is called off)
    async switchTo(id) {
      wanted = id;
      try {
        await decode(id);
      } catch (e) {
        if (wanted === id && !schedule) wantsPlay = false;
        throw e;
      }
      if (wanted !== id || id === current) return;
      hear(current);
      hear(id);
      hearLength(current);
      hearLength(id);
      if (schedule) crossfade(id);
      previous = current;
      current = id;
      if (wantsPlay && !schedule) start((position = replayFrom(position, end(), loop)));
    },
    current: () => current,
    // the gain in dB the sound `id` plays at, loaded or not
    setGain(id, db) {
      if ((gains.get(id) ?? 0) === db) return;
      gains.set(id, db);
      voices.get(id)?.level.gain.setTargetAtTime(dbToGain(db), ctx.currentTime, 0.01);
    },
    setLoop(range) {
      if ((range ?? null)?.join() === loop?.join()) return;
      const t = time();
      loop = range;
      if (schedule) start(t);
    },
    onTime(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    onError(fn) {
      failures.add(fn);
      return () => failures.delete(fn);
    },
    budget: () => budget,
    decodedBytes: () => [...sources.values()].reduce((sum, s) => sum + (s.buffer ? s.bytes : 0), 0),
    dispose() {
      halt();
      listeners.clear();
      failures.clear();
      sources.clear();
      ctx.close();
    },
  };
  return engine;
}
