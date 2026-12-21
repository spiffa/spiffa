// Links in a repo Markdown file, rewritten for the site. remark only finds the links, pictures, definitions and HTML
// and where they stand; each new address is spliced into the source text at that offset, right to left, so tables,
// code and everything else stay byte for byte as written. The Markdown is never printed back from a tree.
//
// A link resolves, relative to the file it is in:
//   1. to a page of the site: the base, the page's address and the anchor (GitHub's heading ids are the site's);
//   2. to the README with an anchor that is not on the landing: GitHub's README with that anchor, when the README has
//      that heading (else it is a problem: GitHub's README is outside the site's own link check);
//   3. to any other file or folder of the checkout: its GitHub blob or tree;
//   4. else it is a problem, named with the file and the link.
// A picture (an image, the definition an image reference uses, or an src, srcset or poster in HTML) is copied into
// the site and shown from there. A link to the site's own address is checked as the page it names. Other addresses,
// mail links and same-page anchors stay.
// A comment <!-- clip: NAME --> becomes that demo clip (clips.mjs), nothing while the site has no clips.
// A <picture> with a dark source becomes a picture for each theme of the site's own toggle, and with sources for a phone
// for each width.
// A placeholder in angle brackets, such as <URL>, is shown: Markdown takes it for a tag, and browsers show nothing.
// Code blocks and code spans are never touched; a mermaid block is dropped (the site has no mermaid). A heading line
// inside an HTML block (no blank line after the HTML) is a problem: it is the block's text, not a heading.
import { posix } from "node:path";
import GithubSlugger from "github-slugger";
import remarkFrontmatter from "remark-frontmatter";
import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import { unified } from "unified";
import { SKIP, visit } from "unist-util-visit";
import { clipOf, figure, markersIn } from "./clips.mjs";
import { sitePath } from "./paths.mjs";

const markdown = unified().use(remarkParse).use(remarkGfm).use(remarkFrontmatter, ["yaml"]);

// parse(text) → the mdast tree, every node with its offsets in text
export const parse = (text) => markdown.parse(text);

// plainText(node) → the node's text without its Markdown: a link's words, a code span's code
export function plainText(node) {
  if (node.type === "text" || node.type === "inlineCode") return node.value;
  return (node.children ?? []).map(plainText).join("");
}

// headingIds(text) → the ids GitHub and the site give the headings of text, in one document
export function headingIds(text) {
  const slugger = new GithubSlugger();
  const ids = new Set();
  visit(parse(text), "heading", (node) => void ids.add(slugger.slug(plainText(node))));
  return ids;
}

// the pages of a ctx by address, and the folders of its files, worked out once per ctx
const derived = new WeakMap();
function lookups(ctx) {
  let d = derived.get(ctx);
  if (!d) {
    const folders = new Set([""]);
    for (const file of ctx.files) for (let i = file.indexOf("/"); i !== -1; i = file.indexOf("/", i + 1)) folders.add(file.slice(0, i));
    d = { byPath: new Map([...ctx.pages].map((page) => [sitePath(page), page])), folders };
    derived.set(ctx, d);
  }
  return d;
}

// resolveUrl(url, from, ctx, kind) → what the url written in the file `from` becomes on the site:
// {url} its new address, with {copy} the repo file to copy for a picture; {problem}; or {} to keep it as written.
// kind is "link" or "picture".
export function resolveUrl(url, from, ctx, kind = "link") {
  const { settings } = ctx;
  if (!url || url.startsWith("?")) return {};
  if (url.startsWith("#")) return from === "README.md" ? target("README.md", "", url, false, kind, ctx) : {};
  if (/^[a-z][a-z0-9+.-]*:/i.test(url) || url.startsWith("//")) {
    let address;
    try {
      address = new URL(url, settings.siteUrl);
    } catch {
      return {};
    }
    const home = new URL(settings.siteUrl);
    if (address.origin !== home.origin || !`${address.pathname}/`.startsWith(home.pathname)) return {};
    // the site's own address: the page it names, as if the link were relative
    let path = `/${address.pathname.slice(home.pathname.length)}`;
    if (!path.endsWith("/")) path += "/";
    const page = lookups(ctx).byPath.get(path);
    if (!page) return { problem: `no page at ${settings.base}${path}` };
    return target(page, "", address.hash, false, kind, ctx);
  }
  const [, rawPath, query = "", hash = ""] = /^([^?#]*)(\?[^#]*)?(#.*)?$/.exec(url);
  let path;
  try {
    path = decodeURIComponent(rawPath);
  } catch {
    path = rawPath;
  }
  const joined = path.startsWith("/") ? path.slice(1) : posix.join(posix.dirname(from), path);
  const normal = posix.normalize(joined).replace(/\/$/, "");
  if (normal === ".." || normal.startsWith("../")) return { problem: "outside the repository" };
  return target(normal === "." ? "" : normal, query, hash, path.endsWith("/"), kind, ctx);
}

// target(path, query, hash, folder, kind, ctx) → resolveUrl's answer for a repo path
function target(path, query, hash, folder, kind, ctx) {
  const { base, repo } = ctx.settings;
  if (kind === "picture") {
    if (!ctx.files.has(path)) return { problem: "no such file" };
    if (!path.startsWith("docs/")) return { problem: "the site shows pictures from docs/ only" };
    return { url: `${base}/${encodeURI(path)}${query}${hash}`, copy: path };
  }
  if (ctx.pages.has(path)) {
    if (path === "README.md" && hash.length > 1) {
      let id = hash.slice(1);
      try {
        id = decodeURIComponent(id);
      } catch {
        // kept as written
      }
      if (!ctx.landingIds.has(id)) return ctx.readmeIds.has(id) ? { url: `${repo}${hash}` } : { problem: `no heading ${hash} in README.md` };
    }
    return { url: `${base}${sitePath(path)}${hash}` };
  }
  if (ctx.files.has(path)) return { url: `${repo}/blob/main/${encodeURI(path)}${query}${hash}` };
  if (lookups(ctx).folders.has(path)) return { url: `${repo}/tree/main/${encodeURI(path)}${path && folder ? "/" : ""}${query}${hash}` };
  return { problem: "no such file" };
}

// the offset of the ] that closes the [ at i, past escapes and nested brackets; -1 when none does
function closeBracket(src, i) {
  for (let depth = 0; i < src.length; i++) {
    if (src[i] === "\\") i++;
    else if (src[i] === "[") depth++;
    else if (src[i] === "]" && --depth === 0) return i;
  }
  return -1;
}
// the span [start, end) of the destination that starts at or after i (spaces and one line break first): inside <…>,
// else up to a space or the ) that closes the link
function destinationAt(src, i) {
  while (src[i] === " " || src[i] === "\t") i++;
  if (src[i] === "\r") i++;
  if (src[i] === "\n") i++;
  while (src[i] === " " || src[i] === "\t") i++;
  if (src[i] === "<") {
    let end = i + 1;
    while (end < src.length && src[end] !== ">" && src[end] !== "\n") end += src[end] === "\\" ? 2 : 1;
    return [i + 1, end];
  }
  let end = i;
  for (let depth = 0; end < src.length && !/\s/.test(src[end]); end++) {
    if (src[end] === "\\") end++;
    else if (src[end] === "(") depth++;
    else if (src[end] === ")" && depth-- === 0) break;
  }
  return [i, end];
}
// the span of an inline link's or image's destination; undefined for an autolink, which has none; null when it is not
// where the syntax puts it
function linkDestination(src, node) {
  const open = node.position.start.offset + (node.type === "image" ? 1 : 0);
  if (src[open] !== "[") return undefined;
  const close = node.type === "link" && node.children.length
    ? src.indexOf("]", node.children.at(-1).position.end.offset)
    : closeBracket(src, open);
  if (close === -1 || src[close + 1] !== "(") return null;
  return destinationAt(src, close + 2);
}
// the span of a definition's destination ([label]: destination "title")
function definitionDestination(src, node) {
  const close = closeBracket(src, src.indexOf("[", node.position.start.offset));
  if (close === -1 || src[close + 1] !== ":") return null;
  return destinationAt(src, close + 2);
}

// attributes(tag) → a tag's attributes: [{name, value, start, end}], start and end the value's span within the tag
// (value undefined for a bare attribute)
export function attributes(tag) {
  const name = /^<\/?[a-z][a-z0-9-]*/i.exec(tag)[0].length;
  const re = /([^\s"'<>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/dg;
  re.lastIndex = name;
  const out = [];
  for (let m; (m = re.exec(tag));) {
    const group = [2, 3, 4].find((g) => m[g] !== undefined);
    out.push({ name: m[1].toLowerCase(), value: group && m[group], start: group && m.indices[group][0], end: group && m.indices[group][1] });
  }
  return out;
}
const attr = (attrs, name) => attrs.find((a) => a.name === name)?.value;
// the first heading line inside an HTML block, which CommonMark ends only at a blank line (so the heading is the
// block's text); null when there is none. A comment, <pre>, <script>, <style> or <textarea> (blocks that end at their
// closing tag) may hold a # line on purpose, so do comments inside other blocks.
function swallowedHeading(html) {
  if (/^ {0,3}<(?:(?:pre|script|style|textarea)(?=[\s>]|$)|[!?])/i.test(html)) return null;
  return /\n {0,3}(#{1,6}(?:[ \t][^\n]*)?)$/m.exec(html.replace(/<!--[\s\S]*?-->/g, ""))?.[1].trim() ?? null;
}
// whether an HTML node is a placeholder rather than HTML: words in angle brackets, the first of them no tag the docs are
// written with (the list is of those that may stand without attributes)
const TAGS = /^(?:a|b|blockquote|br|code|details|div|em|h[1-6]|hr|i|img|kbd|li|ol|p|picture|pre|small|span|strong|sub|summary|sup|table|tbody|td|th|thead|tr|u|ul)$/i;
const isPlaceholder = (html) => {
  const word = /^<([a-z][\w-]*)(?: [\w-]+)*>$/i.exec(html)?.[1];
  return word !== undefined && !TAGS.test(word);
};
// placeholders(text) → [{line, text}]: the placeholders of a Markdown text that are not written \<as this>, nor as code:
// GitHub shows nothing for them
export function placeholders(text) {
  const found = [];
  visit(parse(text), "html", (node) => void (isPlaceholder(node.value) && found.push({ line: node.position.start.line, text: node.value })));
  return found;
}
// labelCells(text) → text with each cell of its tables, but a row's first, after the name of its column, in a
// <span class="cell-label">: a narrow screen shows a row as a block, where the names cannot stand above the columns
export function labelCells(text) {
  const spans = [];
  visit(parse(text), "table", (table) => {
    const names = table.children[0].children.map(plainText);
    for (const row of table.children.slice(1)) row.children.forEach((cell, i) => {
      if (i > 0 && names[i] && cell.children.length) spans.push([cell.children[0].position.start.offset, names[i]]);
    });
  });
  return spans.sort((a, b) => b[0] - a[0]).reduce((out, [at, name]) => `${out.slice(0, at)}<span class="cell-label">${name}</span> ${out.slice(at)}`, text);
}
// candidates(srcset) → an srcset's candidates: [{url, rest}], rest the width or density written after the url
export const candidates = (srcset) => srcset.split(",").map((c) => c.trim()).filter(Boolean).map((c) => {
  const [url, ...rest] = c.split(/\s+/);
  return { url, rest: rest.join(" ") };
});

// rewrite(text, from, ctx) → {text, problems, copies}: text (the file at repo path `from`, or a part of it) with its
// links and pictures resolved for the site and its mermaid blocks dropped; problems, each "<from>: <link>: <why>";
// copies, the repo paths of the pictures it shows. ctx = {pages, files, settings, landingIds, readmeIds, clips}: the
// repo paths of the site's pages and of the checkout's files (Sets), loadSettings' answer, the ids of the landing's
// headings and of all the README's, and the demo clips (loadClips' films); with sizeOf(path) → {width, height} of a
// picture, screenshots keep their place while they load.
export function rewrite(text, from, ctx) {
  const edits = [];
  const problems = [];
  const copies = new Set();
  // resolve(url, kind) → the new address to write, or null to keep what is written
  const resolve = (url, kind) => {
    const r = resolveUrl(url, from, ctx, kind);
    if (r.problem) problems.push(`${from}: ${url}: ${r.problem}`);
    if (r.copy) copies.add(r.copy);
    return r.url ?? null;
  };
  const splice = (start, end, url, kind) => {
    const to = resolve(url, kind);
    if (to !== null && to !== text.slice(start, end)) edits.push({ start, end, text: to });
  };
  const srcset = (value) => candidates(value).map(({ url, rest }) => [resolve(url, "picture") ?? url, rest].filter(Boolean).join(" ")).join(", ");

  const tree = parse(text);
  // the definitions a picture uses (![alt][id]) are pictures; ids as mdast normalises them, so they match
  const pictureIds = new Set();
  visit(tree, "imageReference", (node) => void pictureIds.add(node.identifier));
  const runs = [];
  visit(tree, (node) => {
    const [start, end] = node.position ? [node.position.start.offset, node.position.end.offset] : [];
    if (node.type === "code") {
      if (node.lang === "mermaid") edits.push({ start, end, text: "" });
      return SKIP;
    }
    if (node.type === "html") {
      const names = /^\s*<!--/.test(node.value) ? markersIn(node.value) : [];
      if (names.length) {
        const clips = names.map((name) => clipOf(ctx.clips, name));
        names.forEach((name, i) => !clips[i] && ctx.clips.length && problems.push(`${from}: clip "${name}" is not in clips.json`));
        edits.push({ start, end, text: clips.filter(Boolean).map((clip) => figure(clip, ctx.settings)).join("\n") });
        return;
      }
      if (isPlaceholder(node.value)) edits.push({ start, end: start + 1, text: "&lt;" });
      const heading = swallowedHeading(node.value);
      if (heading) problems.push(`${from}: ${heading}: a heading inside an HTML block: put a blank line before it`);
    }
    if (node.type === "link" || node.type === "image") {
      const span = linkDestination(text, node);
      if (span) splice(span[0], span[1], node.url, node.type === "image" ? "picture" : "link");
      else if (span === undefined) resolve(node.url, "link"); // an autolink: only checked
      else problems.push(`${from}: ${node.url}: the sync cannot find where this link's address is written`);
    } else if (node.type === "definition") {
      const span = definitionDestination(text, node);
      if (span) splice(span[0], span[1], node.url, pictureIds.has(node.identifier) ? "picture" : "link");
      else problems.push(`${from}: ${node.url}: the sync cannot find where this link's address is written`);
    }
    // HTML: the runs of html nodes side by side (an inline <picture> is several nodes, with spaces between)
    if (node.children) {
      let run = null;
      for (const child of node.children) {
        if (child.type === "html") run = [run ? run[0] : child.position.start.offset, child.position.end.offset, node.type === "root"];
        else if (run && !(child.type === "text" && !child.value.trim())) {
          runs.push(run);
          run = null;
        }
      }
      if (run) runs.push(run);
    }
  });

  for (const [start, end, block] of runs) {
    const html = text.slice(start, end);
    const done = [...html.matchAll(/<!--[\s\S]*?-->/g)].map((m) => [m.index, m.index + m[0].length]);
    const inside = (i) => done.some(([a, b]) => i >= a && i < b);
    // a <picture> with a dark <source>: an <img> for each theme, shown by its class, and when it has sources for a phone
    // (max-width) for each width too, that one loaded alone (lazy: a picture that is not shown never is). One that stands
    // by itself, a screenshot, leads to its own file, to be looked at closely.
    for (const m of html.matchAll(/<picture\b[^>]*>[\s\S]*?<\/picture\s*>/gi)) {
      if (inside(m.index)) continue;
      const img = /<img\b[^>]*>/i.exec(m[0]);
      const own = img && attributes(img[0]);
      const sources = [...m[0].matchAll(/<source\b[^>]*>/gi)].map((s) => attributes(s[0])).filter((a) => attr(a, "srcset")).map((a) => {
        const media = attr(a, "media") ?? "";
        return { srcset: attr(a, "srcset"), dark: /prefers-color-scheme:\s*dark/i.test(media), narrow: /max-width/i.test(media) };
      });
      const find = (dark, narrow) => sources.find((s) => s.dark === dark && s.narrow === narrow);
      if (!own || !find(true, false)) continue;
      const phone = find(true, true) && find(false, true);
      const shows = [[find(true, false), "dark-only"], [{ srcset: attr(own, "src") }, "light-only"], ...(phone ? [[find(true, true), "dark-only"], [find(false, true), "light-only"]] : [])];
      const pictures = shows.map(([{ srcset: set, narrow = false }, theme]) => {
        const path = candidates(set)[0].url;
        const { url = path, copy, problem } = resolveUrl(path, from, ctx, "picture");
        if (problem) problems.push(`${from}: ${path}: ${problem}`);
        if (copy) copies.add(copy);
        const cls = [phone && (narrow ? "narrow-only" : "wide-only"), theme].filter(Boolean).join(" ");
        const size = (block && copy && ctx.sizeOf?.(copy)) || null;
        const rest = own.filter((a) => !["src", "srcset", "class"].includes(a.name));
        const all = [{ name: "src", value: url }, ...rest, ...(size ? [{ name: "width", value: String(size.width) }, { name: "height", value: String(size.height) }] : []), ...(block ? [{ name: "loading", value: "lazy" }] : []), { name: "class", value: cls }];
        const tag = `<img ${all.map((a) => (a.value === undefined ? a.name : `${a.name}="${a.value.replaceAll('"', "&quot;")}"`)).join(" ")}>`;
        return block ? `<a class="${cls}" href="${url}">${tag}</a>` : tag;
      });
      edits.push({ start: start + m.index, end: start + m.index + m[0].length, text: block ? `<div class="still">\n${pictures.join("\n")}\n</div>` : pictures.join("\n") });
      done.push([m.index, m.index + m[0].length]);
    }
    // every other tag's addresses
    for (const t of html.matchAll(/<[a-z][a-z0-9-]*\b[^>]*>/gi)) {
      if (inside(t.index)) continue;
      for (const a of attributes(t[0])) {
        if (a.value === undefined || !["src", "srcset", "href", "poster"].includes(a.name)) continue;
        const at = start + t.index;
        if (a.name === "srcset") {
          const to = srcset(a.value);
          if (to !== a.value) edits.push({ start: at + a.start, end: at + a.end, text: to });
        } else splice(at + a.start, at + a.end, a.value, a.name === "href" ? "link" : "picture");
      }
    }
  }

  edits.sort((a, b) => b.start - a.start);
  let out = text;
  for (let i = 0; i < edits.length; i++) {
    if (i > 0 && edits[i].end > edits[i - 1].start) throw new Error(`${from}: two edits overlap at offset ${edits[i].start}`);
    out = out.slice(0, edits[i].start) + edits[i].text + out.slice(edits[i].end);
  }
  return { text: out, problems, copies: [...copies] };
}
