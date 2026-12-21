// A flat panel's handle for the notes (useNotes.js, Pins.jsx: render/panel.js's project and capture), from a viewer's
// handle `h` of a flat surface: a picture's (image/osd.js), a video's frame or a sound's view. It has no camera, so no
// pin on it is ever behind it. `h` gives imageToScreen([x, y]) → [sx, sy] (a point of the surface in its own units, on
// the element in CSS pixels from its top left), viewer.viewport.getContainerSize() → {x, y} (the element's size, as
// OpenSeadragon's viewport gives it), and capture({width, height}) → Promise<{blob}> when its viewer takes the panel's
// picture itself (a picture's does not: its content composes the server's pixels).
export const flatPanel = (h) => ({
  project: (points) =>
    points.map((p) => {
      const [x, y] = h.imageToScreen(p);
      const { x: w, y: hh } = h.viewer.viewport.getContainerSize();
      return { x, y, visible: x >= 0 && y >= 0 && x <= w && y <= hh };
    }),
  capture: h.capture && ((size) => h.capture(size)),
});
