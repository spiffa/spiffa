// Writes tests/fixtures/ktx2-box.glb, the meshopt + KTX2 model the model and profile smokes draw: a 1 m box (node and
// mesh `box`) with a 256² checker base colour encoded as BasisU ETC1S KTX2 (KHR_texture_basisu), its geometry
// quantized and EXT_meshopt_compression'd. Run by hand when the fixture must change; it needs the `ktx` tool
// (KTX-Software 4.x) on PATH and derive's node_modules:
//
//   node page/tests/fixtures/ktx2-box.mjs derive/ page/tests/fixtures/ktx2-box.glb "$(mktemp -d)"     (in the checkout)
import { createRequire } from 'node:module';
import { readFileSync, writeFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { resolve } from 'node:path';
const [derive, out, dir] = process.argv.slice(2);
const require = createRequire(resolve(derive, 'package.json'));
const sharp = require('sharp');
const { Document, NodeIO } = require('@gltf-transform/core');
const { KHRTextureBasisu, EXTMeshoptCompression, KHRMeshQuantization } = require('@gltf-transform/extensions');
const { meshopt } = require('@gltf-transform/functions');
const { MeshoptEncoder, MeshoptDecoder } = require('meshoptimizer');
const W = 256, px = Buffer.alloc(W * W * 3);
for (let y = 0; y < W; y++) for (let x = 0; x < W; x++) {
  const c = ((x >> 5) + (y >> 5)) % 2 ? [200, 80, 40] : [60, 120, 180];
  px.set(c, (y * W + x) * 3);
}
await sharp(px, { raw: { width: W, height: W, channels: 3 } }).png().toFile(dir + '/c.png');
execFileSync('ktx', ['create', '--format', 'R8G8B8_SRGB', '--encode', 'basis-lz', '--generate-mipmap', dir + '/c.png', dir + '/c.ktx2']);
const doc = new Document();
const buffer = doc.createBuffer();
const scene = doc.createScene(); doc.getRoot().setDefaultScene(scene);
doc.createExtension(KHRTextureBasisu).setRequired(true);
const FACES = [[[1,0,0],[0,0,-1],[0,1,0]],[[-1,0,0],[0,0,1],[0,1,0]],[[0,1,0],[1,0,0],[0,0,-1]],[[0,-1,0],[1,0,0],[0,0,1]],[[0,0,1],[1,0,0],[0,1,0]],[[0,0,-1],[-1,0,0],[0,1,0]]];
const pos = [], nor = [], uv = [], idx = [];
FACES.forEach(([n, u, v], f) => {
  for (const [su, sv] of [[-1,-1],[1,-1],[1,1],[-1,1]]) {
    for (let a = 0; a < 3; a++) pos.push(0.5 * (n[a] + su * u[a] + sv * v[a]));
    nor.push(...n); uv.push((su + 1) / 2, (1 - sv) / 2);
  }
  const b = f * 4; idx.push(b, b + 1, b + 2, b, b + 2, b + 3);
});
const acc = (t, a) => doc.createAccessor().setType(t).setArray(a).setBuffer(buffer);
const tex = doc.createTexture('checker').setImage(new Uint8Array(readFileSync(dir + '/c.ktx2'))).setMimeType('image/ktx2');
const mat = doc.createMaterial('checker').setBaseColorTexture(tex);
const prim = doc.createPrimitive().setAttribute('POSITION', acc('VEC3', new Float32Array(pos))).setAttribute('NORMAL', acc('VEC3', new Float32Array(nor)))
  .setAttribute('TEXCOORD_0', acc('VEC2', new Float32Array(uv))).setIndices(acc('SCALAR', new Uint16Array(idx))).setMaterial(mat);
scene.addChild(doc.createNode('box').setMesh(doc.createMesh('box').addPrimitive(prim)));
await MeshoptEncoder.ready;
await doc.transform(meshopt({ encoder: MeshoptEncoder, level: 'medium' }));
const io = new NodeIO().registerExtensions([KHRTextureBasisu, EXTMeshoptCompression, KHRMeshQuantization]).registerDependencies({ 'meshopt.encoder': MeshoptEncoder, 'meshopt.decoder': MeshoptDecoder });
writeFileSync(out, await io.writeBinary(doc));
