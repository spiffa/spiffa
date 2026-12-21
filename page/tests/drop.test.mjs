// What the owner's dropped files become (src/drop.js, ui-spec.md section 32): the guessed kind and roles, the slug
// from a name, the files a new version keeps of the one before, and the projects a new asset can go into:
//   node --test page/tests/drop.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { folderOf, keptFiles, kindOf, projectsOf, rolesOf, slugFrom, validSlug } from "../src/drop.js";

const file = (name, type = "") => ({ name, type, size: 1 });

test("a slug is the name in lowercase, accents folded, other characters dashes, trimmed to the pattern", () => {
  assert.equal(slugFrom("Kesä Konsepti 2.PNG"), "kesa-konsepti-2");
  assert.equal(slugFrom("  Ööpinen -- Åland_v2.final.png"), "oopinen-aland_v2.final");
  assert.equal(slugFrom("__/hidden?.md"), "hidden");
  assert.equal(slugFrom("??.png"), "");
  assert.equal(slugFrom(`${"a".repeat(130)}.png`), "a".repeat(120));
  assert.equal(validSlug("kesa-konsepti-2"), true);
  assert.equal(validSlug("char/head"), true);
  assert.equal(validSlug(""), false);
  assert.equal(validSlug("-x"), false);
  assert.equal(validSlug("a//b"), false);
  assert.equal(validSlug("Kesä"), false);
});

test("the kind is guessed from the first file, and anything else asks", () => {
  assert.equal(kindOf([file("notes.md", "text/markdown")]), "text");
  // a browser that knows no type for .md or .txt
  assert.equal(kindOf([file("notes.md")]), "text");
  assert.equal(kindOf([file("notes.txt", "text/plain")]), "text");
  assert.equal(kindOf([file("a.png", "image/png"), file("b.png", "image/png")]), "image");
  assert.equal(kindOf([file("car.glb"), file("car.png", "image/png")]), "model");
  assert.equal(kindOf([file("car.glb", "model/gltf-binary")]), "model");
  assert.equal(kindOf([file("engine.ogg", "audio/ogg")]), "audio");
  assert.equal(kindOf([file("lap.mp4", "video/mp4")]), "video");
  assert.equal(kindOf([file("data.bin", "application/octet-stream")]), null);
  assert.equal(kindOf([file("page.html", "text/html")]), null);
  assert.equal(kindOf([]), null);
});

test("the first file of the kind takes the kind's role, the others reference", () => {
  const two = [file("a.png", "image/png"), file("b.png", "image/png")];
  assert.deepEqual(rolesOf(two, kindOf(two)), ["image", "reference"]);
  // the kind's first file need not be the first file
  assert.deepEqual(rolesOf([file("concept.png", "image/png"), file("car.glb")], "model"), ["reference", "model"]);
  // no kind, or none of its files: every file a reference
  assert.deepEqual(rolesOf([file("data.bin")], null), ["reference"]);
  assert.deepEqual(rolesOf([file("a.png", "image/png")], "text"), ["reference"]);
});

test("a new version keeps the files of the one before whose role and name no dropped file takes", () => {
  const prev = [
    { role: "image", name: "front.png", hash: "a".repeat(64), meta: { pixels: [2, 2] } },
    { role: "reference", name: "front.png", hash: "b".repeat(64) },
    { role: "reference", name: "mood.png", hash: "c".repeat(64) },
    { role: "reference", name: "gone.png", hash: "d".repeat(64), missing: "not found" },
    { role: "reference", name: "purged.png", hash: "e".repeat(64), purged: "2026-12-01T00:00:00.000Z" },
  ];
  assert.deepEqual(keptFiles(prev, [{ role: "image", name: "front.png" }]), [
    { hash: "b".repeat(64), role: "reference", name: "front.png" },
    { hash: "c".repeat(64), role: "reference", name: "mood.png" },
  ]);
});

test("a dropped file in the kind's role replaces the one before in it, whatever its name", () => {
  const prev = [
    { role: "image", name: "render_v1.png", hash: "a".repeat(64) },
    { role: "reference", name: "mood.png", hash: "c".repeat(64) },
  ];
  // the new picture under a new name: v2 holds one image, the new one, and keeps the reference
  assert.deepEqual(keptFiles(prev, [{ role: "image", name: "render_v2.png" }], "image"), [{ hash: "c".repeat(64), role: "reference", name: "mood.png" }]);
  // another file kind's role, or the asset's own kind role (a scene's), holds one file too
  assert.deepEqual(keptFiles([{ role: "text", name: "a.md", hash: "f".repeat(64) }], [{ role: "text", name: "b.md" }], "image"), []);
  assert.deepEqual(keptFiles([{ role: "scene", name: "a.json", hash: "f".repeat(64) }], [{ role: "scene", name: "b.json" }], "scene"), []);
  // a reference under a new name joins the ones before
  assert.deepEqual(keptFiles(prev, [{ role: "reference", name: "other.png" }], "image"), [
    { hash: "a".repeat(64), role: "image", name: "render_v1.png" },
    { hash: "c".repeat(64), role: "reference", name: "mood.png" },
  ]);
});

test("a new asset's projects are the listed assets' folders, the newest asset's first", () => {
  const assets = [
    { slug: "old", project: "/w/game/.git", handle: "game", repo: "", updated: "2026-12-01T10:00:00.000Z" },
    { slug: "review", project: "/w/tools/.git", handle: "tools", repo: "/w/tools", updated: "2026-12-03T10:00:00.000Z" },
    { slug: "new", project: "/w/game/.git", handle: "game", repo: "", updated: "2026-12-04T10:00:00.000Z" },
    { slug: "loose", project: "/w/sketches", handle: "sketches", repo: "", updated: "2026-12-02T10:00:00.000Z" },
    { slug: "none", project: "", repo: "", updated: "2026-12-05T10:00:00.000Z" },
  ];
  assert.equal(folderOf(assets[0]), "/w/game");
  assert.deepEqual(projectsOf(assets), [
    { folder: "/w/game", label: "game", handle: "game" },
    { folder: "/w/tools", label: "tools", handle: "tools" },
    { folder: "/w/sketches", label: "sketches", handle: "sketches" },
  ]);
  assert.deepEqual(projectsOf([]), []);
});
