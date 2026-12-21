// node tiles.mjs <in> <out.zip>
//
// A picture's zoom tiles (image-tiles): its Deep Zoom pyramid in one zip,
// of the picture turned upright as its EXIF orientation says (Spiffa's
// frame: its sizes and notes are upright too), image.dzi and
// image_files/<level>/<col>_<row>.webp, tiles of 510 px with
// 1 px overlap (each at most 512 px), as WebP at quality 90 with alpha
// kept. Any size is read (limitInputPixels off). The tiles' format is set
// before tile(), which takes it from the format set last.

import sharp from 'sharp';
import { run } from './tool.mjs';

await run('node tiles.mjs <in> <out.zip>', 2, async ([input, output]) => {
  await sharp(input, { limitInputPixels: false })
    .autoOrient()
    .webp({ quality: 90, alphaQuality: 100 })
    .tile({ size: 510, overlap: 1, layout: 'dz', container: 'zip', basename: 'image' })
    .toFile(output);
  return ['sharp'];
});
