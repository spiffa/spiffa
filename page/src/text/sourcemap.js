// Where a passage of a text drawn on the page is in its source (ui-spec.md section 30). Every range on the page is
// in Unicode code points of the source, as the server's text anchors are; the DOM counts UTF-16 units. The drawn
// text's source offsets ride on its stamped spans (`<span data-s data-e>`, text/sourceSpans.js); text outside them
// (a list's numbers, the spaces between blocks) is generated and has no place in the source.

const isHigh = (c) => c >= 0xd800 && c <= 0xdbff;
const isLow = (c) => c >= 0xdc00 && c <= 0xdfff;

// the number of code points in str before its UTF-16 index i
export function utf16ToCodePoint(str, i) {
  let n = 0;
  for (let j = 0; j < i && j < str.length; j++) {
    if (!(isLow(str.charCodeAt(j)) && j > 0 && isHigh(str.charCodeAt(j - 1)))) n++;
  }
  return n;
}

// the UTF-16 index in str of its code point i (str.length past its end)
export function codePointToUtf16(str, i) {
  let j = 0;
  for (let n = 0; n < i && j < str.length; n++) j += str.codePointAt(j) > 0xffff ? 2 : 1;
  return j;
}

// utf16ToCodePoint on one long str, for many indexes: a function of the UTF-16 index, each answered by a binary
// search over the str's surrogate pairs (none: the index itself)
export function codePointsOf(str) {
  const pairs = [];
  for (let j = 0; j + 1 < str.length; j++) {
    if (isHigh(str.charCodeAt(j)) && isLow(str.charCodeAt(j + 1))) pairs.push(j++);
  }
  if (pairs.length === 0) return (i) => i;
  return (i) => {
    // the pairs that start before i: each counts one code point for two units
    let lo = 0;
    let hi = pairs.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (pairs[mid] < i - 1) lo = mid + 1;
      else hi = mid;
    }
    return i - lo;
  };
}

// a stamped span's source range and its text
const spanOf = (el) => ({ s: Number(el.dataset.s), e: Number(el.dataset.e), text: el.textContent });

// The source offset of UTF-16 index k in a stamped span's text: exact while the span's source is as long as its text,
// else (an entity, an escape, a run whose source has more than its text) by the nearest end of the span.
function offsetIn({ s, e, text }, k) {
  const at = utf16ToCodePoint(text, k);
  const length = utf16ToCodePoint(text, text.length);
  if (e - s === length) return s + at;
  return at <= length - at ? Math.min(s + at, e) : Math.max(e - (length - at), s);
}

// The UTF-16 index in a stamped span's text of source offset cp, offsetIn's inverse.
function indexIn({ s, e, text }, cp) {
  const length = utf16ToCodePoint(text, text.length);
  const at = e - s === length ? cp - s : cp - s <= e - cp ? Math.min(cp - s, length) : Math.max(length - (e - cp), 0);
  return codePointToUtf16(text, at);
}

// the root's stamped spans, in the order of the document
const spansOf = (root) => [...root.querySelectorAll("[data-s]")];

// The first of `spans` (in the document's order) for which pred holds, pred holding for all after it; spans.length for
// none.
function firstWhere(spans, pred) {
  let lo = 0;
  let hi = spans.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (pred(spans[mid])) hi = mid;
    else lo = mid + 1;
  }
  return lo;
}

// The source range {start, end} of a DOM range in root, in code points; null when it holds no source text. A boundary
// inside a stamped span maps into it (offsetIn); one in generated text, or between elements, moves to the next stamped
// span for the start and to the previous one for the end, so a selection from a list's number starts at its item's text.
export function rangeToSource(root, range) {
  const spans = spansOf(root);
  if (spans.length === 0) return null;
  const point = (node, offset) => {
    const r = document.createRange();
    r.setStart(node, offset);
    return r;
  };
  const from = point(range.startContainer, range.startOffset);
  const to = point(range.endContainer, range.endOffset);
  // the boundary's index in a span's text, the span holding it: the length of the text from the span's start to it
  const within = (span, node, offset) => {
    const r = document.createRange();
    r.setStart(span, 0);
    r.setEnd(node, offset);
    return r.toString().length;
  };

  // the start: in the first span that ends after it
  const first = firstWhere(spans, (el) => from.comparePoint(el, el.childNodes.length) === 1);
  if (first === spans.length) return null;
  const a = spans[first];
  const start = from.comparePoint(a, 0) === 1 ? spanOf(a).s : offsetIn(spanOf(a), within(a, range.startContainer, range.startOffset));

  // the end: in the last span that starts before it
  const last = firstWhere(spans, (el) => to.comparePoint(el, 0) !== -1) - 1;
  if (last < 0) return null;
  const b = spans[last];
  const end = to.comparePoint(b, b.childNodes.length) !== 1 ? spanOf(b).e : offsetIn(spanOf(b), within(b, range.endContainer, range.endOffset));

  return start < end ? { start, end } : null;
}

// The DOM range in root of the source range [start, end) in code points, rangeToSource's inverse; null when no stamped
// text lies in it. It starts in the span that holds start, or the first after it, and ends in the span that holds end,
// or the last before it.
export function sourceToRange(root, start, end) {
  if (!(start < end)) return null;
  let a = null;
  let b = null;
  for (const el of spansOf(root)) {
    const span = spanOf(el);
    if (span.e > start && (!a || span.s < a.span.s)) a = { el, span };
    if (span.s < end && (!b || span.e > b.span.e)) b = { el, span };
  }
  if (!a || !b) return null;
  const range = document.createRange();
  const textOf = (el) => el.firstChild ?? el;
  range.setStart(textOf(a.el), start <= a.span.s ? 0 : indexIn(a.span, start));
  range.setEnd(textOf(b.el), end >= b.span.e ? b.span.text.length : indexIn(b.span, end));
  return range.collapsed ? null : range;
}
