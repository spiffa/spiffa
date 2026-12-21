// sends the rig's camera to a panel, only the newest while one is on its way, so the panel never draws a camera that
// has moved on: drew() after each camera the panel drew (the pins follow the camera while it moves, not only once it
// stops), after() once it has caught up, failed(error) for a frame that failed
export function cameraSender(panel, lens, { drew = () => {}, after = () => {}, failed = () => {} } = {}) {
  let next = null;
  let busy = false;
  return async (camera) => {
    next = camera;
    if (busy) return;
    busy = true;
    while (next) {
      const sent = next;
      next = null;
      const ok = await panel.setCamera(lens(sent)).then(
        () => true,
        (e) => (failed(e), false),
      );
      if (ok) drew();
    }
    busy = false;
    after();
  };
}
