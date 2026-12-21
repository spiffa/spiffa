// The 2D viewer's canvas (ui-spec.md section 29, The canvas): one OpenSeadragon viewer in an element, drawing a source
// (source.js pictureSource's dzi or image), and its view in the picture's own 0–1 coordinates, x across its width and y
// down its height, so the address and the notes never depend on OpenSeadragon's units or the picture's pixels.
import OpenSeadragon from "openseadragon";

// how close a view must be to the fitted one to be it, in OpenSeadragon's units (the picture's width is 1)
const HOME = 1e-4;

// openViewer(el, source, {onViewport}) → {viewer, imageToScreen, screenToImage, getView, setView, fit, oneToOne, zoom,
// isHome, dispose}. OpenSeadragon draws with the drawer it finds best, without its buttons, navigator or keys (the
// viewer's keys are Spiffa's: viewer/viewer-keys.js), and eases each move in 0.4 s. The tiles are this page's, so no
// cross-origin policy is set. onViewport({rest}) hears each change of the view, `rest` once a move ended.
export function openViewer(el, source, { onViewport } = {}) {
  const viewer = OpenSeadragon({
    element: el,
    tileSources: source.type === "dzi" ? source.url : { type: "image", url: source.url },
    drawer: "auto",
    showNavigationControl: false,
    showNavigator: false,
    keyboardNavEnabled: false,
    crossOriginPolicy: false,
    animationTime: 0.4,
    // close enough to see each pixel as a square
    maxZoomPixelRatio: 16,
    // a click is the notes' (Pin mode), never a zoom; a double click zooms
    gestureSettingsMouse: { clickToZoom: false, dblClickToZoom: true },
  });
  viewer.addHandler("viewport-change", () => onViewport?.({ rest: false }));
  viewer.addHandler("animation-finish", () => onViewport?.({ rest: true }));

  const item = () => viewer.world.getItemAt(0);
  const size = () => item().getContentSize();
  const { viewport } = viewer;
  return {
    viewer,
    // a point of the picture ([x, y], 0–1) on the element, in CSS pixels from its top left, and back
    imageToScreen([x, y]) {
      const { x: w, y: h } = size();
      const p = item().imageToViewerElementCoordinates(new OpenSeadragon.Point(x * w, y * h));
      return [p.x, p.y];
    },
    screenToImage([sx, sy]) {
      const { x: w, y: h } = size();
      const p = item().viewerElementToImageCoordinates(new OpenSeadragon.Point(sx, sy));
      return [p.x / w, p.y / h];
    },
    // the part of the picture the element shows, [x, y, w, h] in picture units, as drawn now
    getView() {
      const { x: w, y: h } = size();
      const r = item().viewportToImageRectangle(viewport.getBounds(true), true);
      return [r.x / w, r.y / h, r.width / w, r.height / h];
    },
    // the element shows `rect` ([x, y, w] or [x, y, w, h] in picture units): its left, top and width, and the height
    // the element's shape gives it when it has none; at once, or eased in
    setView([x, y, rw, rh], immediate = false) {
      const { x: w, y: h } = size();
      const { x: cw, y: ch } = viewport.getContainerSize();
      const height = rh === undefined ? (rw * w * ch) / cw : rh * h;
      viewport.fitBounds(item().imageToViewportRectangle(new OpenSeadragon.Rect(x * w, y * h, rw * w, height)), immediate);
    },
    fit: () => viewport.goHome(),
    // one picture pixel to one CSS pixel, about the middle of the element
    oneToOne: () => viewport.zoomTo(item().imageToViewportZoom(1)),
    // picture pixels' size on the screen, in CSS pixels: 1 at 1:1
    zoom: () => item().viewportToImageZoom(viewport.getZoom(true)),
    // whether the view the move heads to is the fitted one
    isHome() {
      const home = viewport.getHomeBounds();
      const at = viewport.getBounds();
      return ["x", "y", "width", "height"].every((k) => Math.abs(at[k] - home[k]) < HOME);
    },
    dispose: () => viewer.destroy(),
  };
}
