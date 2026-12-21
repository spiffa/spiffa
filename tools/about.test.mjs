// Every file that names who made Spiffa or where it lives says what tools/about.mjs says: the Go module, NOTICE, the
// three package.json files, the page's links to the documentation, the desktop app's Cargo manifests and Tauri bundle,
// the README, SECURITY and CONTRIBUTING.
//   node --test tools/about.test.mjs
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { AUTHOR, COPYRIGHT, EMAIL, HOMEPAGE, MODULE, REPOSITORY } from "./about.mjs";

// a file of the checkout, by its path from the repository root
const read = (path) => readFileSync(new URL(`../${path}`, import.meta.url), "utf8");

// the lines of a TOML file's [package] table
function packageTable(toml) {
  const lines = toml.split("\n");
  const start = lines.indexOf("[package]");
  assert.notEqual(start, -1, "a [package] table");
  const rest = lines.slice(start + 1);
  const end = rest.findIndex((line) => line.startsWith("["));
  return end === -1 ? rest : rest.slice(0, end);
}

test("go.mod names the module by its repository", () => {
  assert.ok(read("go.mod").startsWith(`module ${MODULE}\n`), "go.mod's first line");
});

test("NOTICE's copyright line names the author", () => {
  assert.equal(read("NOTICE").split("\n")[1], COPYRIGHT);
});

test("each package.json names the author, the repository and the homepage", () => {
  for (const path of ["app/package.json", "page/package.json", "derive/package.json"]) {
    const pkg = JSON.parse(read(path));
    assert.equal(pkg.author, `${AUTHOR} <${EMAIL}>`, path);
    assert.deepEqual(pkg.repository, { type: "git", url: `git+${REPOSITORY}.git` }, path);
    assert.equal(pkg.homepage, HOMEPAGE, path);
  }
});

test("the page names no file of the repository's docs to a reader, who may have no repository", () => {
  const src = fileURLToPath(new URL("../page/src/", import.meta.url));
  const named = readdirSync(src, { recursive: true }).filter((f) => /\.jsx?$/.test(f) && shownDocs(readFileSync(join(src, f), "utf8")));
  assert.deepEqual(named, []);
});

// whether a source of the page names a docs/ file outside its comments and imports
function shownDocs(source) {
  return source.split("\n").some((line) => !line.startsWith("import ") && /\bdocs\/[\w/-]+\.md\b/.test(line.replace(/(^|\s)(\/\/|\/?\*).*$/, "")));
}

test("each Cargo.toml's [package] names the author, the repository and the homepage", () => {
  for (const path of ["app/src-tauri/Cargo.toml", "app/core/Cargo.toml"]) {
    const table = packageTable(read(path));
    for (const line of [`authors = ["${AUTHOR} <${EMAIL}>"]`, `repository = "${REPOSITORY}"`, `homepage = "${HOMEPAGE}"`]) {
      assert.ok(table.includes(line), `${path}: ${line}`);
    }
  }
});

test("the desktop app's bundle names its publisher, copyright, homepage and licence", () => {
  const { bundle } = JSON.parse(read("app/src-tauri/tauri.conf.json"));
  assert.equal(bundle.publisher, AUTHOR);
  assert.equal(bundle.copyright, COPYRIGHT);
  assert.equal(bundle.homepage, HOMEPAGE);
  assert.equal(bundle.license, "Apache-2.0");
});

test("the README clones the repository and names the author and contact", () => {
  const readme = read("README.md");
  assert.ok(readme.includes(`git clone ${REPOSITORY}.git`), "the clone line");
  assert.ok(readme.includes("## Author and license"), "the Author and license section");
  assert.ok(readme.includes(`${AUTHOR} (${EMAIL})`), "the author and contact");
});

test("SECURITY and CONTRIBUTING give the contact", () => {
  for (const path of ["SECURITY.md", "CONTRIBUTING.md"]) assert.ok(read(path).includes(EMAIL), path);
});
