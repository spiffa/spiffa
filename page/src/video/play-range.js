// Play this range (ui-spec.md section 33, Conversation for video threads): a video note's card asks the video viewer to
// play its frames in a loop, and the viewer, open already or once it opens, takes the ask once. The card is in the
// page's main chunk and the viewer in the video chunk, so the ask is kept here, outside both.

// the range asked for, [first, last] frames, until the viewer takes it
let asked = null;
const heard = new Set();

// askToPlay(range): the viewer plays `range` ([first, last]) in a loop, now if it is open, else once it opens
export function askToPlay(range) {
  asked = range;
  for (const fn of heard) fn();
}

// takePlay() → the range asked for, once, else null
export function takePlay() {
  const range = asked;
  asked = null;
  return range;
}

// onPlayAsked(fn): fn() now when a range waits, and at each ask from then on; answers the call that stops it
export function onPlayAsked(fn) {
  heard.add(fn);
  if (asked) fn();
  return () => heard.delete(fn);
}
