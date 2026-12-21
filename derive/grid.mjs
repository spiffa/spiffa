// node grid.mjs <in> <out>
//
// A picture's placement grid (image-grid): the picture turned upright as
// its EXIF orientation says (as Spiffa's sizes are) fitted inside 512 ×
// 512, its long side 512 px whatever its size, as 8-bit RGBA samples in
// Spiffa's raw format (tool.mjs rawCell). Spiffa compares the grids of two
// versions' pictures, cell by cell, to tell whether a note's spot changed.

import { writeFile } from 'node:fs/promises';
import sharp from 'sharp';
import { rawCell, run } from './tool.mjs';

const SIDE = 512;

await run('node grid.mjs <in> <out>', 2, async ([input, output]) => {
  const { data, info } = await sharp(input, { limitInputPixels: false })
    .autoOrient()
    .resize(SIDE, SIDE, { fit: 'inside' })
    .toColourspace('srgb')
    .ensureAlpha()
    .raw({ depth: 'uchar' })
    .toBuffer({ resolveWithObject: true });
  await writeFile(output, rawCell(info, data, false));
  return ['sharp'];
});
