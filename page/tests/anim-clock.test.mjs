// The animation bar's one clock (src/viewer/animation.js createAnimationClock; ui-spec.md section 25, "One clock"):
//   node --test page/tests/anim-clock.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { createAnimationClock } from "../src/viewer/animation.js";

const near = (a, b) => assert.ok(Math.abs(a - b) < 1e-9, `${a} is not ${b}`);

test("at speed 0.5, a second of play advances the clip half a second, and advance answers that", () => {
  const clock = createAnimationClock();
  clock.set({ clip: "wave", duration: 2, speed: 0.5, playing: true });
  near(clock.advance(1), 0.5);
  near(clock.get().time, 0.5);
});

test("with loop on, the time wraps at the clip's end: 2.1 s on a 2.0 s clip is 0.1 s, and it plays on", () => {
  const clock = createAnimationClock();
  clock.set({ clip: "wave", duration: 2, time: 1.9, playing: true });
  near(clock.advance(0.2), 0.2);
  near(clock.get().time, 0.1);
  assert.equal(clock.get().playing, true);
});

test("with loop off, the time stops at the clip's end and the clock stops playing", () => {
  const clock = createAnimationClock();
  clock.set({ clip: "wave", duration: 2, time: 1.9, loop: false, playing: true });
  near(clock.advance(0.5), 0.1);
  near(clock.get().time, 2);
  assert.equal(clock.get().playing, false);
  assert.equal(clock.advance(0.5), 0);
});

test("a paused clock, or one at the rest pose, does not advance", () => {
  const clock = createAnimationClock();
  clock.set({ clip: "wave", duration: 2, time: 1 });
  assert.equal(clock.advance(1), 0);
  clock.set({ clip: null, playing: true });
  assert.equal(clock.advance(1), 0);
  assert.equal(clock.get().time, 0);
});

test("another clip starts at 0 unless a time comes with it", () => {
  const clock = createAnimationClock();
  clock.set({ clip: "wave", duration: 2, time: 1.5 });
  clock.set({ clip: "idle", duration: 1 });
  assert.equal(clock.get().time, 0);
  clock.set({ clip: "wave", duration: 2, time: 0.25 });
  assert.equal(clock.get().time, 0.25);
  clock.set({ speed: 0.25 });
  assert.equal(clock.get().time, 0.25);
});

test("onChange hears each change with the state and whether it was a jump, until it is let go", () => {
  const clock = createAnimationClock();
  const heard = [];
  const stop = clock.onChange((state, jump) => heard.push([state.time, jump]));
  clock.set({ clip: "wave", duration: 2, playing: true });
  clock.advance(0.5);
  stop();
  clock.advance(0.5);
  assert.deepEqual(heard, [
    [0, true],
    [0.5, false],
  ]);
});
