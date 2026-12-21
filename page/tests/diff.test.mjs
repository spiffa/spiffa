// Where a line thread stands against the drawn diff (ui-spec.md, Files), with the page's own diff parser:
//   node --test page/tests/diff.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { isOnLine, parseDiff } from "../src/diff.js";

const long = "x".repeat(600);
const diff = `diff --git a/a.txt b/a.txt
index 5626abf..814f4a4 100644
--- a/a.txt
+++ b/a.txt
@@ -1 +1,3 @@
 one
+two
+${long}
`;
const [file] = parseDiff(diff);

test("a thread with its line's code is on that line while the code is the same", () => {
  assert.equal(isOnLine(file, { side: "new", line: 2, code: "two" }), true);
  assert.equal(isOnLine(file, { side: "new", line: 2, code: "TWO" }), false);
});

test("a thread with no code, as an agent writes one, is on its line by the line number alone", () => {
  assert.equal(isOnLine(file, { side: "new", line: 2, code: null }), true);
  assert.equal(isOnLine(file, { side: "new", line: 2, code: undefined }), true);
  assert.equal(isOnLine(file, { side: "new", line: 9, code: null }), false);
  assert.equal(isOnLine(file, { side: "old", line: 2, code: null }), false);
});

test("a line's code over 500 characters is compared as far as the page keeps it", () => {
  assert.equal(isOnLine(file, { side: "new", line: 3, code: long }), true);
  assert.equal(isOnLine(file, { side: "new", line: 3, code: long.slice(0, 500) }), true);
});

test("a file the server sent without its patch is too big, in its place, with the server's line counts", () => {
  const text = `diff --git a/a.txt b/a.txt
index 5626abf..814f4a4 100644
--- a/a.txt
+++ b/a.txt
@@ -1 +1,2 @@
 one
+two
diff --git a/voice-pack.json b/voice-pack.json
new file mode 100644
index 0000000..cf53bc0
--- /dev/null
+++ b/voice-pack.json
`;
  const [small, big] = parseDiff(text, [{ index: 1, added: 40000, deleted: 0 }]);
  assert.deepEqual([small.path, small.tooBig, small.added], ["a.txt", false, 1]);
  assert.deepEqual([big.path, big.status, big.tooBig, big.added, big.deleted, big.rows.length], ["voice-pack.json", "added", true, 40000, 0, 0]);
  assert.equal(parseDiff(text)[1].tooBig, false);
});
