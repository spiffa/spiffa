// Borrowing a profile's renderer for a panel: the factory's renderer, the one renderer a module hands over,
// or the pixels-only form's pictures on the panel's canvas, with what frees it again. Spiffa only borrows: everything the
// kit then touches on that renderer goes through withState (readback.js).
import { chainDeviceLoss } from "./defaults.js";
import { WORDS, hasRendererShape } from "./detect.js";

// one renderer instance a module hands over serves one panel at a time
const claimed = new WeakSet();

// borrow(s, found, module, {canvas, backend, quality, purpose, onLost}) takes the profile's renderer for the panel whose
// state is s: s.renderer, s.kind, s.release; s.fallback says why it cannot; s.touched says the profile may hold a
// context on the panel's canvas
export async function borrow(s, found, module, { canvas, backend, quality, purpose, onLost }) {
  if (found.factory) {
    s.touched = true;
    const made = await found.factory(canvas, { backend, quality, purpose });
    const renderer = hasRendererShape(made) ? made : made?.renderer;
    // whatever the factory made is the panel's to free, also when it is no renderer or does not start (three's
    // dispose() first waits for init(), so it fails as init() did, with nothing left to free)
    const own = typeof renderer?.dispose === "function" ? renderer : made;
    s.release = () => (async () => own?.dispose?.())().catch(() => {});
    if (!hasRendererShape(renderer)) {
      s.fallback = WORDS.noRenderer;
      return;
    }
    if (renderer.isWebGPURenderer) await renderer.init();
    chainDeviceLoss(renderer, onLost);
    Object.assign(s, { kind: "factory", renderer });
  } else if (found.instance) {
    if (claimed.has(module)) {
      s.fallback = WORDS.oneRenderer;
      return;
    }
    claimed.add(module);
    // a renderer that does not start gives its claim back
    s.release = () => claimed.delete(module);
    const renderer = found.instance;
    if (renderer.isWebGPURenderer) await renderer.init();
    const dom = renderer.domElement;
    dom.className = canvas.className;
    canvas.after(dom);
    canvas.hidden = true;
    chainDeviceLoss(renderer, onLost);
    Object.assign(s, {
      kind: "instance",
      renderer,
      display: dom,
      release() {
        dom.remove();
        canvas.hidden = false;
        claimed.delete(module);
      },
    });
  } else {
    s.touched = true;
    Object.assign(s, { kind: "pixels", renderer: null, context2d: canvas.getContext("2d") });
  }
}
