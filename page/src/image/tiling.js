// Tile 3 × 3 (ui-spec.md section 29, Compare): eight more copies of the picture round it on the OpenSeadragon viewer, to
// judge a texture's seams. They draw from the picture's own tile source, so they ask for the same tile addresses and
// share its tile cache; the picture stays the world's first item, which the viewer's handle (osd.js) measures by.

// the copies a viewer has, while it is tiled
const copies = new WeakMap();

// tile3x3(viewer, source) → Promise<void>: adds the eight copies of `source` (the picture's TiledImage source) at the
// grid's places round the picture, resolving once they are in. Tiling again starts over; untile before they are all
// in takes out those in and keeps the rest from coming.
export function tile3x3(viewer, source) {
  untile(viewer);
  const { x, y, width, height } = viewer.world.getItemAt(0).getBounds();
  const tiled = { items: [], live: true };
  copies.set(viewer, tiled);
  const places = [-1, 0, 1].flatMap((row) => [-1, 0, 1].map((col) => [col, row])).filter(([col, row]) => col || row);
  return Promise.all(
    places.map(
      ([col, row]) =>
        new Promise((resolve, reject) =>
          viewer.addTiledImage({
            tileSource: source,
            x: x + col * width,
            y: y + row * height,
            width,
            success: ({ item }) => {
              if (tiled.live) tiled.items.push(item);
              else viewer.world.removeItem(item);
              resolve();
            },
            error: (e) => reject(new Error(e.message)),
          }),
        ),
    ),
  ).then(() => undefined);
}

// untile(viewer): takes the copies out, leaving the picture
export function untile(viewer) {
  const tiled = copies.get(viewer);
  if (!tiled) return;
  copies.delete(viewer);
  tiled.live = false;
  for (const item of tiled.items) viewer.world.removeItem(item);
}
