// node --input-type=module -e "$(cat glbfacts.mjs)" <in.glb>, run in derive/
// so that the imports are the pinned tools': prints what the view-copy tests
// compare a copy with its original by: the extensions the GLB requires, each
// mesh's name, triangles and the SHA-256 of each primitive's POSITION bytes,
// and each texture's type and size.
import { createHash } from 'node:crypto';
import { ImageUtils, NodeIO } from '@gltf-transform/core';
import { ALL_EXTENSIONS } from '@gltf-transform/extensions';
import { MeshoptDecoder } from 'meshoptimizer';

await MeshoptDecoder.ready;
const io = new NodeIO().registerExtensions(ALL_EXTENSIONS).registerDependencies({ 'meshopt.decoder': MeshoptDecoder });
const doc = await io.read(process.argv[1]);
const root = doc.getRoot();
const bytes = (array) => Buffer.from(array.buffer, array.byteOffset, array.byteLength);
console.log(JSON.stringify({
  required: root.listExtensionsRequired().map((e) => e.extensionName).sort(),
  meshes: root.listMeshes().map((mesh) => ({
    name: mesh.getName(),
    triangles: mesh.listPrimitives().reduce((n, p) => n + (p.getIndices() ?? p.getAttribute('POSITION')).getCount() / 3, 0),
    positions: mesh.listPrimitives().map((p) => createHash('sha256').update(bytes(p.getAttribute('POSITION').getArray())).digest('hex')),
  })),
  textures: root.listTextures().map((texture) => {
    const [width, height] = ImageUtils.getSize(texture.getImage(), texture.getMimeType());
    return { mime: texture.getMimeType(), width, height };
  }),
}));
