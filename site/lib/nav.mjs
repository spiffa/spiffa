// The menu, site/nav.json: its sections in order, each a label and repo paths (a * or ** pattern stands for the files
// it matches, sorted; @demos for the generated Demos page); labels, the name a page has in the menu where its title is
// too long for one, or another page's; github, the files that stay GitHub links; and landing, the landing's
// the README sections it shows and its Install action. A page's address comes from its path (paths.mjs), never from the
// menu.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { slugOf } from "./paths.mjs";

// the generated Demos page's item, and its content id
export const DEMOS = "@demos";
export const DEMOS_SLUG = "demos";

// the repo files that must be on the site or named as GitHub links: every doc, the page's docs, the agents' skill
// (skills/spiffa/, its references included), the README and the changelog
const MUST_MAP = [/^docs\/.+\.md$/, /^page\/docs\/[^/]+\.md$/, /^skills\/spiffa\/.+\.md$/, /^README\.md$/, /^CHANGELOG\.md$/];

// loadNav(root) → <root>/site/nav.json as written
export function loadNav(root) {
  return JSON.parse(readFileSync(join(root, "site", "nav.json"), "utf8"));
}

const isPattern = (item) => /[*?]/.test(item);
// a pattern as a regular expression: ** any number of folders, * any characters within one part of the path, ? one
function patternRe(pattern) {
  const re = pattern.replace(/[.+^${}()|[\]\\]/g, "\\$&").replace(/\*\*\/|\*\*|\*|\?/g, (m) =>
    ({ "**/": "(?:.+/)?", "**": ".*", "*": "[^/]*", "?": "[^/]" })[m]);
  return new RegExp(`^${re}$`);
}
// the files an item names: a pattern's matches sorted, else the item itself
function expandItem(item, files) {
  if (item === DEMOS || !isPattern(item)) return [item];
  const re = patternRe(item);
  return files.filter((file) => re.test(file)).sort();
}

// expandNav(nav, files) → {sections: [{label, items}], labels, github, landing} with every pattern expanded against files (repo
// paths) and @demos kept
export function expandNav(nav, files) {
  const list = [...files];
  return {
    sections: (nav.sections ?? []).map(({ label, items }) => ({ label, items: items.flatMap((item) => expandItem(item, list)) })),
    labels: nav.labels ?? {},
    github: (nav.github ?? []).flatMap((item) => expandItem(item, list)),
    landing: nav.landing,
  };
}

// unmapped(expanded, files) → the files that must be mapped and are in no section and not in github, sorted; the
// README is mapped by the landing
export function unmapped(expanded, files) {
  const mapped = new Set([...expanded.sections.flatMap((section) => section.items), ...expanded.github]);
  if (expanded.landing) mapped.add("README.md");
  return [...files].filter((file) => MUST_MAP.some((re) => re.test(file)) && !mapped.has(file)).sort();
}

// sidebar(expanded) → the menu as the build takes it: [{label, items: [{slug, label}]}], an item without a label named by
// its page's title
export function sidebar(expanded) {
  return expanded.sections.map(({ label, items }) => ({
    label,
    items: items.map((item) => ({ slug: item === DEMOS ? DEMOS_SLUG : slugOf(item), ...(expanded.labels[item] && { label: expanded.labels[item] }) })),
  }));
}

// navProblems(nav, files) → what is wrong with the menu itself: an entry that names no file (or a pattern that matches
// none), a menu entry that is not a Markdown page, a file in the menu twice, a label for a page that is not in it, two
// pages with one address
export function navProblems(nav, files) {
  const have = new Set(files);
  const list = [...have];
  const problems = [];
  for (const { items } of nav.sections ?? []) {
    for (const item of items) {
      if (item === DEMOS) continue;
      if (isPattern(item) ? expandItem(item, list).length === 0 : !have.has(item)) problems.push(`site/nav.json: ${item}: no such file`);
      else if (!item.endsWith(".md")) problems.push(`site/nav.json: ${item}: not a Markdown page`);
    }
  }
  const expanded = expandNav(nav, list);
  const seen = new Set();
  const slugs = new Map([["index", "README.md"]]);
  for (const item of [...expanded.sections.flatMap((section) => section.items), ...expanded.github]) {
    if (seen.has(item)) problems.push(`site/nav.json: ${item}: in the menu twice`);
    seen.add(item);
  }
  for (const item of Object.keys(expanded.labels)) if (!expanded.sections.some((section) => section.items.includes(item))) problems.push(`site/nav.json: labels: ${item}: not in the menu`);
  for (const item of new Set(expanded.sections.flatMap((section) => section.items))) {
    const id = item === DEMOS ? DEMOS_SLUG : slugOf(item);
    if (slugs.has(id)) problems.push(`site/nav.json: ${item}: its address is ${slugs.get(id)}'s`);
    else slugs.set(id, item);
  }
  return problems;
}

// sameNames(expanded, titles) → a line for every two pages the menu shows under one name; titles: a page's title by its
// repo path
export function sameNames(expanded, titles) {
  const named = new Map();
  const problems = [];
  for (const item of expanded.sections.flatMap((section) => section.items)) {
    const name = expanded.labels[item] ?? titles.get(item);
    if (name === undefined) continue;
    if (named.has(name)) problems.push(`site/nav.json: "${name}" is in the menu twice, for ${named.get(name)} and ${item}: give one of them a label`);
    else named.set(name, item);
  }
  return problems;
}
