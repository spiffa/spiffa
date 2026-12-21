// The GPU's errors while a panel draws (render-profiles.md, "Panels and devices"): on a renderer that draws through a
// WebGPU device (`renderer.backend.device`, as three's WebGPURenderer has it), every error the device raises is a frame
// that failed. Two ways reach Spiffa, whatever look made the device: the errors nobody caught (the device's
// `uncapturederror` event, which Spiffa listens to beside the renderer's own handler) and the errors the look's own error
// scopes caught (three wraps each pipeline it makes in one, logs what it catches and skips the draw: "Vertex buffer
// count (9) exceeds the maximum number of vertex buffers (8)"), which Spiffa hears as each `popErrorScope()` settles.
// A WebGL2 renderer raises no such errors: its failures stay the look's.

// each device watched: the listeners of the panels that draw on it
const watched = new WeakMap();

// the WebGPU device a renderer draws through, or null
export function deviceOf(renderer) {
  const device = renderer?.backend?.device;
  return device && typeof device.popErrorScope === "function" && typeof device.addEventListener === "function" ? device : null;
}

// an Error of a GPUError, with words a person reads: "The GPU refused a draw (validation error): …", marked `gpu` (a
// frame that failed, not a model that could not load)
export function gpuFailure(error) {
  const kind = /Validation/.test(error?.constructor?.name ?? "") ? "validation" : /OutOfMemory/.test(error?.constructor?.name ?? "") ? "out of memory" : "internal";
  const message = String(error?.message ?? "no reason given")
    .trim()
    .split("\n")[0];
  return Object.assign(new Error(`The GPU refused a draw (${kind} error): ${message}`), { gpu: true });
}

// listens to the errors of the renderer's device (none on WebGL2): heard(Error) for each, with gpuFailure's words; the
// answer stops listening. The panels drawing on one device all hear its errors.
export function watchGpuErrors(renderer, heard) {
  const device = deviceOf(renderer);
  if (!device) return () => {};
  let listeners = watched.get(device);
  if (!listeners) {
    listeners = new Set();
    watched.set(device, listeners);
    const tell = (error) => {
      const failure = gpuFailure(error);
      for (const listener of [...listeners]) listener(failure);
    };
    device.addEventListener("uncapturederror", (event) => tell(event.error));
    const pop = device.popErrorScope;
    device.popErrorScope = function popErrorScope(...args) {
      return pop.apply(this, args).then((error) => {
        if (error) tell(error);
        return error;
      });
    };
  }
  listeners.add(heard);
  return () => listeners.delete(heard);
}

// resolves once the device has done the work sent to it so far, and the errors of that work have been told (a task
// later): what a caller awaits before it trusts that a frame drew
export async function gpuDone(renderer) {
  const device = deviceOf(renderer);
  if (!device) return;
  await device.queue.onSubmittedWorkDone();
  await new Promise((resolve) => setTimeout(resolve, 0));
}
