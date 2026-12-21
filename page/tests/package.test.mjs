// The page's package says what Spiffa is, and names no version of its own: the
// Makefile's VERSION is Spiffa's only version.
//   node --test page/tests/package.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const read = (name) => JSON.parse(readFileSync(new URL(`../${name}`, import.meta.url), "utf8"));

test("package.json is private, has no version and describes the review suite", () => {
  const pkg = read("package.json");
  assert.equal(pkg.private, true);
  assert.equal(pkg.version, undefined, "the Makefile's VERSION is the only version");
  assert.match(pkg.description, /review suite/);
  assert.doesNotMatch(pkg.description, /owner/);
});

test("package-lock.json has no version of the package either", () => {
  const lock = read("package-lock.json");
  assert.equal(lock.version, undefined);
  assert.equal(lock.packages[""].version, undefined);
});
