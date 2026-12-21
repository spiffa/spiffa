// The Rig X-ray's skeleton (ui-spec.md section 26): the bones of a model's root in Spiffa's original graph, posed as
// the panel's instance (render/panel.js objects(): the copy-back), each a joint with its side and world point. No
// React and no three of its own; XrayLayer.jsx draws it.

// a joint's side from its name: `_L`, `.L` (not the start of a word, as `.Lid`), `Left` and `left` are the left, the
// same for the right; else the centre
const LEFT = /[_.]L(?![a-z])|Left|left/;
const RIGHT = /[_.]R(?![a-z])|Right|right/;
export const sideOf = (name) => (LEFT.test(name) ? "L" : RIGHT.test(name) ? "R" : "C");

// a bone's name: its glTF node's raw name (the last segment of its node path, node-paths.js), as three's own object
// names are sanitized ("hand.L" becomes "handL"); its object name where it has no path
function nameOf(bone) {
  const path = bone.userData.spiffaNode;
  return path === undefined ? bone.name : path.slice(path.lastIndexOf("/") + 1);
}

// skeletonOf(root) → {joints: [{name, side, world: [x, y, z]}], bones: [[parentIndex, childIndex]]} | null: every Bone
// under root, in the order of a traversal, with a bone from each to the bone it hangs from; null for a model with none
export function skeletonOf(root) {
  if (!root) return null;
  root.updateMatrixWorld(true);
  const found = [];
  root.traverse((o) => o.isBone && found.push(o));
  if (!found.length) return null;
  const index = new Map(found.map((bone, i) => [bone, i]));
  return {
    joints: found.map((bone) => {
      const name = nameOf(bone);
      // its world matrix's translation
      const e = bone.matrixWorld.elements;
      return { name, side: sideOf(name), world: [e[12], e[13], e[14]] };
    }),
    bones: found.flatMap((bone, child) => (index.has(bone.parent) ? [[index.get(bone.parent), child]] : [])),
  };
}
