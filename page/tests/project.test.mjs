// The current project of the page's address, the one remembered on this device, the API's project parameter and an
// asset's address in its project (ui-spec.md section 39), with location, localStorage and fetch faked:
//   node --test page/tests/project.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

// the addresses the page asked for
const asked = [];
globalThis.fetch = async (url) => {
  asked.push(url);
  return new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } });
};
globalThis.addEventListener = () => {};
globalThis.document = { visibilityState: "visible", addEventListener() {} };
const stored = new Map();
globalThis.localStorage = { getItem: (key) => stored.get(key) ?? null, setItem: (key, value) => stored.set(key, String(value)) };
const at = (pathname, search = "") => (globalThis.location = { pathname, search, hash: "" });
at("/");
const { absoluteName, addressHandle, assetName, currentHandle, homeUrl, lastHandle, otherAsset, rememberHandle } = await import("../src/project.js");
const { linkedOf, linkHandles } = await import("../src/links.js");
const { api, assetUrl } = await import("../src/api.js");
const { ofThisProject } = await import("../src/live.js");

test("the current handle is the address's /p/<handle>/, else none", () => {
  at("/p/runner/a/x/v/2");
  assert.equal(currentHandle(), "runner");
  at("/p/runner/");
  assert.equal(currentHandle(), "runner");
  at("/projects");
  assert.equal(currentHandle(), null);
  at("/a/x");
  assert.equal(currentHandle(), null);
});

test("a handle remembered is the last one, kept under spiffa:project", () => {
  assert.equal(lastHandle(), null);
  rememberHandle("runner");
  assert.equal(lastHandle(), "runner");
  assert.equal(stored.get("spiffa:project"), "runner");
});

test("api() adds the current project to an /api/ address that names none, and leaves blobs and a named project", async () => {
  at("/p/runner/a/x");
  asked.length = 0;
  await api("GET", "/api/assets/x/-/versions/1");
  await api("GET", "/api/assets?waiting=1");
  await api("GET", "/api/blobs/abc123?name=a.png");
  await api("GET", "/api/assets?project=%2Fsrv%2Fgame");
  assert.deepEqual(asked, [
    "/api/assets/x/-/versions/1?project=runner",
    "/api/assets?waiting=1&project=runner",
    "/api/blobs/abc123?name=a.png",
    "/api/assets?project=%2Fsrv%2Fgame",
  ]);
  at("/projects");
  asked.length = 0;
  await api("GET", "/api/assets/x/-/versions/1");
  assert.deepEqual(asked, ["/api/assets/x/-/versions/1"]);
});

test("an asset's address is in the current project, else the address of an asset in none", () => {
  at("/p/runner/");
  assert.equal(assetUrl("char-06"), "/p/runner/a/char-06");
  assert.equal(assetUrl("char-06/head", 2), "/p/runner/a/char-06/head/v/2");
  at("/a/x");
  assert.equal(assetUrl("char-06", 3), "/p/-/a/char-06/v/3");
  at("/assets");
  assert.equal(assetUrl("char-06"), "/p/-/a/char-06");
});

test("at /p/-/…, the assets in no project, the API gets project=-, addresses stay there, and no project is current", async () => {
  at("/p/-/a/x/v/2", "?from=v1");
  asked.length = 0;
  await api("GET", "/api/assets/x");
  await api("GET", "/api/blobs/abc123");
  assert.deepEqual(asked, ["/api/assets/x?project=-", "/api/blobs/abc123"]);
  assert.equal(assetUrl("x", 3), "/p/-/a/x/v/3");
  assert.equal(currentHandle(), null);
  assert.equal(addressHandle(), "-");
  assert.equal(homeUrl(), "/assets");
  at("/a/x", "?project=-");
  assert.equal(assetUrl("x"), "/p/-/a/x");
});

test("another asset, as a link names it, is addressed and asked for in its own project, whatever page links it", async () => {
  for (const page of ["/p/-/a/ref-photo", "/p/runner/a/hull", "/a/ref-photo"]) {
    at(page);
    const hull = otherAsset("harbor", "hull");
    assert.equal(hull.url(), "/p/harbor/a/hull");
    assert.equal(hull.url(2), "/p/harbor/a/hull/v/2");
    asked.length = 0;
    await api("GET", hull.api("/-/versions/2"));
    await api("GET", otherAsset("", "ref-photo").api(""));
    assert.deepEqual(asked, ["/api/assets/hull/-/versions/2?project=harbor", "/api/assets/ref-photo?project=-"]);
    assert.equal(otherAsset("", "ref-photo").url(), "/p/-/a/ref-photo");
  }
});

test("another asset is named by its project and slug: two links to char-06 in two projects stay two, each read in its own", async () => {
  at("/p/-/a/ref-photo");
  const links = [
    { id: 1, from: "char-06", fromHandle: "garden", to: "ref-photo", toHandle: "", type: "reference" },
    { id: 2, from: "char-06", fromHandle: "harbor", to: "ref-photo", toHandle: "", type: "reference" },
  ];
  linkHandles("ref-photo", links);
  const rows = linkedOf("ref-photo", links);
  assert.deepEqual(rows.map((r) => [r.name, r.project, r.url]), [
    ["garden:char-06", "garden", "/p/garden/a/char-06"],
    ["harbor:char-06", "harbor", "/p/harbor/a/char-06"],
  ]);
  assert.equal(assetName("garden:char-06"), "char-06 (garden)");
  assert.equal(assetName("-:boat"), "boat (no project)");
  assert.equal(assetName("boat"), "boat");
  asked.length = 0;
  await api("GET", "/api/assets/garden:char-06/-/versions/2");
  await api("POST", "/api/assets/harbor:char-06/-/threads", {});
  // an old ?vs=char-06@2 names no project: two links have that slug, so it is asked in the page's project
  await api("GET", "/api/assets/char-06/-/versions/2");
  assert.deepEqual(asked, [
    "/api/assets/garden:char-06/-/versions/2?project=-",
    "/api/assets/harbor:char-06/-/threads?project=-",
    "/api/assets/char-06/-/versions/2?project=-",
  ]);
  linkHandles(null, []);
});

test("a link to an asset with the page's own slug in another project is that asset, not the page's", async () => {
  at("/p/-/a/boat/v/2");
  const links = [{ id: 1, from: "boat", fromHandle: "", to: "boat", toHandle: "harbor", type: "replaces" }];
  linkHandles("boat", links);
  assert.deepEqual(
    linkedOf("boat", links).map((r) => [r.name, r.words, r.url]),
    [["harbor:boat", "Replaces", "/p/harbor/a/boat"]],
  );
  at("/p/harbor/a/boat");
  linkHandles("boat", links);
  assert.deepEqual(
    linkedOf("boat", links).map((r) => [r.name, r.words, r.url]),
    [["-:boat", "Replaced by", "/p/-/a/boat"]],
  );
  linkHandles(null, []);
});

test("an unlinked other asset, as a lineup's member, is asked in the page's project; an old link's slug in its own", async () => {
  at("/p/-/a/line/v/1");
  linkHandles("line", [{ id: 1, from: "line", fromHandle: "", to: "lamp", toHandle: "garden", type: "uses" }]);
  asked.length = 0;
  await api("GET", "/api/assets/member/-/versions/1");
  await api("GET", "/api/assets/lamp");
  await api("GET", "/api/assets/line/-/versions/1");
  assert.deepEqual(asked, ["/api/assets/member/-/versions/1?project=-", "/api/assets/lamp?project=garden", "/api/assets/line/-/versions/1?project=-"]);
  linkHandles(null, []);
});

test("a note's page is named by its project and slug, whatever page made it; an old slug alone is the page's", () => {
  at("/p/harbor/a/line");
  assert.equal(absoluteName("line"), "harbor:line");
  assert.equal(absoluteName("garden:line"), "garden:line");
  at("/p/garden/a/x");
  assert.equal(absoluteName("harbor:line"), absoluteName("harbor:line"));
  assert.notEqual(absoluteName("line"), "harbor:line");
  at("/p/-/a/x");
  assert.equal(absoluteName("line"), "-:line");
});

test("the /assets list, of the assets in no project, asks for each of them in no project", async () => {
  at("/assets");
  asked.length = 0;
  await api("POST", "/api/assets/x/-/unarchive", {});
  await api("GET", "/api/assets?noProject=1");
  // a new asset made there names the project chosen for it (Drop.jsx), which stays
  await api("POST", "/api/assets/new-one/-/versions?project=%2Fw%2Fgame", {});
  assert.deepEqual(asked, ["/api/assets/x/-/unarchive?project=-", "/api/assets?noProject=1", "/api/assets/new-one/-/versions?project=%2Fw%2Fgame"]);
});

test("a page in a project drops the events of another project's assets; outside one it hears them all", () => {
  const events = [
    { type: "version.created", handle: "runner" },
    { type: "version.created", handle: "studio" },
    { type: "request.filed", handle: "" },
    { type: "resync" },
  ];
  assert.deepEqual(events.map((e) => ofThisProject(e, "runner")), [true, false, true, true]);
  assert.deepEqual(events.map((e) => ofThisProject(e, null)), [true, true, true, true]);
});
