// Two versions of a text compared (ui-spec.md section 30, "Compare"): block by block, the blocks being the markdown's
// top-level nodes, then word by word inside a block that changed, with Finnish word breaks where the browser has
// them. Every range is in Unicode code points of its source, as every range on the page is (text/sourcemap.js).
import { diffArrays, diffWords } from "diff";
import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import { unified } from "unified";
import { codePointsOf } from "./sourcemap.js";

// the parser react-markdown draws with (text/Markdown.jsx), so the blocks are the ones drawn
const parser = unified().use(remarkParse).use(remarkGfm);

// Each top-level block of a markdown source: {start, end} its range in code points (mdast counts UTF-16 units), text
// its source.
export function blocksOf(source) {
  const cp = codePointsOf(source);
  const blocks = [];
  for (const node of parser.parse(source).children) {
    const a = node.position?.start?.offset;
    const b = node.position?.end?.offset;
    if (typeof a === "number" && typeof b === "number") blocks.push({ start: cp(a), end: cp(b), text: source.slice(a, b) });
  }
  return blocks;
}

// the least word-level Dice similarity of a removed and an added block that pairs them as one block changed
const ALIKE = 0.5;
// a block's words, for their likeness and the counts of the summary line
const WORD = /[\p{L}\p{N}]+(?:[:'’][\p{L}\p{N}]+)*/gu;
export const wordsOf = (text) => text.match(WORD) ?? [];

// 2 · the words two texts share (as multisets) / all their words; 0 when neither has one
function dice(a, b) {
  const x = wordsOf(a.toLowerCase());
  const y = wordsOf(b.toLowerCase());
  if (x.length + y.length === 0) return 0;
  const left = new Map();
  for (const w of x) left.set(w, (left.get(w) ?? 0) + 1);
  let shared = 0;
  for (const w of y) {
    const n = left.get(w);
    if (n) {
      shared++;
      left.set(w, n - 1);
    }
  }
  return (2 * shared) / (x.length + y.length);
}

const normalised = (block) => block.text.replace(/\s+/g, " ").trim();

// The blocks of two versions of a markdown text aligned, in order: [{type: 'same'|'changed'|'added'|'removed', old?,
// new?}], each side a block of blocksOf. Blocks equal but for their whitespace are the same; of a run of removed
// blocks next to added ones, the first removed and the first added are one block changed while their words are alike
// (Dice at least 0.5), and so on in order; the rest are removed and added.
export function alignBlocks(oldSrc, newSrc) {
  const before = blocksOf(oldSrc);
  const after = blocksOf(newSrc);
  const changes = [];
  let removed = [];
  let added = [];
  // a run of removed and added blocks, paired
  const flush = () => {
    let k = 0;
    while (k < removed.length && k < added.length && dice(removed[k].text, added[k].text) >= ALIKE) {
      changes.push({ type: "changed", old: removed[k], new: added[k] });
      k++;
    }
    for (const old of removed.slice(k)) changes.push({ type: "removed", old });
    for (const now of added.slice(k)) changes.push({ type: "added", new: now });
    removed = [];
    added = [];
  };
  let i = 0;
  let j = 0;
  for (const part of diffArrays(before.map(normalised), after.map(normalised))) {
    if (part.removed) {
      removed.push(...before.slice(i, i + part.count));
      i += part.count;
    } else if (part.added) {
      added.push(...after.slice(j, j + part.count));
      j += part.count;
    } else {
      flush();
      for (let k = 0; k < part.count; k++) changes.push({ type: "same", old: before[i + k], new: after[j + k] });
      i += part.count;
      j += part.count;
    }
  }
  flush();
  return changes;
}

// Whether this browser's Finnish word breaks keep a colon form ("SM:ssä") one word: some ICU builds cut it at the colon.
export function keepsColonForms() {
  if (typeof Intl.Segmenter !== "function") return false;
  const words = [...new Intl.Segmenter("fi", { granularity: "word" }).segment("SM:ssä")].filter((s) => s.isWordLike);
  return words.length === 1 && words[0].segment === "SM:ssä";
}

// The Finnish word breaks for diffWords where they keep colon forms whole, else undefined (jsdiff's own tokenizer).
let segmenter;
export function fiSegmenter() {
  if (segmenter === undefined) segmenter = keepsColonForms() ? new Intl.Segmenter("fi", { granularity: "word" }) : null;
  return segmenter ?? undefined;
}

// how long a block's word comparison may take, and the most edits it looks for
const TIMEOUT = 200;
const MAX_EDIT_LENGTH = 4000;

// The words added to block text b and removed from block text a, as [start, end] code-point ranges in each, without
// the spaces around them; timedOut when the comparison ran out of time or edits (then nothing is listed, and the block
// shows whole as removed and added).
export function wordDiff(a, b) {
  const parts = diffWords(a, b, { intlSegmenter: fiSegmenter(), timeout: TIMEOUT, maxEditLength: MAX_EDIT_LENGTH });
  if (!parts) return { added: [], removed: [], timedOut: true };
  const added = [];
  const removed = [];
  // jsdiff gives an unchanged part the new text's whitespace, so the old side is walked in a itself: its cursor i
  // steps over a's own whitespace and matches only the part's other characters, which both texts share.
  const old = [...a];
  const space = /\s/u;
  let i = 0;
  let j = 0;
  // the range in a of a part's characters that are not whitespace, from cursor i, which it moves past them
  const walkOld = (value) => {
    let start = null;
    for (const ch of value) {
      if (space.test(ch)) continue;
      while (i < old.length && space.test(old[i])) i++;
      if (start === null) start = i;
      i++;
    }
    return start === null ? null : [start, i];
  };
  for (const part of parts) {
    if (part.added) {
      const length = [...part.value].length;
      const lead = [...part.value.match(/^\s*/)[0]].length;
      const trail = [...part.value.match(/\s*$/)[0]].length;
      if (lead < length) added.push([j + lead, j + length - trail]);
      j += length;
    } else if (part.removed) {
      const r = walkOld(part.value);
      if (r) removed.push(r);
    } else {
      walkOld(part.value);
      j += [...part.value].length;
    }
  }
  return { added, removed, timedOut: false };
}
