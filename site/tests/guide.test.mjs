// The guide (docs/guide/ and the Guide part of the menu) against the repo: the README leads to each of its pages, what
// moved there is gone from the README, and the pages other docs are for are in the menu.
//   node --test site/tests/guide.test.mjs
import assert from "node:assert/strict";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { loadNav } from "../lib/nav.mjs";
import { readmeSections } from "../lib/readme.mjs";

const ROOT = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const read = (path) => readFileSync(join(ROOT, path), "utf8");

test("README links every guide page", () => {
  for (const f of readdirSync(join(ROOT, "docs/guide"))) assert.ok(read("README.md").includes(`docs/guide/${f}`), f);
});
test("the README's quick start leads to the first steps", () => {
  const section = readmeSections(read("README.md")).get("Quick start");
  assert.ok(section, "the README has no Quick start");
  assert.match(section, /docs\/guide\/first-steps\.md/);
});
test("the words have one home", () => {
  assert.match(read("docs/guide/what-is-spiffa.md"), /^## The words$/m);
  assert.match(read("docs/development.md"), /guide\/what-is-spiffa\.md#the-words/);
  assert.match(read("README.md"), /docs\/guide\/what-is-spiffa\.md/);
  assert.doesNotMatch(read("README.md"), /\*local\* access/);
});
test("the agent and remote pages are in the Guide once they exist", () => {
  const guide = loadNav(ROOT).sections.find((s) => s.label === "Guide").items;
  for (const f of ["docs/agents.md", "docs/remote-access.md"]) if (existsSync(join(ROOT, f))) assert.ok(guide.includes(f), f);
  const order = ["docs/guide/what-is-spiffa.md", "docs/download.md", "docs/install.md", "docs/guide/first-steps.md", "docs/agents.md", "docs/remote-access.md", "@demos"];
  assert.deepEqual(guide, order.filter((item) => guide.includes(item)));
});
test("the guide's clips are markers, which GitHub hides", () => {
  const steps = read("docs/guide/first-steps.md");
  for (const name of ["hero", "code"]) assert.ok(steps.includes(`<!-- clip: ${name} -->`), name);
});
test("development.md names every website make target", () => {
  const block = read("Makefile").split("# ---- the website")[1];
  const targets = [...block.matchAll(/^([a-z][a-z-]*):/gm)].map((m) => m[1]).filter((t) => t !== "version");
  const section = read("docs/development.md").split(/^## The website$/m)[1] ?? "";
  for (const t of targets) assert.ok(section.includes(`make ${t}`), t);
});
