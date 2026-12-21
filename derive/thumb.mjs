// node thumb.mjs <in> <out.webp> <size>
//
// A picture's thumbnail (image-thumb): the picture turned upright as its
// EXIF says, fitted inside size × size (never enlarged), as WebP at quality
// 80. Any size is read (limitInputPixels off), as tiles.mjs and grid.mjs
// read it.

import sharp from 'sharp';
import { run } from './tool.mjs';

await run('node thumb.mjs <in> <out.webp> <size>', 3, async ([input, output, sizeArg]) => {
  const size = Number(sizeArg);
  if (!Number.isInteger(size) || size < 1) throw new Error(`size ${sizeArg}: give a whole number of pixels`);
  await sharp(input, { limitInputPixels: false }).rotate().resize(size, size, { fit: 'inside', withoutEnlargement: true }).webp({ quality: 80 }).toFile(output);
  return ['sharp'];
});
