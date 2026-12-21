// A passage note's anchor as the page sends it (ui-spec.md section 30): the text file it is on, `target` ({name} for a
// file of the version, {item, path, side} for a code review's), the range [start, end) of the passage in code points of
// the source, and the quote, the source's exact slice there. The server fills the rest (prefix, suffix, lines, section
// and, for a text in git, sha), so the page never builds them.

// the most code points a passage's quote holds (the server's maxTextQuote, internal/service/text_anchor.go)
export const MAX_QUOTE = 2000;

// the anchor, or null when the passage is longer than MAX_QUOTE: the server would refuse its note
export function passageAnchor(source, { start, end }, target) {
  if (end - start > MAX_QUOTE) return null;
  const quote = [...source].slice(start, end).join("");
  return { kind: "text", ...target, start, end, quote };
}
