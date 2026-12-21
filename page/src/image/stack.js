// The compare modes of 2 panels (ui-spec.md section 29, Compare) as CSS on their containers: B's container lies over
// A's (the caller places both in one grid cell, B after A), and the browser composes them, so no viewer draws twice:
//   wipe   B clipped to the right of the divider, clip-path: inset(0 0 0 <x>%)
//   flip   one of them visible
//   onion  B at the slider's opacity
//   diff   B in difference blending
//   off    side by side: no style of a mode
// In onion and diff B's container shows nothing round its picture (data-stacked: its checker hides), so A shows
// through it; in wipe and flip it is as opaque as A's.

// the styles a mode sets, each cleared by the others
const STYLES = ["clipPath", "visibility", "opacity", "mixBlendMode"];
const SEE_THROUGH = ["onion", "diff"];

// stackPanels(a, b, mode, {wipe, onion, flipped}): A's and B's containers styled for `mode`, the divider at `wipe`
// (0–1 of the width), B at opacity `onion`, B shown in flip while `flipped`; with no B (one panel left) A's styles are
// cleared
export function stackPanels(a, b, mode, { wipe = 0.5, onion = 0.5, flipped = false } = {}) {
  for (const el of [a, b]) for (const style of STYLES) if (el) el.style[style] = "";
  if (!b) return;
  if (mode === "off") delete b.dataset.stacked;
  else b.dataset.stacked = SEE_THROUGH.includes(mode) ? "through" : "opaque";
  if (mode === "wipe") b.style.clipPath = `inset(0 0 0 ${Math.round(Math.min(1, Math.max(0, wipe)) * 10000) / 100}%)`;
  else if (mode === "flip") (flipped ? a : b).style.visibility = "hidden";
  else if (mode === "onion") b.style.opacity = String(onion);
  else if (mode === "diff") b.style.mixBlendMode = "difference";
}
