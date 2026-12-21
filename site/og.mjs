// The picture a link to the site shows where it is shared (og:image): 1200 × 630, the app icon's gradient, the dark
// logo on the left and a crop of the model screenshot on the right, with no text drawn but the logo's own. node
// site/sync.mjs makes it into site/public/og.png on every build; the same sources give the same bytes.
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import sharp from "sharp";

// the repo files it is made of
export const OG_SOURCES = { logo: "docs/img/logo-dark.svg", picture: "docs/img/model.webp" };
const WIDTH = 1200;
const HEIGHT = 630;
// at most this many bytes, so that every place a link is shared shows it
export const OG_MAX_BYTES = 300_000;
// app/assets/icon.svg's gradient, from the top left to the bottom right
const GRADIENT = ["#26326e", "#43195f"];
// the space around the logo and the picture, and the picture's box at the right and its corners
const MARGIN = 56;
const BOX = { width: 620, height: HEIGHT - 2 * MARGIN, radius: 16 };
// the part of the model screenshot shown, as fractions of it: the 3D viewer with the pinned note and its thread
const CROP = { left: 0.25, top: 0.378, width: 0.72, height: 0.62 };

const svg = (body, width, height) => Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}">${body}</svg>`);

// makeOg(root, file): writes the og image made from the repo at root into file
export async function makeOg(root, file) {
  const background = svg(`<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="${GRADIENT[0]}"/><stop offset="1" stop-color="${GRADIENT[1]}"/></linearGradient></defs><rect width="${WIDTH}" height="${HEIGHT}" fill="url(#g)"/>`, WIDTH, HEIGHT);

  const shot = sharp(join(root, OG_SOURCES.picture));
  const { width: w, height: h } = await shot.metadata();
  const region = { left: Math.round(w * CROP.left), top: Math.round(h * CROP.top), width: Math.round(w * CROP.width), height: Math.round(h * CROP.height) };
  const corners = svg(`<rect width="${BOX.width}" height="${BOX.height}" rx="${BOX.radius}" ry="${BOX.radius}"/>`, BOX.width, BOX.height);
  const picture = await shot.extract(region).resize(BOX.width, BOX.height, { fit: "cover" }).ensureAlpha()
    .composite([{ input: corners, blend: "dest-in" }]).png().toBuffer();
  const boxLeft = WIDTH - MARGIN - BOX.width;

  // the logo as wide as the space left of the picture, drawn from its vectors at that size
  const logoSvg = readFileSync(join(root, OG_SOURCES.logo));
  const logoWidth = boxLeft - 2 * MARGIN;
  const { width: drawn } = await sharp(logoSvg).metadata();
  const logo = await sharp(logoSvg, { density: (72 * logoWidth) / drawn }).resize({ width: logoWidth }).png().toBuffer();
  const { height: logoHeight } = await sharp(logo).metadata();

  const png = await sharp(background)
    .composite([
      { input: logo, left: MARGIN, top: Math.round((HEIGHT - logoHeight) / 2) },
      { input: picture, left: boxLeft, top: MARGIN },
    ])
    .png({ compressionLevel: 9 })
    .toBuffer();
  if (png.length > OG_MAX_BYTES) throw new Error(`the og image is ${png.length} bytes, over ${OG_MAX_BYTES}: crop less of ${OG_SOURCES.picture}`);
  writeFileSync(file, png);
}
