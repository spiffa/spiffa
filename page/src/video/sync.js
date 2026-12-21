// Two videos played together in a comparison (ui-spec.md section 33, Compare): the follower keeps to the master's
// time, so the panels show the same moment; videos of different rates are compared by time. Paused, the viewer draws
// each panel's exact frame of that moment itself.

// how much the follower's playbackRate is nudged while it is within a frame-time of the master
const NUDGE = 0.02;

// syncVideos(master, follower, {rateA, rateB}) → stop(): on each frame the master presents (requestVideoFrameCallback),
// a follower off by more than a frame-time (the longer of the master's rate `rateA` and the follower's `rateB`, each
// [num, den]) seeks to the master's time and plays, ahead by what its last seek took, as the master plays on meanwhile;
// within that its playbackRate is the master's, nudged 2 % towards it. A master past the follower's end leaves the
// follower at its end, and a follower whose length is not known yet is left alone. stop() ends it and gives the follower
// the master's playbackRate.
export function syncVideos(master, follower, { rateA, rateB }) {
  const frameTime = Math.max(rateA[1] / rateA[0], rateB[1] / rateB[0]);
  // how long the follower's last seek took, in seconds
  let seekTime = 0;
  let call = master.requestVideoFrameCallback(function each(_, { mediaTime }) {
    call = master.requestVideoFrameCallback(each);
    // past the follower's end, or its duration NaN, as its metadata is not there yet
    if (master.paused || follower.seeking || !(mediaTime < follower.duration)) return;
    const off = follower.currentTime - mediaTime;
    if (Math.abs(off) > frameTime) {
      const asked = performance.now();
      follower.addEventListener("seeked", () => (seekTime = (performance.now() - asked) / 1000), { once: true });
      follower.currentTime = Math.min(mediaTime + seekTime * master.playbackRate, follower.duration);
      follower.playbackRate = master.playbackRate;
    } else {
      follower.playbackRate = master.playbackRate * (off > 0 ? 1 - NUDGE : off < 0 ? 1 + NUDGE : 1);
    }
    // a shorter follower that ended, then sought back by the master's loop: on again
    if (follower.paused) follower.play().catch(() => {});
  });
  return () => {
    master.cancelVideoFrameCallback(call);
    follower.playbackRate = master.playbackRate;
  };
}
