// Node paths: the one rule derive/stats.mjs, the Go GLB reader and the kit share. Only the nodes of the default scene's
// tree have paths (the glTF `scene`, else scene 0; none when the file has no scene). A node's path is the glTF node
// names from the scene's root node down to it, joined by "/"; a segment is the node's raw glTF name, or
// <name>#<node index> when the name is empty or a sibling has the same name. The scene's root nodes are siblings of
// each other; a node in no scene, or only in another scene, has no path and is never a sibling.
// three's own object names are sanitized (Cube.001 becomes Cube001, a repeated name gets _1) and never match a path.

// nodePaths answers each node's path, by node index (undefined for a node outside the default scene's tree), from a
// glTF's json.
function nodePaths(json) {
  const nodes = json.nodes ?? [];
  const paths = new Array(nodes.length);
  const visit = (siblings, prefix) => {
    for (const index of siblings) {
      const name = nodes[index].name ?? "";
      const shared = !name || siblings.some((other) => other !== index && (nodes[other].name ?? "") === name);
      paths[index] = prefix + (shared ? `${name}#${index}` : name);
      visit(nodes[index].children ?? [], `${paths[index]}/`);
    }
  };
  visit(json.scenes?.[json.scene ?? 0]?.nodes ?? [], "");
  return paths;
}

// defaultSceneOnly is a GLTFLoader plugin that loads the default scene alone. GLTFLoader keeps parser.associations
// (object → node index) for the last scene it finished loading only, so with every scene of a file loaded the default
// scene's objects could lose their node indices; and Spiffa draws the default scene alone.
export function defaultSceneOnly(parser) {
  return {
    name: "spiffa_default_scene_only",
    beforeRoot() {
      const { json } = parser;
      const scene = json.scenes?.[json.scene ?? 0];
      json.scenes = scene ? [scene] : [];
      if (scene) json.scene = 0;
    },
  };
}

// stampNodePaths writes each object GLTFLoader made from a glTF node of the default scene its path as
// userData.spiffaNode, from the loader's associations (object → node index) and the file's raw names, and answers the
// paths by node index. A mesh made for one primitive of a node's mesh with several primitives sits in the node's
// Group and takes the node's path too, so every mesh carries one. The loader must load with defaultSceneOnly.
export function stampNodePaths(gltf) {
  const { associations, json } = gltf.parser;
  const paths = nodePaths(json);
  gltf.scene?.traverse((object) => {
    const node = associations.get(object)?.nodes;
    if (node !== undefined) object.userData.spiffaNode = paths[node];
    else if (object.isMesh && object.parent?.userData.spiffaNode !== undefined) object.userData.spiffaNode = object.parent.userData.spiffaNode;
  });
  return paths;
}

// resolveNode answers the node path `node` names among `paths` (a model's node paths, or some of them), by the one
// rule of a parts file's nodes that Go's parts.Resolve has (testdata/parts/nodes.json holds both to it): node
// itself when it is one of them, else the one path whose last segment is node, a name (no "/"). A name that is the last
// segment of several, or that siblings share (<name>#<index>), throws with their paths; one that is none's throws as a
// node the model lacks.
export function resolveNode(node, paths) {
  if (paths.includes(node)) return node;
  const named = [];
  const shared = [];
  if (!node.includes("/")) {
    for (const path of paths) {
      const last = path.slice(path.lastIndexOf("/") + 1);
      if (last === node) named.push(path);
      else if (last.startsWith(`${node}#`) && /^\d+$/.test(last.slice(node.length + 1))) shared.push(path);
    }
  }
  if (named.length === 1) return named[0];
  const many = named.length ? named : shared;
  if (many.length > 1) throw new Error(`${many.length} nodes of the model have that name; give its path: ${many.join(", ")}`);
  throw new Error("the model has no node of that path or name");
}

// the node paths stamped on a loaded model's objects (stampNodePaths), each once
export function stampedPaths(root) {
  const paths = new Set();
  root.traverse((object) => object.userData.spiffaNode !== undefined && paths.add(object.userData.spiffaNode));
  return [...paths];
}

// the object made from the node at `path` in a loaded model (or its rehomed or copied twin, which keep the stamps): the
// first with that stamp, so a node's Group rather than the meshes of its primitives inside it; null for none
export function objectAt(root, path) {
  let found = null;
  root.traverse((object) => {
    if (!found && object.userData.spiffaNode === path) found = object;
  });
  return found;
}
