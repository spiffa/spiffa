// node stats.mjs <in.glb> <out.json>
//
// A model's stats, which Spiffa shows with the change since the version
// before (model-stats):
//
//   {"spiffaStats": 1,
//    "file": {"bytes"},
//    "totals": {"vertices", "triangles", "primitives", "meshes", "materials",
//               "textures", "gpuBytes", "textureBytes"},
//    "meshes": [{"node", "mesh", "name", "primitives", "vertices",
//                "triangles", "materials", "gpuBytes", "accessors", "hash"}],
//    "textures": [{"name", "mime", "width", "height", "bytes", "gpuBytes"}],
//    "materialTextures": [[texture index]],
//    "accessorBytes": [bytes],
//    "clips": [{"name", "duration"}],
//    "joints", "morphs": [names], "bounds": {"min", "max"} or null,
//    "extensions": [names]}
//
// meshes lists each node of the default scene (else the first scene) that
// has a mesh, in node order, by its node path: the names from the scene's
// root node down, joined by "/", a name that a sibling shares, or none,
// written <name>#<node index>. The scene's root nodes are siblings of each
// other; a node in no scene or only in another scene has no path and is
// not listed. Vertices, triangles and primitives count each listed node's
// mesh, as drawn; meshes, materials and textures count the file's. gpuBytes is what the textures take on the GPU
// (inspect(), rounded up to whole bytes: its estimate of a KTX2 texture can be fractional) and the meshes' vertex and
// index data; textureBytes what the
// textures take in the file. A listed node's mesh is its mesh's index, its
// materials the indices of its mesh's primitives' materials, its gpuBytes
// its mesh's vertex and index data, and its accessors the indices of the
// accessors that hold them; accessorBytes are each accessor's bytes, by
// index; materialTextures are, for each material by index, the indices of
// the textures it uses, its extensions' included. Spiffa sums them over the
// nodes an LOD level shows, each mesh, accessor and texture once. joints counts the nodes skins move; morphs
// names the morph targets (a mesh's extras.targetNames, else <mesh>#<i>);
// bounds are the default scene's.
//
// A mesh's hash is the SHA-256 of its primitives' hashes in hex, joined by
// ","; a primitive's, the SHA-256 of its index bytes, then of each attribute
// in name order "<name>|<componentType>|<itemSize>|<normalized>|" and its
// bytes, then of each morph target's attributes the same way. A mesh edited
// in any way gets another hash; the others keep theirs.
//
// Notes keep these hashes: Spiffa fills a pin's meshHash from them, and
// Placement compares it with a later version's stats. Changing this rule
// outdates every meshHash stored, so every pin on a mesh that did not change
// would read Outdated.

import { createHash } from 'node:crypto';
import { stat, writeFile } from 'node:fs/promises';
import { ExtensionProperty, Texture } from '@gltf-transform/core';
import { inspect } from '@gltf-transform/functions';
import { GLTF_PACKAGES, bytes, gltfIO, readGLB, run, triangles } from './tool.mjs';

await run('node stats.mjs <in.glb> <out.json>', 2, async ([input, output]) => {
  const doc = await readGLB(await gltfIO(), input);
  const stats = { spiffaStats: 1, file: { bytes: (await stat(input)).size }, ...statsOf(doc) };
  await writeFile(output, JSON.stringify(stats));
  return GLTF_PACKAGES;
});

function statsOf(doc) {
  const root = doc.getRoot();
  const report = inspect(doc);
  const paths = nodePaths(root);
  const hashes = new Map(root.listMeshes().map((mesh) => [mesh, meshHash(mesh)]));
  const materials = root.listMaterials();
  const textureIndex = new Map(root.listTextures().map((texture, i) => [texture, i]));
  const meshIndex = new Map(root.listMeshes().map((mesh, i) => [mesh, i]));
  const accessorIndex = new Map(root.listAccessors().map((accessor, i) => [accessor, i]));
  const meshes = root.listNodes().filter((node) => node.getMesh() && paths.has(node)).map((node) => {
    const mesh = node.getMesh();
    const primitives = mesh.listPrimitives();
    return {
      node: paths.get(node),
      mesh: meshIndex.get(mesh),
      name: mesh.getName(),
      primitives: primitives.length,
      vertices: primitives.reduce((n, p) => n + (p.getAttribute('POSITION')?.getCount() ?? 0), 0),
      triangles: primitives.reduce((n, p) => n + triangles(p), 0),
      materials: [...new Set(primitives.filter((p) => p.getMaterial()).map((p) => materials.indexOf(p.getMaterial())))],
      gpuBytes: geometryBytes([mesh]),
      accessors: [...geometryAccessors([mesh])].map((a) => accessorIndex.get(a)),
      hash: hashes.get(mesh),
    };
  });
  const textures = root.listTextures().map((texture, i) => {
    const t = report.textures.properties[i];
    const [width, height] = t.resolution ? t.resolution.split('x').map(Number) : [0, 0];
    return { name: texture.getName() || texture.getURI() || `#${i}`, mime: t.mimeType, width, height, bytes: t.size, gpuBytes: Math.ceil(t.gpuSize ?? 0) };
  });
  const sum = (list, key) => list.reduce((n, item) => n + item[key], 0);
  return {
    totals: {
      vertices: sum(meshes, 'vertices'),
      triangles: sum(meshes, 'triangles'),
      primitives: sum(meshes, 'primitives'),
      meshes: root.listMeshes().length,
      materials: root.listMaterials().length,
      textures: textures.length,
      gpuBytes: sum(textures, 'gpuBytes') + geometryBytes(root.listMeshes()),
      textureBytes: sum(textures, 'bytes'),
    },
    meshes,
    textures,
    materialTextures: materials.map((material) => [...texturesOf(doc.getGraph(), material, textureIndex)].sort((a, b) => a - b)),
    accessorBytes: root.listAccessors().map((a) => a.getByteLength()),
    clips: report.animations.properties.map((a) => ({ name: a.name, duration: a.duration })),
    joints: new Set(root.listSkins().flatMap((skin) => skin.listJoints())).size,
    morphs: morphNames(root),
    bounds: bounds(root, report),
    extensions: root.listExtensionsUsed().map((e) => e.extensionName).sort(),
  };
}

// nodePaths maps each node of the default scene, else the first, to its
// node path (above).
function nodePaths(root) {
  const nodes = root.listNodes();
  const index = new Map(nodes.map((node, i) => [node, i]));
  const scene = root.getDefaultScene() ?? root.listScenes()[0];
  const paths = new Map();
  const visit = (siblings, prefix) => {
    for (const node of siblings) {
      const name = node.getName();
      const shared = !name || siblings.some((other) => other !== node && other.getName() === name);
      const path = prefix + (shared ? `${name}#${index.get(node)}` : name);
      paths.set(node, path);
      visit(node.listChildren(), `${path}/`);
    }
  };
  visit(scene?.listChildren() ?? [], '');
  return paths;
}

function meshHash(mesh) {
  const primitives = mesh.listPrimitives().map((primitive) => {
    const hash = createHash('sha256');
    const indices = primitive.getIndices();
    if (indices) hash.update(bytes(indices.getArray()));
    const attributes = (owner) => {
      for (const name of owner.listSemantics().sort()) {
        const a = owner.getAttribute(name);
        hash.update(`${name}|${a.getComponentType()}|${a.getElementSize()}|${a.getNormalized()}|`);
        hash.update(bytes(a.getArray()));
      }
    };
    attributes(primitive);
    primitive.listTargets().forEach(attributes);
    return hash.digest('hex');
  });
  return createHash('sha256').update(primitives.join(',')).digest('hex');
}

// texturesOf are the indices (textureIndex) of the textures a property
// uses, through its extensions too, as listTextureInfoByMaterial walks them.
function texturesOf(graph, property, textureIndex, found = new Set()) {
  for (const edge of graph.listChildEdges(property)) {
    const child = edge.getChild();
    if (child instanceof Texture) found.add(textureIndex.get(child));
    else if (child instanceof ExtensionProperty) texturesOf(graph, child, textureIndex, found);
  }
  return found;
}

// geometryBytes are the bytes of meshes' vertex and index data, each
// accessor once however many primitives share it.
function geometryBytes(meshes) {
  return [...geometryAccessors(meshes)].reduce((n, a) => n + a.getByteLength(), 0);
}

// geometryAccessors are the accessors of meshes' vertex and index data.
function geometryAccessors(meshes) {
  const accessors = new Set();
  for (const mesh of meshes) {
    for (const primitive of mesh.listPrimitives()) {
      for (const owner of [primitive, ...primitive.listTargets()]) {
        owner.listAttributes().forEach((a) => accessors.add(a));
      }
      if (primitive.getIndices()) accessors.add(primitive.getIndices());
    }
  }
  return accessors;
}

function morphNames(root) {
  const names = new Set();
  for (const mesh of root.listMeshes()) {
    const named = mesh.getExtras().targetNames ?? [];
    const count = Math.max(0, ...mesh.listPrimitives().map((p) => p.listTargets().length));
    for (let i = 0; i < count; i++) names.add(named[i] ?? `${mesh.getName()}#${i}`);
  }
  return [...names];
}

function bounds(root, report) {
  const scenes = root.listScenes();
  const scene = report.scenes.properties[Math.max(0, scenes.indexOf(root.getDefaultScene()))];
  if (!scene || ![...scene.bboxMin, ...scene.bboxMax].every(Number.isFinite)) return null;
  return { min: scene.bboxMin, max: scene.bboxMax };
}
