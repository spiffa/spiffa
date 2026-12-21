// Channels (ui-spec.md section 29, Toolbar): one channel of the picture shown as grey, by an SVG feColorMatrix filter
// on the canvas element, so the drawing itself never changes. The filters work in sRGB, so a channel's value is the
// grey's value, as the readout reads it.

// the channels the toolbar offers, in its order, with their names; rgb is the picture as it is
export const CHANNELS = [
  ["rgb", "RGB"],
  ["r", "Red"],
  ["g", "Green"],
  ["b", "Blue"],
  ["a", "Alpha"],
];

// each channel's matrix: its value as red, green and blue; the colour channels keep the alpha, so transparent parts
// still show the checker, and alpha shows as opaque grey
const MATRICES = {
  r: "1 0 0 0 0  1 0 0 0 0  1 0 0 0 0  0 0 0 1 0",
  g: "0 1 0 0 0  0 1 0 0 0  0 1 0 0 0  0 0 0 1 0",
  b: "0 0 1 0 0  0 0 1 0 0  0 0 1 0 0  0 0 0 1 0",
  a: "0 0 0 1 0  0 0 0 1 0  0 0 0 1 0  0 0 0 0 1",
};

// channelFilter(ch) → the CSS filter that shows channel `ch` ("url(#spiffa-ch-r)"); '' for rgb or none
export const channelFilter = (ch) => (MATRICES[ch] ? `url(#spiffa-ch-${ch})` : "");

// The filters, once on the page: an SVG of no size with the defs spiffa-ch-r, -g, -b and -a
export function ChannelFilters() {
  return (
    <svg aria-hidden className="absolute size-0" focusable="false">
      <defs>
        {Object.entries(MATRICES).map(([ch, values]) => (
          <filter key={ch} id={`spiffa-ch-${ch}`} colorInterpolationFilters="sRGB">
            <feColorMatrix type="matrix" values={values} />
          </filter>
        ))}
      </defs>
    </svg>
  );
}
