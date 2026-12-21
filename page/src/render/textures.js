// The override views' procedural textures: a matcap and a UV checker, made from numbers in Spiffa's own
// three (no files, no canvas), once per page and only when a view first needs them.
import { DataTexture, LinearFilter, LinearMipmapLinearFilter, NearestFilter, RepeatWrapping, SRGBColorSpace } from "three/webgpu";

// sRGB bytes of a linear value in 0-1
const srgb = (v) => Math.round(255 * (v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055));

const MATCAP_SIZE = 256;
// a warm grey, lit from the upper left and the viewer, with a white highlight
const MATCAP_BASE = [0.62, 0.6, 0.57];
const LIGHT = (() => {
  const l = [-0.45, 0.6, 0.66];
  const n = Math.hypot(...l);
  return l.map((v) => v / n);
})();
const HALF = (() => {
  const h = [LIGHT[0], LIGHT[1], LIGHT[2] + 1];
  const n = Math.hypot(...h);
  return h.map((v) => v / n);
})();

let matcap = null;
export function matcapTexture() {
  if (matcap) return matcap;
  const data = new Uint8Array(MATCAP_SIZE * MATCAP_SIZE * 4);
  for (let y = 0; y < MATCAP_SIZE; y++) {
    for (let x = 0; x < MATCAP_SIZE; x++) {
      // the view-space normal this texel shows (row 0 is the bottom); past the rim, the rim's
      let nx = ((x + 0.5) / MATCAP_SIZE) * 2 - 1;
      let ny = ((y + 0.5) / MATCAP_SIZE) * 2 - 1;
      const r = Math.hypot(nx, ny);
      if (r > 1) [nx, ny] = [nx / r, ny / r];
      const nz = Math.sqrt(Math.max(0, 1 - nx * nx - ny * ny));
      const diffuse = Math.max(0, nx * LIGHT[0] + ny * LIGHT[1] + nz * LIGHT[2]);
      const specular = Math.max(0, nx * HALF[0] + ny * HALF[1] + nz * HALF[2]) ** 48;
      const rim = (1 - nz) ** 3;
      const i = (y * MATCAP_SIZE + x) * 4;
      for (let c = 0; c < 3; c++) data[i + c] = srgb(Math.min(1, MATCAP_BASE[c] * (0.16 + 0.84 * diffuse + 0.25 * rim) + 0.45 * specular));
      data[i + 3] = 255;
    }
  }
  matcap = new DataTexture(data, MATCAP_SIZE, MATCAP_SIZE);
  matcap.colorSpace = SRGBColorSpace;
  matcap.magFilter = LinearFilter;
  matcap.minFilter = LinearFilter;
  matcap.needsUpdate = true;
  return matcap;
}

const CHECKER_SIZE = 1024;
const CELLS = 16;
// light cells grey; dark cells redder along u and bluer along v, so a flipped or turned island shows
const LIGHT_CELL = [0.8, 0.8, 0.8];
const darkCell = (u, v) => [0.08 + 0.5 * u, 0.1, 0.08 + 0.5 * v];

let checker = null;
export function uvCheckerTexture() {
  if (checker) return checker;
  const data = new Uint8Array(CHECKER_SIZE * CHECKER_SIZE * 4);
  const cell = CHECKER_SIZE / CELLS;
  // each cell's bytes, by column then row
  const bytes = Array.from({ length: CELLS }, (_, i) =>
    Array.from({ length: CELLS }, (_, j) => [...((i + j) % 2 ? darkCell(i / (CELLS - 1), j / (CELLS - 1)) : LIGHT_CELL).map(srgb), 255]),
  );
  for (let y = 0; y < CHECKER_SIZE; y++) {
    for (let x = 0; x < CHECKER_SIZE; x++) data.set(bytes[Math.floor(x / cell)][Math.floor(y / cell)], (y * CHECKER_SIZE + x) * 4);
  }
  checker = new DataTexture(data, CHECKER_SIZE, CHECKER_SIZE);
  checker.colorSpace = SRGBColorSpace;
  checker.wrapS = checker.wrapT = RepeatWrapping;
  checker.magFilter = NearestFilter;
  checker.minFilter = LinearMipmapLinearFilter;
  checker.generateMipmaps = true;
  checker.needsUpdate = true;
  return checker;
}
