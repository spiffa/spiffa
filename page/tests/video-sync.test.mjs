// Two videos kept in time with each other (src/video/sync.js), with stand-ins for the <video> elements:
//   node --test page/tests/video-sync.test.mjs
import { test } from "node:test";
import assert from "node:assert/strict";
import { syncVideos } from "../src/video/sync.js";

const RATE = [24, 1];

// a <video> that takes only finite times, as the browser's does, and keeps the seeks it was asked for
function fakeVideo({ duration, currentTime = 0 }) {
  let time = currentTime;
  let each = null;
  return {
    duration,
    paused: false,
    seeking: false,
    playbackRate: 1,
    seeks: [],
    get currentTime() {
      return time;
    },
    set currentTime(to) {
      if (!Number.isFinite(to)) throw new TypeError("Failed to set the 'currentTime' property: The provided double value is non-finite.");
      this.seeks.push(to);
      time = to;
    },
    addEventListener() {},
    play: async () => {},
    requestVideoFrameCallback(call) {
      each = call;
      return 1;
    },
    cancelVideoFrameCallback() {
      each = null;
    },
    // the video presents the frame at mediaTime
    present(mediaTime) {
      each?.(0, { mediaTime });
    },
  };
}

test("a follower whose length is not known yet is left alone until it is", () => {
  const master = fakeVideo({ duration: 10 });
  const follower = fakeVideo({ duration: NaN });
  syncVideos(master, follower, { rateA: RATE, rateB: RATE });
  master.present(2);
  assert.deepEqual(follower.seeks, []);
  follower.duration = 10; // its metadata came
  master.present(2.5);
  assert.deepEqual(follower.seeks, [2.5]);
});

test("a follower that the master ran past stays at its end", () => {
  const master = fakeVideo({ duration: 10 });
  const follower = fakeVideo({ duration: 4, currentTime: 4 });
  syncVideos(master, follower, { rateA: RATE, rateB: RATE });
  master.present(4);
  master.present(6);
  assert.deepEqual(follower.seeks, []);
  master.present(1); // the master's loop
  assert.deepEqual(follower.seeks, [1]);
});
