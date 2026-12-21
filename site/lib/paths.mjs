// Where a repo file lives on the site. Its address comes from its repo path alone, so anyone can compute it and the
// menu (site/nav.json) decides only grouping and order: the leading docs/ and the .md go, and SKILL.md and README.md
// stand for their folder.
//   docs/commands.md → /commands/          docs/guide/first-steps.md → /guide/first-steps/
//   skills/spiffa/SKILL.md → /skills/spiffa/   page/docs/automation.md → /page/docs/automation/
//   CHANGELOG.md → /changelog/              README.md → / (the landing)
// The addresses are under the site's base (/spiffa).
import { slug } from "github-slugger";

// slugOf(repoPath) → the page's content id, each part of the path as the build makes it (lower case, as a heading id):
// guide/first-steps for docs/guide/first-steps.md, index for README.md
export function slugOf(repoPath) {
  const parts = repoPath.replace(/^docs\//, "").replace(/\.md$/i, "").split("/");
  if (parts.at(-1) === "SKILL" || parts.at(-1) === "README") parts.pop();
  return parts.length ? parts.map((part) => slug(part)).join("/") : "index";
}

// sitePath(repoPath) → the page's address under the base: / for the landing, else /<slug>/
export function sitePath(repoPath) {
  const id = slugOf(repoPath);
  return id === "index" ? "/" : `/${id}/`;
}
