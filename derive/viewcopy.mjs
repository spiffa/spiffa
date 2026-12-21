// node viewcopy.mjs <in.glb> <out.glb>
//
// A model's light copy (model-viewcopy): every triangle, its positions byte
// for byte, its textures at most 2048 px, compressed as game runtimes
// commonly compress.
//
// Each PNG, JPEG, WebP or AVIF texture goes to 2048 px at most, quality 88:
// WebP when its picture has an alpha channel or a material that is not
// OPAQUE uses it, as JPEG would drop its alpha; else JPEG. KTX2 textures
// stay as they are. Then a common game runtime geometry recipe: NORMAL and TEXCOORD quantized to 16 bits
// (KHR_mesh_quantization), positions not, and EXT_meshopt_compression,
// whose codecs keep vertex and triangle order (the index codec may rotate a
// triangle's corners, so a hit's barycentric on the copy is in the copy's
// corner order). Positions are never quantized, so a point on the copy is
// the same point on the original. The copy is read back, and refused when
// its node names, mesh names, triangle counts or POSITION bytes differ from
// the original's.

import { createHash } from 'node:crypto';
import { writeFile } from 'node:fs/promises';
import { Accessor, Material, PropertyType, Root } from '@gltf-transform/core';
import { EXTMeshoptCompression, EXTTextureAVIF, EXTTextureWebP, KHRMeshQuantization } from '@gltf-transform/extensions';
import { compressTexture, prune, quantize } from '@gltf-transform/functions';
import sharp from 'sharp';
import { GLTF_PACKAGES, bytes, gltfIO, readGLB, run, triangles } from './tool.mjs';

const MAX_TEXTURE = 2048;
const RESIZABLE = new Set(['image/png', 'image/jpeg', 'image/webp', 'image/avif']);

await run('node viewcopy.mjs <in.glb> <out.glb>', 2, async ([input, output]) => {
  const io = await gltfIO();
  const doc = await readGLB(io, input);
  const original = facts(doc);
  await compressTextures(doc);
  await doc.transform(
    quantize({
      pattern: /^(NORMAL|TEXCOORD_\d+)$/,
      patternTargets: /(?!)/,
      quantizeNormal: 16,
      quantizeTexcoord: 16,
      normalizeWeights: false,
      cleanup: false,
    }),
    prune({ propertyTypes: [PropertyType.ACCESSOR], keepAttributes: true }),
  );
  // quantize() asks for KHR_mesh_quantization only when positions are
  // quantized (glTF-Transform 4.5.1 sizes every attribute by POSITION's);
  // 16-bit normals need it as well
  if (doc.getRoot().listMeshes().some((mesh) => mesh.listPrimitives().some(quantized))) {
    doc.createExtension(KHRMeshQuantization).setRequired(true);
  }
  doc.createExtension(EXTMeshoptCompression).setRequired(true).setEncoderOptions({ method: EXTMeshoptCompression.EncoderMethod.QUANTIZE });
  const glb = await io.writeBinary(doc);
  check(original, facts(await io.readBinary(glb)));
  await writeFile(output, glb);
  return [...GLTF_PACKAGES, 'sharp'];
});

// compressTextures resizes and converts the textures, one at a time, as a
// 4096² picture takes 64 MB decoded; the WebP and AVIF extensions are then
// required as the textures left need them.
async function compressTextures(doc) {
  const root = doc.getRoot();
  for (const texture of root.listTextures().filter((t) => RESIZABLE.has(t.getMimeType()))) {
    const { hasAlpha } = await sharp(texture.getImage()).metadata();
    const targetFormat = hasAlpha || usedNotOpaque(texture) ? 'webp' : 'jpeg';
    await compressTexture(texture, { encoder: sharp, targetFormat, resize: [MAX_TEXTURE, MAX_TEXTURE], quality: 88 });
  }
  for (const [ext, mime] of [[EXTTextureWebP, 'image/webp'], [EXTTextureAVIF, 'image/avif']]) {
    const extension = doc.createExtension(ext);
    if (root.listTextures().some((t) => t.getMimeType() === mime)) extension.setRequired(true);
    else extension.dispose();
  }
}

// usedNotOpaque tells whether a material whose alphaMode is not OPAQUE
// uses the texture, itself or through one of its extensions.
function usedNotOpaque(texture) {
  const seen = new Set();
  const used = (property) => property.listParents().some((parent) => {
    if (parent instanceof Material) return parent.getAlphaMode() !== 'OPAQUE';
    if (parent instanceof Root || seen.has(parent)) return false;
    seen.add(parent);
    return used(parent);
  });
  return used(texture);
}

// quantized tells whether a primitive has an attribute in a type that core
// glTF does not allow it, which KHR_mesh_quantization does.
function quantized(primitive) {
  const { UNSIGNED_BYTE, UNSIGNED_SHORT } = Accessor.ComponentType;
  return primitive.listSemantics().some((semantic) => {
    const a = primitive.getAttribute(semantic);
    if (a.getComponentSize() === 4) return false;
    if (semantic.startsWith('TEXCOORD_')) return !(a.getNormalized() && [UNSIGNED_BYTE, UNSIGNED_SHORT].includes(a.getComponentType()));
    return ['POSITION', 'NORMAL', 'TANGENT'].includes(semantic);
  });
}

// facts are what a copy must keep of its original.
function facts(doc) {
  const root = doc.getRoot();
  return {
    nodes: root.listNodes().map((node) => node.getName()),
    meshes: root.listMeshes().map((mesh) => ({
      name: mesh.getName(),
      triangles: mesh.listPrimitives().reduce((n, p) => n + triangles(p), 0),
      positions: mesh.listPrimitives().map((p) => {
        const position = p.getAttribute('POSITION');
        return createHash('sha256').update(position ? bytes(position.getArray()) : '').digest('hex');
      }),
    })),
  };
}

function check(original, copy) {
  const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
  if (!same(copy.nodes, original.nodes)) throw new Error('the light copy changed the node names');
  if (!same(copy.meshes.map((m) => m.name), original.meshes.map((m) => m.name))) throw new Error('the light copy changed the mesh names');
  for (const [i, mesh] of original.meshes.entries()) {
    if (copy.meshes[i].triangles !== mesh.triangles) throw new Error(`the light copy changed the triangles of mesh ${mesh.name}`);
    if (!same(copy.meshes[i].positions, mesh.positions)) throw new Error(`the light copy moved the vertices of mesh ${mesh.name}`);
  }
}
