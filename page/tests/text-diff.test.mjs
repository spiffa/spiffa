// Text compare (ui-spec.md section 30, "Compare"): text/diff.js's blocks of a markdown source, their alignment between
// two versions, and the word comparison of a changed block.
//   node --test page/tests/text-diff.test.mjs        (in the checkout)
import assert from "node:assert/strict";
import { test } from "node:test";
import { alignBlocks, blocksOf, fiSegmenter, keepsColonForms, wordDiff } from "../src/text/diff.js";

// the code points of s in [start, end)
const slice = (s, [start, end]) => [...s].slice(start, end).join("");
// the changes' types in order
const types = (changes) => changes.map((c) => c.type);

test("blocksOf gives each top-level block's source range in code points", () => {
  const source = "Emoji 🎉 first.\n\n# Heading\n\n- one\n- two\n";
  const blocks = blocksOf(source);
  assert.deepEqual(
    blocks.map((b) => b.text),
    ["Emoji 🎉 first.", "# Heading", "- one\n- two"],
  );
  for (const b of blocks) assert.equal(slice(source, [b.start, b.end]), b.text);
  // the emoji is one code point (two UTF-16 units) before the heading
  assert.equal(blocks[1].start, source.indexOf("# Heading") - 1);
});

test("equal sources are all same", () => {
  const source = "# A\n\nOne.\n\nTwo.\n";
  assert.deepEqual(types(alignBlocks(source, source)), ["same", "same", "same"]);
});

test("blocks equal but for their whitespace are the same", () => {
  assert.deepEqual(types(alignBlocks("One  two\nthree.\n", "One two three.\n")), ["same"]);
});

test("a moved paragraph is removed where it was and added where it went", () => {
  const changes = alignBlocks("Alpha one.\n\nBeta two.\n\nGamma three.\n", "Beta two.\n\nGamma three.\n\nAlpha one.\n");
  assert.deepEqual(types(changes), ["removed", "same", "same", "added"]);
  assert.equal(changes[0].old.text, "Alpha one.");
  assert.equal(changes[3].new.text, "Alpha one.");
});

test("an inserted heading is added, the rest same", () => {
  const changes = alignBlocks("Para one.\n\nPara two.\n", "Para one.\n\n## New heading\n\nPara two.\n");
  assert.deepEqual(types(changes), ["same", "added", "same"]);
  assert.equal(changes[1].new.text, "## New heading");
});

test("a one-word change in a list item is changed, with that word only", () => {
  const before = "Intro.\n\n- first item here\n- second item here\n";
  const after = "Intro.\n\n- first item here\n- second entry here\n";
  const changes = alignBlocks(before, after);
  assert.deepEqual(types(changes), ["same", "changed"]);
  const { old, new: now } = changes[1];
  const words = wordDiff(old.text, now.text);
  assert.equal(words.timedOut, false);
  assert.deepEqual(
    words.removed.map((r) => slice(old.text, r)),
    ["item"],
  );
  assert.deepEqual(
    words.added.map((r) => slice(now.text, r)),
    ["entry"],
  );
});

test("a rewritten block is removed and added, not changed", () => {
  const changes = alignBlocks("Kalle ajoi kisan.\n", "Täysin eri sanat tässä nyt.\n");
  assert.deepEqual(types(changes), ["removed", "added"]);
});

test("a run of removed blocks pairs with the added ones in order while they are alike", () => {
  const changes = alignBlocks("Same start.\n\nOne two three four.\n\nFive six seven eight.\n", "Same start.\n\nOne two three more.\n\nNothing alike at all.\n");
  assert.deepEqual(types(changes), ["same", "changed", "removed", "added"]);
});

test("SM:ssä changed to SM:n is one word removed and one added", () => {
  const a = "Kalle ajoi SM:ssä eilen.";
  const b = "Kalle ajoi SM:n eilen.";
  const words = wordDiff(a, b);
  assert.deepEqual(
    words.removed.map((r) => slice(a, r)),
    ["SM:ssä"],
  );
  assert.deepEqual(
    words.added.map((r) => slice(b, r)),
    ["SM:n"],
  );
});

test("Node's segmenter keeps the colon forms, so the Finnish one is used", () => {
  assert.equal(keepsColonForms(), true);
  assert.ok(fiSegmenter() instanceof Intl.Segmenter);
});

test("word ranges count code points, past an emoji", () => {
  const a = "🎉 vanha sana";
  const b = "🎉 uusi sana";
  const words = wordDiff(a, b);
  assert.deepEqual(words.removed, [[2, 7]]);
  assert.deepEqual(words.added, [[2, 6]]);
});

test("a block pair whose diff exceeds maxEditLength (or the 200 ms before it) has timed out", () => {
  const a = Array.from({ length: 3000 }, (_, i) => `a${i}`).join(" ");
  const b = Array.from({ length: 3000 }, (_, i) => `b${i}`).join(" ");
  assert.deepEqual(wordDiff(a, b), { added: [], removed: [], timedOut: true });
});

test("a reflowed block with a one-word change marks that word on both sides", () => {
  const cases = [
    ["one two three\nfour five six", "one two  three four FIVE six", "five", "FIVE"],
    ["Kalle  ajoi\nSM:ssä eilen illalla.", "Kalle ajoi SM:n eilen\nillalla.", "SM:ssä", "SM:n"],
    ["🎉 a\nb vanha  c", "🎉 a b  uusi c", "vanha", "uusi"],
  ];
  for (const [a, b, gone, put] of cases) {
    const words = wordDiff(a, b);
    assert.deepEqual(
      words.removed.map((r) => slice(a, r)),
      [gone],
    );
    assert.deepEqual(
      words.added.map((r) => slice(b, r)),
      [put],
    );
  }
});
