// The video viewer's guides (ui-spec.md section 33, Guides) as boxes {x, y, w, h} in 0–1 of the frame: generic
// geometry, and the clear areas a file's publisher names in its meta.uiZones (Spiffa has no zone numbers of its own).

// the guides' ids in the address's g and the Guides menu, in its order, with their names; a UI zone's id is
// zone:<name>
export const GUIDES = [
  ["title", "Title safe"],
  ["action", "Action safe"],
  ["crop", "9:16 crop"],
];
export const ZONE = "zone:";
export const zoneId = (name) => `${ZONE}${name}`;

// a box inset evenly to `k` of the frame
const inner = (k) => ({ x: (1 - k) / 2, y: (1 - k) / 2, w: k, h: k });

// guideBoxes(w, h) → {title, action, crop916} of a w × h frame: title safe the inner 80 %, action safe the inner 90 %,
// and the centred 9:16 crop, the frame's full height, null when the frame is 9:16 or narrower
export function guideBoxes(w, h) {
  const crop = (h * 9) / 16 / w;
  return { title: inner(0.8), action: inner(0.9), crop916: crop < 1 - 1e-9 ? { x: (1 - crop) / 2, y: 0, w: crop, h: 1 } : null };
}

// zoneBoxes(zones, w, h) → [{name, box}]: each zone of meta.uiZones ({name, top, bottom, left, right}, 0–1 of a 9:16
// frame) as its clear box on a w × h frame, inside the 9:16 crop on a wider frame
export function zoneBoxes(zones = [], w, h) {
  const crop = guideBoxes(w, h).crop916 ?? { x: 0, y: 0, w: 1, h: 1 };
  return zones.map(({ name, top, bottom, left, right }) => ({
    name,
    box: { x: crop.x + left * crop.w, y: crop.y + top * crop.h, w: (right - left) * crop.w, h: (bottom - top) * crop.h },
  }));
}
