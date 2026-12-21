import { useEffect, useRef, useState } from "react";
import { Chip } from "@heroui/react";
import { guideBoxes, zoneBoxes, zoneId } from "./guides.js";

// The guides over a video's frame (ui-spec.md section 33, Guides), in an SVG over the frame as it is letterboxed in its
// frame area: Title safe a 1 px dashed accent line, Action safe a solid one, the 9:16 crop's outside at 60 % of the
// background, and each UI zone's outside shaded warning at 20 % with its name in a small Chip.

// an SVG path of the whole frame with the box cut out of it (filled even-odd: the frame outside the box)
const outside = ({ x, y, w, h }) => `M0 0H1V1H0Z M${x} ${y}h${w}v${h}h${-w}Z`;

// Guides({size, shown, zones}): the frame `size` ([w, h] pixels), the guides' ids `shown` (guides.js GUIDES' and
// zoneId's), the file's meta.uiZones `zones`. It fills the frame area and draws within the frame's letterboxed place.
export default function Guides({ size: [w, h], shown, zones }) {
  const ref = useRef(null);
  const [place, setPlace] = useState(null);
  useEffect(() => {
    const el = ref.current;
    const measure = () => {
      const scale = Math.min(el.clientWidth / w, el.clientHeight / h);
      setPlace({ left: (el.clientWidth - w * scale) / 2, top: (el.clientHeight - h * scale) / 2, width: w * scale, height: h * scale });
    };
    const watch = new ResizeObserver(measure);
    watch.observe(el);
    return () => watch.disconnect();
  }, [w, h]);

  const on = new Set(shown);
  const { title, action, crop916 } = guideBoxes(w, h);
  const named = zoneBoxes(zones, w, h).filter((z) => on.has(zoneId(z.name)));
  const line = { fill: "none", stroke: "var(--accent)", strokeWidth: 1, vectorEffect: "non-scaling-stroke" };
  const svg = "absolute inset-0 size-full overflow-visible";
  return (
    <div ref={ref} aria-hidden className="pointer-events-none absolute inset-0">
      {place && (
        <div className="absolute" style={place}>
          <svg viewBox="0 0 1 1" preserveAspectRatio="none" className={svg}>
            {on.has("crop") && crop916 && <path data-guide="crop" d={outside(crop916)} fillRule="evenodd" fill="var(--background)" fillOpacity={0.6} />}
            {on.has("action") && <rect data-guide="action" x={action.x} y={action.y} width={action.w} height={action.h} {...line} />}
            {on.has("title") && <rect data-guide="title" x={title.x} y={title.y} width={title.w} height={title.h} strokeDasharray="6 4" {...line} />}
          </svg>
          {named.map(({ name, box }) => (
            <div key={name} data-zone={name} className="absolute inset-0">
              <svg viewBox="0 0 1 1" preserveAspectRatio="none" className={svg}>
                <path d={outside(box)} fillRule="evenodd" fill="var(--warning)" fillOpacity={0.2} />
                <rect data-zone-clear="" x={box.x} y={box.y} width={box.w} height={box.h} fill="none" />
              </svg>
              <Chip size="sm" color="warning" variant="soft" className="absolute m-1" style={{ left: `${box.x * 100}%`, top: `${box.y * 100}%` }}>
                <Chip.Label>{name}</Chip.Label>
              </Chip>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
