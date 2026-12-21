// The README in parts, for the landing: the intro (what comes after the H1, before the first ## heading) and each
// ## section. The landing shows the intro and the sections site/nav.json names.
import { visit } from "unist-util-visit";
import { attributes, parse, plainText } from "./links.mjs";

// the README's parts as spans [start, end) of text, trimmed: "" → the intro, each ## heading's text → its section
function partSpans(text, tree) {
  const top = tree.children;
  const first = top[0];
  const isH1 = first && ((first.type === "heading" && first.depth === 1) || (first.type === "html" && /^<h1[\s>]/i.test(first.value)));
  const h2 = top.filter((node) => node.type === "heading" && node.depth === 2);
  const from = (node) => node.position.start.offset;
  const trimmed = (start, end) => {
    while (start < end && /\s/.test(text[start])) start++;
    while (end > start && /\s/.test(text[end - 1])) end--;
    return [start, end];
  };
  const spans = new Map();
  spans.set("", trimmed(isH1 ? first.position.end.offset : 0, h2.length ? from(h2[0]) : text.length));
  h2.forEach((node, i) => spans.set(plainText(node).trim(), trimmed(from(node), i + 1 < h2.length ? from(h2[i + 1]) : text.length)));
  return spans;
}

// readmeSections(text) → Map: "" → the intro; each ## heading's text → its section, from its heading line on. The parts
// are the README's own text, trimmed.
export function readmeSections(text) {
  return new Map([...partSpans(text, parse(text))].map(([name, [start, end]]) => [name, text.slice(start, end)]));
}

// landingMarkdown(text, names) → the landing's Markdown, from the README's text: the intro and the sections named that
// the README has, in that order, then the README's link definitions written outside them. A reference ([x][id]) only
// resolves when its definition is in the same text, and a README keeps its definitions at its end, outside the landing.
export function landingMarkdown(text, names) {
  const tree = parse(text);
  const spans = partSpans(text, tree);
  const shown = ["", ...names.filter((name) => spans.has(name))].map((name) => spans.get(name)).filter(([start, end]) => end > start);
  const definitions = [];
  visit(tree, "definition", (node) => {
    const [start, end] = [node.position.start.offset, node.position.end.offset];
    if (!shown.some(([a, b]) => start >= a && end <= b)) definitions.push(text.slice(start, end));
  });
  return [...shown.map(([start, end]) => text.slice(start, end)), ...(definitions.length ? [definitions.join("\n")] : [])].join("\n\n");
}

// isThemedPicture(node) → whether a node of a tree is an HTML block with a <picture> that has a dark source: a
// screenshot in both themes
export const isThemedPicture = (node) => node.type === "html" && !/^<h1[\s>]/i.test(node.value) && /<picture\b[\s\S]*prefers-color-scheme:\s*dark/i.test(node.value);

// readmePictures(text) → the README's themed pictures in order, its heading's logo aside: [{html, alt}]
export function readmePictures(text) {
  return parse(text).children.filter(isThemedPicture).map(({ value }) => {
    const img = /<img\b[^>]*>/i.exec(value)?.[0];
    return { html: value, alt: (img && attributes(img).find((a) => a.name === "alt")?.value) || "" };
  });
}
