import { codePointsOf } from "./sourcemap.js";

// The rehype plugin that stamps a markdown text's drawn text with its source offsets (ui-spec.md section 30), so a
// selection on the page maps to the source (text/sourcemap.js). Every text node with a position becomes
// `<span data-s data-e>`, its source range in code points (unist's offsets count UTF-16 units). So does every raw node
// (raw HTML), with a text child holding its value: react-markdown turns raw nodes into text without a position only
// after the rehype plugins run, and raw HTML then shows as text that takes notes like any other. Text without a
// position (generated) stays plain.
//
// Where a node's source is not its text (an escape `\*`, an entity `&amp;`, inline code's backticks, a blockquote's
// `> ` on a later line), the node is cut into pieces whose source is exactly their text, each escape or entity a piece
// of its own: a selection then maps to the source exactly, and one inside an entity takes all of it.
//
// `base` is added to every offset: a block drawn alone from its slice of a longer source (text/Compare.jsx) is stamped
// with its offsets in the whole.

// what markdown escapes with a backslash
const ESCAPABLE = /[!-/:-@[-`{-~]/;
// a character reference: decimal, hexadecimal or named
const REFERENCE = /^&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{0,31});/;
// a fenced code block's opening fence
const FENCE = /^ {0,3}(`{3,}|~{3,})/;

// The pieces of `text` in `src` (its node's source), as [textStart, textEnd, srcStart, srcEnd] in UTF-16 units, or
// null when the text cannot be found in it in order. A run of characters that are the same in both is one piece; an
// escape or a character reference is one piece of its own; source characters that are not in the text (syntax,
// line prefixes) lie between pieces.
export function piecesOf(text, src, from = 0) {
  const pieces = [];
  let run = null;
  const end = () => {
    if (run) pieces.push(run);
    run = null;
  };
  let i = from;
  let j = 0;
  while (j < text.length) {
    if (i >= src.length) return null;
    const c = src[i];
    if (c === "\\" && ESCAPABLE.test(src[i + 1] ?? "") && text[j] === src[i + 1]) {
      end();
      pieces.push([j, j + 1, i, i + 2]);
      i += 2;
      j += 1;
      continue;
    }
    const reference = c === "&" && REFERENCE.exec(src.slice(i, i + 40));
    if (reference && !text.startsWith(reference[0], j)) {
      end();
      // what it stands for: one code point (two units for one past U+FFFF)
      const units = text.codePointAt(j) > 0xffff ? 2 : 1;
      pieces.push([j, j + units, i, i + reference[0].length]);
      i += reference[0].length;
      j += units;
      continue;
    }
    if (c === text[j]) {
      if (run && run[1] === j && run[3] === i) {
        run[1] += 1;
        run[3] += 1;
      } else {
        end();
        run = [j, j + 1, i, i + 1];
      }
      i += 1;
      j += 1;
      continue;
    }
    i += 1;
  }
  end();
  return pieces;
}

// a stamped span of `value`, at source offsets s and e in code points
const stamped = (value, s, e) => ({ type: "element", tagName: "span", properties: { dataS: s, dataE: e }, children: [{ type: "text", value }] });

// The stamped spans of a node's `value` at UTF-16 offsets [start, end) of the source, cut into pieces where they differ
// (piecesOf from `from` in the node's source); one span for the whole when the text is not found in order.
function stampsOf(value, source, start, end, cp, from = 0) {
  const src = source.slice(start, end);
  if (src === value) return [stamped(value, cp(start), cp(end))];
  const pieces = piecesOf(value, src, from);
  if (!pieces) return [stamped(value, cp(start), cp(end))];
  return pieces.map(([ts, te, ss, se]) => stamped(value.slice(ts, te), cp(start + ss), cp(start + se)));
}

const offsetsOf = (node) => {
  const a = node.position?.start?.offset;
  const b = node.position?.end?.offset;
  return typeof a === "number" && typeof b === "number" ? [a, b] : null;
};

export function sourceSpans({ base = 0 } = {}) {
  return (tree, file) => {
    const source = String(file.value ?? "");
    const local = codePointsOf(source);
    const cp = (i) => base + local(i);
    const walk = (parent) => {
      const out = [];
      for (const node of parent.children) {
        const at = offsetsOf(node);
        if ((node.type === "text" || node.type === "raw") && node.value && at) {
          out.push(...stampsOf(node.value, source, at[0], at[1], cp));
        } else if (node.type === "element" && node.tagName === "code" && node.children.length === 1 && node.children[0].type === "text" && at) {
          // a code block's text has no position of its own: it is found in its block's source, past a fenced block's
          // opening line
          const [text] = node.children;
          const src = source.slice(at[0], at[1]);
          if (!offsetsOf(text) && text.value) node.children = stampsOf(text.value, source, at[0], at[1], cp, FENCE.test(src) ? src.indexOf("\n") + 1 : 0);
          else walk(node);
          out.push(node);
        } else {
          if (node.children) walk(node);
          out.push(node);
        }
      }
      parent.children = out;
    };
    walk(tree);
  };
}
