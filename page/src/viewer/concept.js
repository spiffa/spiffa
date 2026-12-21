// The concept picture over the model (ui-spec.md section 26): which pictures the asset's linked concept gives, where
// the figure stands in each, and the view's hook that reads them (useConcept). The panel draws the picture
// (render/panel.js setConcept, render/kit.js conceptLayer).
import { useEffect, useState } from "react";
import { api, blobUrl, sentence } from "../api.js";
import { linkedOf } from "../links.js";

// why the concept picture cannot be on (the rest of ui-spec.md section 26's table is the viewer's)
export const NO_CONCEPT = "No linked concept picture (link one with made_from)";
export const NO_FIGURE = "Couldn't find the figure in the concept picture";

// a pixel is the picture's ground when it is nearly clear, or when each of its channels is this near the mean of the
// four corner pixels
const CLEAR = 16;
const NEAR = 24;
// a figure is at least this share of the picture's pixels
const LEAST = 0.01;

// figureBox(rgba, width, height) → [x0, y0, x1, y1] | null: the box of the pixels that are not the picture's ground,
// x1 and y1 one past the last such pixel; null when under 1 % of the pixels are left
export function figureBox(rgba, width, height) {
  const corners = [0, width - 1, (height - 1) * width, height * width - 1];
  const ground = [0, 1, 2].map((c) => corners.reduce((sum, p) => sum + rgba[p * 4 + c], 0) / 4);
  let [x0, y0, x1, y1] = [width, height, 0, 0];
  let count = 0;
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const i = (y * width + x) * 4;
      if (rgba[i + 3] < CLEAR || ground.every((g, c) => Math.abs(rgba[i + c] - g) <= NEAR)) continue;
      count++;
      if (x < x0) x0 = x;
      if (x >= x1) x1 = x + 1;
      if (y < y0) y0 = y;
      if (y >= y1) y1 = y + 1;
    }
  }
  return count >= LEAST * width * height ? [x0, y0, x1, y1] : null;
}

// conceptPictures(linkedAssets) → {front?, back?}: the pictures (blob URLs) of the first image asset among the assets
// the model is made_from ([{slug, kind, versions}]), from its newest version that is not a draft: the first file, in
// the version's order, whose name holds "front" is the front, the first holding "back" the back; a version with no
// front shows its first picture as the front, and no back
export async function conceptPictures(linkedAssets) {
  const asset = linkedAssets.find((a) => a.kind === "image" && a.versions.some((v) => !v.draft));
  if (!asset) return {};
  const newest = asset.versions.filter((v) => !v.draft).reduce((a, b) => (b.number > a.number ? b : a));
  const { files } = await api("GET", `/api/assets/${asset.slug}/-/versions/${newest.number}`);
  const pictures = files.filter((f) => f.mime.startsWith("image/"));
  const named = (word) => pictures.find((f) => f.name.toLowerCase().includes(word));
  const front = named("front");
  if (!front) return pictures.length ? { front: blobUrl(pictures[0].hash) } : {};
  const back = named("back");
  return { front: blobUrl(front.hash), ...(back && { back: blobUrl(back.hash) }) };
}

// a picture at `url` as the panel draws it, {image (an ImageBitmap), box (figureBox's)}
async function loadPicture(url) {
  const res = await fetch(url);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const image = await createImageBitmap(await res.blob());
  const { width, height } = image;
  const context = new OffscreenCanvas(width, height).getContext("2d");
  context.drawImage(image, 0, 0);
  return { image, box: figureBox(context.getImageData(0, 0, width, height).data, width, height) };
}

// useConcept({asset, slug, wanted}) → {linked, reason, pictures}: the concept pictures of the asset on screen (its
// made_from links' image asset, conceptPictures), read with the asset, their pixels once the picture is `wanted`.
// linked: a concept picture is linked (false while that is read); reason: why the picture cannot be on (no concept
// linked, its front has no figure, it could not be read; null: it can, or it is still being read); pictures: {front,
// back?}, each {image, box}, once they are in and the front has a figure (null until then, and a back with no figure
// is none)
export function useConcept({ asset, slug, wanted }) {
  // the linked concept's picture URLs: undefined while read, null for none, else {front, back?}; and a failure
  const [urls, setUrls] = useState(undefined);
  const [failed, setFailed] = useState(null);
  const [pictures, setPictures] = useState(null);
  // each by its project and slug (links.js name)
  const madeFrom = linkedOf(slug, asset?.links).filter((r) => r.type === "made_from" && r.out).map((r) => r.name);
  const linked = [...new Set(madeFrom)].join(" ");

  useEffect(() => {
    let live = true;
    setUrls(undefined);
    setPictures(null);
    setFailed(null);
    const slugs = linked ? linked.split(" ") : [];
    Promise.all(slugs.map((other) => api("GET", `/api/assets/${other}`)))
      .then((assets) => conceptPictures(assets))
      .then(
        (found) => live && setUrls(found.front ? found : null),
        (e) => live && setFailed(e),
      );
    return () => {
      live = false;
    };
  }, [linked]);

  useEffect(() => {
    if (!wanted || !urls || pictures) return undefined;
    let live = true;
    Promise.all([loadPicture(urls.front), urls.back && loadPicture(urls.back)]).then(
      ([front, back]) => live && setPictures({ front, ...(back?.box && { back }) }),
      (e) => live && setFailed(e),
    );
    return () => {
      live = false;
    };
  }, [wanted, urls, pictures]);

  const reason = failed
    ? `Couldn't read the concept picture: ${sentence(failed.message)}`
    : urls === null
      ? NO_CONCEPT
      : pictures && !pictures.front.box
        ? NO_FIGURE
        : null;
  return { linked: Boolean(urls), reason, pictures: pictures?.front.box ? pictures : null };
}
