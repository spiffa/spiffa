// The video comparison's Difference (ui-spec.md section 33, Compare): two paused frames' |A − B| in grey, so the eye
// finds what changed between two versions.

// the picture as ImageData, or its shape where there is none (node's tests)
const imageData = (data, width, height) => (typeof ImageData === "function" ? new ImageData(data, width, height) : { data, width, height });

// differenceImage(a, b, gain) → ImageData at A's size: B scaled to A's size first (its nearest pixel), then each pixel's
// grey the mean of |a − b| over red, green and blue times `gain`, clamped at white, opaque.
export function differenceImage(a, b, gain = 4) {
  const { width, height } = a;
  const out = new Uint8ClampedArray(width * height * 4);
  const columns = Array.from({ length: width }, (_, x) => Math.min(b.width - 1, Math.floor(((x + 0.5) * b.width) / width)));
  for (let y = 0; y < height; y++) {
    const row = Math.min(b.height - 1, Math.floor(((y + 0.5) * b.height) / height)) * b.width;
    for (let x = 0; x < width; x++) {
      const i = (y * width + x) * 4;
      const j = (row + columns[x]) * 4;
      const grey = ((Math.abs(a.data[i] - b.data[j]) + Math.abs(a.data[i + 1] - b.data[j + 1]) + Math.abs(a.data[i + 2] - b.data[j + 2])) / 3) * gain;
      out[i] = out[i + 1] = out[i + 2] = grey;
      out[i + 3] = 255;
    }
  }
  return imageData(out, width, height);
}
