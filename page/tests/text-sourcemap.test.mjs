// The text viewer's source offsets (ui-spec.md section 30): code points against UTF-16 units, and the rehype plugin
// that stamps drawn text with its source range (the DOM half, rangeToSource and sourceToRange, runs in text.smoke.mjs):
//   node --test page/tests/text-sourcemap.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { piecesOf, sourceSpans } from "../src/text/sourceSpans.js";
import { codePointsOf, codePointToUtf16, utf16ToCodePoint } from "../src/text/sourcemap.js";

test("utf16ToCodePoint and codePointToUtf16 count ä as one unit and an emoji as two", () => {
  const s = "ä🎉b";
  assert.equal(utf16ToCodePoint(s, 1), 1);
  assert.equal(utf16ToCodePoint(s, 3), 2);
  assert.equal(utf16ToCodePoint(s, 4), 3);
  assert.equal(codePointToUtf16(s, 1), 1);
  assert.equal(codePointToUtf16(s, 2), 3);
  assert.equal(codePointToUtf16(s, 3), 4);
  assert.equal(codePointToUtf16(s, 9), 4);
  const cp = codePointsOf(s);
  for (const i of [0, 1, 3, 4]) assert.equal(cp(i), utf16ToCodePoint(s, i), `index ${i}`);
  assert.equal(codePointsOf("SM:ssä")(6), 6);
});

// a hast text or raw node at UTF-16 offsets [a, b) of the source
const at = (type, value, a, b) => ({ type, value, position: { start: { offset: a }, end: { offset: b } } });
const stamp = (value, s, e) => ({ type: "element", tagName: "span", properties: { dataS: s, dataE: e }, children: [{ type: "text", value }] });

test("sourceSpans stamps text and raw nodes with code-point offsets and leaves generated text plain", () => {
  const source = "🎉 **hi** <b>x</b>\n";
  const tree = {
    type: "root",
    children: [
      {
        type: "element",
        tagName: "p",
        properties: {},
        children: [at("text", "🎉 ", 0, 3), { type: "element", tagName: "strong", properties: {}, children: [at("text", "hi", 5, 7)] }, at("text", " ", 9, 10), at("raw", "<b>", 10, 13)],
      },
      { type: "text", value: "\n" },
    ],
  };
  sourceSpans()(tree, { value: source });
  assert.deepEqual(tree.children[0].children, [
    stamp("🎉 ", 0, 2),
    { type: "element", tagName: "strong", properties: {}, children: [stamp("hi", 4, 6)] },
    stamp(" ", 8, 9),
    stamp("<b>", 9, 12),
  ]);
  assert.deepEqual(tree.children[1], { type: "text", value: "\n" });
});

test("a text whose source holds escapes or entities is cut into pieces whose source is exactly their text", () => {
  const source = "a \\* b &amp; c";
  const tree = { type: "root", children: [at("text", "a * b & c", 0, source.length)] };
  sourceSpans()(tree, { value: source });
  assert.deepEqual(tree.children, [stamp("a ", 0, 2), stamp("*", 2, 4), stamp(" b ", 4, 7), stamp("&", 7, 12), stamp(" c", 12, 14)]);
});

test("a base moves every stamp, for a block drawn from its slice of a longer source", () => {
  const tree = { type: "root", children: [at("text", "🎉 x", 0, 4)] };
  sourceSpans({ base: 10 })(tree, { value: "🎉 x" });
  assert.deepEqual(tree.children, [stamp("🎉 x", 10, 13)]);
});

test("inline code's text and a code block's are found in their source", () => {
  const inline = "`x y`";
  const code = { type: "root", children: [at("text", "x y", 0, inline.length)] };
  sourceSpans()(code, { value: inline });
  assert.deepEqual(code.children, [stamp("x y", 1, 4)]);

  const source = "```js\njs = 1;\n```\n";
  const block = { type: "element", tagName: "code", properties: {}, children: [{ type: "text", value: "js = 1;\n" }], position: { start: { offset: 0 }, end: { offset: 17 } } };
  const tree = { type: "root", children: [{ type: "element", tagName: "pre", properties: {}, children: [block] }] };
  sourceSpans()(tree, { value: source });
  assert.deepEqual(block.children, [stamp("js = 1;\n", 6, 14)]);
});

test("piecesOf skips a blockquote's prefix and gives up on text not in the source", () => {
  assert.deepEqual(piecesOf("a\nb", "a\n> b"), [
    [0, 2, 0, 2],
    [2, 3, 4, 5],
  ]);
  assert.equal(piecesOf("abc", "ab"), null);
});
