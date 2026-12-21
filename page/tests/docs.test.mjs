// The page's own documentation (/docs/remote-access): its sections' anchors, and that every one a failure of remote access
// names (internal/tunnel/failure.go) is there:
//   node --test page/tests/docs.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { REMOTE_ACCESS_DOC } from "../src/about.js";
import { slugOf } from "../src/docs.js";

const read = (path) => readFileSync(new URL(`../../${path}`, import.meta.url), "utf8");

test("a heading's anchor is GitHub's", () => {
  assert.equal(slugOf("WSL 2"), "wsl-2");
  assert.equal(slugOf(" What's `spiffa.env` for? "), "whats-spiffaenv-for");
  assert.equal(slugOf("Turning it on, and off"), "turning-it-on-and-off");
});

test("each section that a failure of remote access, or the documentation, names is there", () => {
  const source = read(`${REMOTE_ACCESS_DOC.slice(1)}.md`);
  const sections = [...source.matchAll(/^#{2,3} (.*)$/gm)].map(([, heading]) => slugOf(heading));
  assert.equal(new Set(sections).size, sections.length, "two sections have the same anchor");
  const named = [...read("internal/tunnel/failure.go").matchAll(/^\tHelp\w+\s+= "([^"]+)"$/gm)].map(([, section]) => section);
  assert.equal(named.length, 3);
  for (const section of named) assert.ok(sections.includes(section), `no section ${section} in ${sections}`);
  // the CLI's words name it
  assert.ok(sections.includes("wsl-2"));
  const linked = [...source.matchAll(/\]\(#([^)]+)\)/g)].map(([, section]) => section);
  assert.ok(linked.length > 0);
  for (const section of linked) assert.ok(sections.includes(section), `a link to no section: ${section}`);
});

test("the documentation links to nothing that only a checkout has", () => {
  const source = read(`${REMOTE_ACCESS_DOC.slice(1)}.md`);
  const links = [...source.matchAll(/\]\(([^)]+)\)/g)].map(([, href]) => href);
  assert.deepEqual(links.filter((href) => !href.startsWith("#") && !href.startsWith("https://")), []);
});
