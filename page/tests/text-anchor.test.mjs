// A passage note's anchor as the page sends it (src/text/anchor.js; ui-spec.md section 30): the range and its exact
// slice of the source, in code points, and nothing the server fills (prefix, suffix, lines, section, sha):
//   node --test page/tests/text-anchor.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { MAX_QUOTE, passageAnchor } from "../src/text/anchor.js";

const SOURCE = "Kalle ajoi SM:ssä 🎉 ja voitti.\n";

test("passageAnchor counts ä and an emoji as one code point each, and its quote is the exact slice", () => {
  // "SM:ssä 🎉 ja": code points 11 to 22; in UTF-16 the emoji is two units, so the end would be 23
  const a = passageAnchor(SOURCE, { start: 11, end: 22 }, { name: "plan.md" });
  assert.deepEqual(a, { kind: "text", name: "plan.md", start: 11, end: 22, quote: "SM:ssä 🎉 ja" });
  assert.equal(SOURCE.slice(11, 22), "SM:ssä 🎉 j", "UTF-16 units would cut the quote short");
  const after = passageAnchor(SOURCE, { start: 18, end: 19 }, { name: "plan.md" });
  assert.equal(after.quote, "🎉");
});

test("passageAnchor sends nothing the server fills", () => {
  const a = passageAnchor(SOURCE, { start: 0, end: 5 }, { name: "plan.md" });
  for (const key of ["prefix", "suffix", "lines", "section", "sha"]) assert.ok(!(key in a), key);
  assert.deepEqual(Object.keys(a), ["kind", "name", "start", "end", "quote"]);
});

test("passageAnchor on a code review's file names its item, path and side", () => {
  const a = passageAnchor(SOURCE, { start: 0, end: 5 }, { item: 1, path: "docs/plan.md", side: "new" });
  assert.deepEqual(a, { kind: "text", item: 1, path: "docs/plan.md", side: "new", start: 0, end: 5, quote: "Kalle" });
});

test("a passage longer than the server's 2000-code-point quote takes no anchor, so no note is composed that can never be sent", () => {
  const source = "ä".repeat(2500);
  assert.equal(MAX_QUOTE, 2000);
  assert.equal(passageAnchor(source, { start: 0, end: 2000 }, { name: "plan.md" }).quote.length, 2000);
  assert.equal(passageAnchor(source, { start: 0, end: 2001 }, { name: "plan.md" }), null);
  assert.equal(passageAnchor("🎉".repeat(2001), { start: 0, end: 2000 }, { name: "plan.md" }).end, 2000, "code points, not UTF-16 units");
});
