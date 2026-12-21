// A version's file as the Files panel's row says it (ui-spec.md section 14):
//   node --test page/tests/file-line.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

// api.js listens for the page leaving, to send its drafts
globalThis.addEventListener = () => {};
globalThis.document = { visibilityState: "visible", addEventListener() {} };
const { fileLine } = await import("../src/api.js");

test("a stored file shows its size; a text in git's file, whose bytes Spiffa does not store, and a missing one do not", () => {
  assert.equal(fileLine({ name: "hero.glb", hash: "ab".repeat(32), size: 12400 }), "hero.glb · 12 KB");
  assert.equal(fileLine({ name: "old.png", hash: "", purged: "2026-12-01T00:00:00.000Z", size: 820 }), "old.png · 820 B");
  assert.equal(fileLine({ name: "plan.md", hash: "", size: 0 }), "plan.md");
  assert.equal(fileLine({ name: "gone.png", hash: "", size: 0, missing: "not found when it was imported" }), "gone.png");
});
