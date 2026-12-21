// A file's size in the words the viewers give it: "256.4 MB" (Load original's), and "12.3 of 86.9 MB" (a file's bytes
// in so far, in the unit of its size). A module of its own, so the 2D viewer takes these words without the 3D chunk.

// a size in the unit that suits it, and its value there to one decimal
const unitOf = (n) => (n < 1e6 ? ["KB", 1e3] : n < 1e9 ? ["MB", 1e6] : ["GB", 1e9]);
const inUnit = (n, [, size]) => (n / size).toFixed(1);

export const sizeWords = (n) => `${inUnit(n, unitOf(n))} ${unitOf(n)[0]}`;

export function amountWords({ loaded, total }) {
  const unit = unitOf(total);
  return `${inUnit(loaded, unit)} of ${inUnit(total, unit)} ${unit[0]}`;
}
