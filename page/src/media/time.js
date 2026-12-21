// A video's and a sound's time (ui-spec.md sections 33 and 34), the same as Go's internal/media rate.go:
// frames count from 0 on the review timeline at `rate`, [num, den] frames in den seconds, and a frame's time is its
// start.
// tests/time.test.mjs pins each to Go's on internal/media/testdata/time.json.

// when frame n starts, in seconds
export const frameSeconds = (n, [num, den]) => (n * den) / num;

// the frame on screen at `seconds`: the last that starts at or before it, give or take a nanosecond of rounding
export const frameAt = (seconds, [num, den]) => Math.floor((seconds * num) / den + 1e-9);

// the rate in frames per second to 3 decimals, trailing zeros dropped: "24", "29.97", "23.976"
export const rateLabel = ([num, den]) => String(Math.round((num / den) * 1000) / 1000);

const two = (n) => String(n).padStart(2, "0");

// a time as [h:]mm:ss.mmm: "02:13.040", "1:02:05.500"
export function formatTime(seconds) {
  const ms = Math.round(seconds * 1000);
  const [h, m, s] = [Math.floor(ms / 3_600_000), Math.floor(ms / 60_000) % 60, Math.floor(ms / 1000) % 60];
  const rest = `${two(m)}:${two(s)}.${String(ms % 1000).padStart(3, "0")}`;
  return h > 0 ? `${h}:${rest}` : rest;
}
