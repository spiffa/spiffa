// The rows of the timeline's thread markers (ui-spec.md section 33, Timeline; TimelineMarkers.jsx): markers that would
// cover one another go in rows of their own, so each can be chosen.

// a marker's circle's width, and the room kept clear round it, in CSS pixels
const CIRCLE = 20;
const ROOM = 4;

// rowsOf(markers, count, width) → each marker's row from 0, by index: the first row where neither its circle nor its
// bar reaches a marker already there, the markers taken from the first frame on, on a row `width` CSS pixels wide
export function rowsOf(markers, count, width) {
  const x = (n) => ((n + 0.5) / count) * width;
  // each row's right end so far, in CSS pixels
  const ends = [];
  const rows = new Array(markers.length);
  markers
    .map((m, i) => ({ m, i }))
    .sort((a, b) => a.m.first - b.m.first || a.m.n - b.m.n)
    .forEach(({ m, i }) => {
      const from = x(m.first) - CIRCLE / 2 - ROOM;
      const to = Math.max(x(m.first) + CIRCLE / 2, x(m.last));
      const row = ends.findIndex((end) => end <= from);
      rows[i] = row >= 0 ? row : ends.length;
      ends[rows[i]] = to;
    });
  return rows;
}
