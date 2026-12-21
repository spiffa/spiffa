// node region.mjs <in> <out> <params-json>
//
// A part of a picture cut from its master (image-region). params are
// {"px": [x, y, w, h], "long": n, "format": "png" | "raw"}: the part in the
// picture's pixels, from its top left, of the picture turned upright as its
// EXIF orientation says (as Spiffa's sizes are), then resized to n px on its long side when n > 0 (0 keeps it
// at its native size), as a PNG or as raw samples.
//
// The raw format is what the 2D viewer reads values from, byte for byte
// (tool.mjs rawCell). A 16-bit picture keeps 16 bits, a grey one 1 channel
// (2 with alpha), and a palette one comes out expanded to 3 or 4. The
// samples are the stored ones: no colour management, as an embedded ICC
// profile is not applied.

import { writeFile } from 'node:fs/promises';
import sharp from 'sharp';
import { rawCell, run } from './tool.mjs';

await run('node region.mjs <in> <out> <params-json>', 3, async ([input, output, paramsArg]) => {
  const { px, long, format } = parse(paramsArg);
  const [left, top, width, height] = px;
  let image = sharp(input, { limitInputPixels: false }).autoOrient().extract({ left, top, width, height });
  if (long > 0) image = image.resize(long, long, { fit: 'inside' });
  if (format === 'png') {
    await image.png().toFile(output);
    return ['sharp'];
  }
  // the samples as stored: in the picture's own colourspace (grey stays
  // grey, 16 bits stay 16), its ICC profile not applied
  const { space, depth } = await sharp(input, { limitInputPixels: false }).metadata();
  const deep = depth === 'ushort';
  const { data, info } = await image.keepIccProfile().toColourspace(space).raw({ depth: deep ? 'ushort' : 'uchar' })
    .toBuffer({ resolveWithObject: true });
  await writeFile(output, rawCell(info, data, deep));
  return ['sharp'];
});

// parse is the params a region is cut with, or an error that says which is
// wrong.
function parse(arg) {
  let p;
  try {
    p = JSON.parse(arg);
  } catch (err) {
    throw new Error(`params ${arg}: ${err.message}`);
  }
  const px = p?.px;
  if (!Array.isArray(px) || px.length !== 4 || !px.every(Number.isInteger) || px[0] < 0 || px[1] < 0 || px[2] < 1 || px[3] < 1) {
    throw new Error(`params ${arg}: px: give [x, y, w, h], whole pixels, w and h from 1`);
  }
  const long = p.long ?? 0;
  if (!Number.isInteger(long) || long < 0) throw new Error(`params ${arg}: long: give a whole number of pixels, 0 for native`);
  if (p.format !== 'png' && p.format !== 'raw') throw new Error(`params ${arg}: format: give png or raw`);
  return { px, long, format: p.format };
}
