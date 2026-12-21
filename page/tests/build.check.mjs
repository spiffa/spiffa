// The page build's 3D parts: three is only in the one chunk the model view loads when it is opened, named after its
// content so the server marks it immutable, and the KTX2 transcoder sits in the folder named after three's REVISION,
// as three's own files. The 2D, the text, the video and the sound views are chunks of their own too
// (views/index.js), and the media libraries the page imports (wavesurfer.js, mp4box) are each in one chunk, never in
// app.js. Every package the page depends on, as npm lists them, has a licence the page may bundle, in its package.json
// or, with none there, in an MIT licence file.
//   node page/tests/build.check.mjs        (in the checkout; it runs make page first)
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { REVISION } from "three";
import { SPIFFA, notOk, ok, run } from "./harness.mjs";

const PAGE = join(SPIFFA, "page");
const DIST = join(PAGE, "public", "dist");
const THREE_BASIS = join(PAGE, "node_modules", "three", "examples", "jsm", "libs", "basis");
const has3D = (name) => readFileSync(join(DIST, name), "utf8").includes("WebGPURenderer");

// the media libraries, each by a string of its own that minifying keeps
const MEDIA_LIBRARIES = { "wavesurfer.js": "wavesurfer was destroyed", mp4box: "MultiBufferStream" };
// whether the page's own code imports a package
const SRC = join(PAGE, "src");
const sources = () => readdirSync(SRC, { recursive: true }).filter((name) => /\.jsx?$/.test(name));
const imported = (pkg) => sources().some((name) => readFileSync(join(SRC, name), "utf8").includes(`from "${pkg}"`));

// The licences the page may bundle; OFL-1.1 only for its fonts
const LICENCES = ["MIT", "BSD-2-Clause", "BSD-3-Clause", "ISC", "Apache-2.0", "0BSD", "BlueOak-1.0.0"];
const FONTS = /^@fontsource-variable\//;
// the licence of a package whose package.json names none, from the licence file in its folder `dir`: "MIT" for one
// that opens with the MIT License's title (combine-errors' License.md), else undefined
function licenceFile(dir) {
  const file = dir && readdirSync(dir).find((name) => /^licen[cs]e(\.md|\.txt)?$/i.test(name));
  if (!file) return undefined;
  const [title] = readFileSync(join(dir, file), "utf8").trim().split("\n");
  return /^(The )?MIT License\s*$/i.test(title) ? "MIT" : undefined;
}
// what is wrong with the licences of `packages` ([{name, license, dir}], license a string or {type}, dir its folder):
// ["name: licence"]
function licenceProblems(packages) {
  return packages
    .map(({ name, license, dir }) => [name, typeof license === "object" && license ? license.type : (license ?? licenceFile(dir))])
    .filter(([name, licence]) => !LICENCES.includes(licence) && !(licence === "OFL-1.1" && FONTS.test(name)))
    .map(([name, licence]) => `${name}: ${licence ?? "no licence"}`);
}
// the page's production packages as npm lists them, every level down
function productionPackages() {
  const [, ...paths] = run("npm", ["ls", "--omit=dev", "--all", "--parseable"], { cwd: PAGE }).trim().split("\n");
  return paths.map((path) => ({ ...JSON.parse(readFileSync(join(path, "package.json"), "utf8")), dir: path }));
}

try {
  run("make", ["page"], { cwd: SPIFFA });

  if (has3D("app.js")) throw new Error("app.js has WebGPURenderer");
  ok("app.js has no WebGPURenderer");

  const chunks = readdirSync(DIST).filter((name) => name.endsWith(".js") && name !== "app.js");
  const threes = chunks.filter(has3D);
  if (threes.length !== 1) throw new Error(`${threes.length} chunks have WebGPURenderer: ${threes.join(", ")}`);
  if (!/-[A-Za-z0-9]{8}\.js$/.test(threes[0])) throw new Error(`the 3D chunk ${threes[0]} is not named [name]-[hash]`);
  ok(`exactly one chunk has WebGPURenderer: ${threes[0]}, of ${chunks.length}`);

  for (const view of ["Image", "Text", "Video", "Audio"]) {
    const own = chunks.filter((name) => new RegExp(`^${view}-[A-Za-z0-9]{8}\\.js$`).test(name));
    if (own.length !== 1) throw new Error(`${own.length} ${view} chunks: ${chunks.join(", ")}`);
  }
  ok("the 2D, the text, the video and the sound views are chunks of their own, Image-, Text-, Video- and Audio-[hash].js");

  for (const [pkg, mark] of Object.entries(MEDIA_LIBRARIES)) {
    const has = (name) => readFileSync(join(DIST, name), "utf8").includes(mark);
    if (has("app.js")) throw new Error(`app.js has ${pkg}`);
    const own = chunks.filter(has);
    // a library the page does not import yet is in no chunk
    const want = imported(pkg) ? 1 : 0;
    if (own.length !== want) throw new Error(`${own.length} chunks have ${pkg}, want ${want}: ${own.join(", ")}`);
    ok(`${pkg} is not in app.js, and in ${want ? `exactly one chunk, ${own[0]}` : "no chunk: the page does not import it yet"}`);
  }

  const packages = productionPackages();
  const wrong = licenceProblems(packages);
  if (wrong.length) throw new Error(`packages the page may not bundle: ${wrong.join(", ")}`);
  const fonts = packages.filter((p) => p.license === "OFL-1.1").map((p) => p.name);
  if (fonts.join(" ") !== "@fontsource-variable/geist-mono @fontsource-variable/inter") throw new Error(`OFL-1.1 packages: ${fonts.join(", ")}`);
  for (const test of [[{ name: "some-codec", license: "LGPL-3.0" }], [{ name: "a-font", license: "OFL-1.1" }], [{ name: "unlicensed" }]]) {
    if (!licenceProblems(test).length) throw new Error(`the licence check passes ${JSON.stringify(test)}`);
  }
  ok(`the ${packages.length} production packages have licences the page may bundle (OFL-1.1 only for its two fonts); a list with an LGPL-3.0 package, a font licence on another package or no licence fails`);

  const folders = readdirSync(DIST).filter((name) => name.startsWith("basis-"));
  if (REVISION !== "187" || folders.length !== 1 || folders[0] !== `basis-r${REVISION}`) {
    throw new Error(`three r${REVISION}, transcoder folders ${JSON.stringify(folders)}: want basis-r187 alone`);
  }
  for (const file of ["basis_transcoder.js", "basis_transcoder.wasm"]) {
    if (!readFileSync(join(DIST, folders[0], file)).equals(readFileSync(join(THREE_BASIS, file)))) throw new Error(`${folders[0]}/${file} is not three's`);
  }
  ok(`basis_transcoder.js and .wasm are three's, in dist/basis-r187/, the folder named after three's REVISION ${REVISION}`);
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
}
