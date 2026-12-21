// The panel pool (render-profiles.md, *Panels and devices*): which renderer each of the
// viewer's panels draws with. Nothing for a profile to declare: the module's hooks decide.
//   - Spiffa's own Three.js: Spiffa's renderer (render/defaults.js), shared across its canvases through a CanvasTarget each
//     on WebGPU, one per canvas on WebGL2.
//   - A module without renderFrame: one renderer from its factory, made once, on one canvas behind all its panels, which
//     draws each panel scissored in its box (a scissored group), so textures upload once. A look that leaves three no
//     output pass (no tone mapping, linear output) draws straight onto the canvas, and on WebGPU each of its passes
//     clears the whole canvas: such a module gets one renderer per panel.
//   - A module with renderFrame: one renderer per panel, since a post pass draws whole-canvas targets; but panels the
//     viewer opens `together` (on the phone, 2 panels of one look) are a scissored group with the post pass off.
//   - Two modules (two profiles, or two builds of one) never share a renderer. A renderer export serves one panel and
//     the pixels-only form draws its own pictures (render/borrow.js).
// createRendererPool({stage, backend, quality, purpose}) → {open(profile, canvas, settings, {onLost, onProgress,
// together}) → Promise<Panel>, release(panel) → Promise, diagnostics() → {renderers, panels}}. stage is the element the
// panels sit in, where a scissored group's canvas goes, over the panels' own; profile is the look as render/panel.js
// openProfile opened it ({ref, module, found, why?}; ref 'three' for Three.js), or {ref: null, found: null, why} for a
// profile Spiffa could not open (Three.js, with those words); together: the panel's look is another panel's too, and they
// share one canvas whatever their hooks.
import { LinearSRGBColorSpace, NoToneMapping } from "three/webgpu";
import { borrow } from "../render/borrow.js";
import { planFor } from "../render/detect.js";
import { createPanel } from "../render/panel.js";
import { clipOf } from "./compare.js";

// the phone, where 2 panels of one look share one canvas with its post pass off (so a phone holds the look's paint
// once); the viewer opens them `together`
export const PHONE = "(max-width: 767px)";
export const POST_OFF = "On the phone the panels share one canvas: the look's post pass is off";

// groupFrames() → the frames of a scissored group's panels, each panel's requestFrame (render/panel.js) added to it:
//   redraw(requestFrame) asks every panel for a frame, so all draw in one task (the browser clears a canvas it has
//     shown), and answers the asking panel's
//   animate(requestFrame, on): whether that panel's look animates; while any does, one requestAnimationFrame of the
//     group asks every panel for one frame a display frame, and the panels run no loops of their own (a loop each would
//     ask every panel once for each of them)
//   remove(requestFrame) takes the panel out, and the others draw the box it leaves empty; stop() ends the loop
export function groupFrames() {
  const frames = new Set();
  const animating = new Set();
  // the callback asked for and not run yet, and whether one is drawing its frames
  let raf = 0;
  let drawing = false;
  const every = (but) => [...frames].filter((frame) => frame !== but).map((frame) => frame().catch(() => {}));
  function loop() {
    if (!animating.size) {
      cancelAnimationFrame(raf);
      raf = 0;
      return;
    }
    if (raf || drawing) return;
    raf = requestAnimationFrame(async () => {
      raf = 0;
      drawing = true;
      await Promise.all(every(null));
      drawing = false;
      loop();
    });
  }
  return {
    add: (requestFrame) => frames.add(requestFrame),
    remove(requestFrame) {
      frames.delete(requestFrame);
      animating.delete(requestFrame);
      loop();
      every(null);
    },
    redraw(requestFrame) {
      every(requestFrame);
      return requestFrame();
    },
    animate(requestFrame, on) {
      if (on) animating.add(requestFrame);
      else animating.delete(requestFrame);
      loop();
    },
    stop() {
      animating.clear();
      loop();
    },
  };
}

// whether a renderer draws straight onto its canvas, with no output pass: on WebGPU each pass then clears it whole
const direct = (renderer) => renderer.backend?.isWebGPUBackend && renderer.toneMapping === NoToneMapping && renderer.outputColorSpace === LinearSRGBColorSpace;

export function createRendererPool({ stage, backend = "auto", quality, purpose = "view" }) {
  // the open panels, each with the scissored group it took (or null)
  const panels = new Map();
  // the scissored groups by module: {ready: Promise<group | null>, claims}
  const groups = new Map();

  // a group's one renderer, from the module's factory, on a canvas of its own over the stage's panels: {canvas, kind,
  // renderer, release, frames (groupFrames), lost (each member's onLost)}; null where the module cannot share one (its
  // factory fails, or its look draws straight onto the canvas), so each panel borrows its own
  async function makeGroup(plan) {
    const canvas = document.createElement("canvas");
    canvas.setAttribute("aria-hidden", "true");
    Object.assign(canvas.style, { position: "absolute", inset: "0", width: "100%", height: "100%", pointerEvents: "none", zIndex: "1" });
    stage.append(canvas);
    const g = { canvas, frames: groupFrames(), lost: new Set() };
    try {
      await borrow(g, plan.found, plan.module, { canvas, backend, quality, purpose, onLost: (info) => g.lost.forEach((heard) => heard(info)) });
    } catch (e) {
      g.fallback = e.message;
    }
    if (!g.fallback && !direct(g.renderer)) return g;
    g.release?.();
    canvas.remove();
    return null;
  }

  // what a panel of group g gets (render/panel.js createPanel's share)
  function shareOf(g, onLost) {
    return {
      canvas: g.canvas,
      lend(s, requestFrame) {
        g.frames.add(requestFrame);
        if (onLost) g.lost.add(onLost);
        Object.assign(s, {
          kind: g.kind,
          renderer: g.renderer,
          release() {
            g.lost.delete(onLost);
            g.frames.remove(requestFrame);
          },
        });
      },
      // the panel's box on the group's canvas, in CSS pixels, its scissor narrowed by a compare mode's clip
      // (compare.js): what sets them on the renderer, or null while the panel shows nothing there
      box(s) {
        const area = g.canvas.getBoundingClientRect();
        const rect = s.display.getBoundingClientRect();
        const [from, to] = clipOf(s.display);
        if (!rect.width || !rect.height || !area.height || to <= from) return null;
        const viewport = { x: rect.left - area.left, y: rect.top - area.top, width: rect.width, height: rect.height };
        const scissor = { ...viewport, x: viewport.x + from * rect.width, width: (to - from) * rect.width };
        // a node renderer counts from the top left, a classic one from the bottom left
        const xywh = (b) => [b.x, s.renderer.isWebGLRenderer ? area.height - b.y - b.height : b.y, b.width, b.height];
        return () => {
          s.renderer.setViewport(...xywh(viewport));
          s.renderer.setScissor(...xywh(scissor));
          s.renderer.setScissorTest(true);
        };
      },
      redraw: (requestFrame) => g.frames.redraw(requestFrame),
      animate: (requestFrame, on) => g.frames.animate(requestFrame, on),
    };
  }

  // gives up one claim on a group; the last frees its renderer and canvas
  async function unclaim(module) {
    const entry = groups.get(module);
    if (!entry || --entry.claims > 0) return;
    groups.delete(module);
    const g = await entry.ready;
    g?.frames.stop();
    g?.release?.();
    g?.canvas.remove();
  }

  return {
    async open(profile, canvas, settings, { onLost, onGpuError, onProgress, together = false } = {}) {
      const plan = planFor(profile);
      const found = plan.drawsIn === "profile" ? plan.found : null;
      const scissored = !!found?.factory && (!found.frame || together);
      let share = null;
      if (scissored) {
        if (!groups.has(profile.module)) groups.set(profile.module, { ready: makeGroup(plan), claims: 0 });
        const entry = groups.get(profile.module);
        entry.claims++;
        const g = await entry.ready;
        share = g && shareOf(g, onLost);
      }
      try {
        // the post pass is off only where the panels do share a canvas: not for a renderer export, nor where the
        // module's look could not share one (makeGroup)
        const postOff = share && found.frame ? POST_OFF : null;
        const panel = await createPanel({ profile, canvas, settings, onLost, onGpuError, onProgress, backend, quality, purpose, share, postOff });
        panels.set(panel, scissored ? profile.module : null);
        return panel;
      } catch (e) {
        if (scissored) await unclaim(profile.module);
        throw e;
      }
    },

    async release(panel) {
      if (!panels.has(panel)) return;
      const module = panels.get(panel);
      panels.delete(panel);
      await panel.dispose();
      if (module) await unclaim(module);
    },

    // how many renderers the open panels draw with (the pixels-only form's own counts none), and how many panels
    diagnostics() {
      const ids = new Set();
      for (const panel of panels.keys()) {
        const { id } = panel.diagnostics().renderer;
        if (id !== null) ids.add(id);
      }
      return { renderers: ids.size, panels: panels.size };
    },
  };
}
