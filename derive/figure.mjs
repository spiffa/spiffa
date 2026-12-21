// The figure Spiffa checks a render profile on when it is given no model (profile-check.mjs), and the boxes it is built
// of: a 1.7 m figure whose root node `figure` holds the nodes `body` (with COLOR_0), `head`, `hand_L`, `hand_R`, `shoe_L`
// and `shoe_R`, each a box at its place. The tests' models are built of the same boxes, and their parts-v1.glb is this
// figure. Its bytes are the same on every run with the pinned tools.
//
// glTF axes: +Y up, the figure faces +Z, so its left (`_L`) is +X.

import { Document, NodeIO } from '@gltf-transform/core';

// The figure's parts: each a box between min and max (metres), with the
// pivot and axes its parts-file entry gives.
export const FIGURE = {
  body: { min: [-0.2, 0.08, -0.11], max: [0.2, 1.45, 0.11], pivot: [0, 0.9, 0], axes: 'body' },
  head: { min: [-0.1, 1.45, -0.11], max: [0.1, 1.7, 0.11], pivot: [0, 1.45, 0], axes: 'body' },
  hand_L: { min: [0.21, 0.7, -0.02], max: [0.29, 0.88, 0.02], pivot: [0.25, 0.88, 0], axes: 'pca', mirror: 'hand_R' },
  hand_R: { min: [-0.29, 0.7, -0.02], max: [-0.21, 0.88, 0.02], pivot: [-0.25, 0.88, 0], axes: 'pca', mirror: 'hand_L' },
  shoe_L: { min: [0.05, 0, -0.08], max: [0.15, 0.08, 0.18], pivot: [0.1, 0.08, 0], axes: 'pca', mirror: 'shoe_R' },
  shoe_R: { min: [-0.15, 0, -0.08], max: [-0.05, 0.08, 0.18], pivot: [-0.1, 0.08, 0], axes: 'pca', mirror: 'shoe_L' },
};

// A box's six faces: the normal n and two axes u, v with u × v = n, so the
// corners (-,-), (+,-), (+,+), (-,+) run counter-clockwise seen from outside.
const FACES = [
  { n: [1, 0, 0], u: [0, 0, -1], v: [0, 1, 0] },
  { n: [-1, 0, 0], u: [0, 0, 1], v: [0, 1, 0] },
  { n: [0, 1, 0], u: [1, 0, 0], v: [0, 0, -1] },
  { n: [0, -1, 0], u: [1, 0, 0], v: [0, 0, 1] },
  { n: [0, 0, 1], u: [1, 0, 0], v: [0, 1, 0] },
  { n: [0, 0, -1], u: [-1, 0, 0], v: [0, 1, 0] },
];
const CORNERS = [[-1, -1], [1, -1], [1, 1], [-1, 1]];

function boxGeometry(min, max) {
  const position = [];
  const normal = [];
  const uv = [];
  const indices = [];
  for (const [f, { n, u, v }] of FACES.entries()) {
    for (const [su, sv] of CORNERS) {
      for (let axis = 0; axis < 3; axis++) {
        const side = n[axis] + su * u[axis] + sv * v[axis];
        position.push(side < 0 ? min[axis] : max[axis]);
      }
      normal.push(...n);
      uv.push((su + 1) / 2, (1 - sv) / 2);
    }
    const first = f * 4;
    indices.push(first, first + 1, first + 2, first, first + 2, first + 3);
  }
  return {
    position: new Float32Array(position),
    normal: new Float32Array(normal),
    uv: new Float32Array(uv),
    indices: new Uint16Array(indices),
  };
}

// newDocument() is a glTF document with one buffer and a default scene, and the makers of what goes in it:
// accessor(type, array), material(name, colour) and box(min, max, material), a primitive of 12 triangles with normals
// and UVs
export function newDocument() {
  const doc = new Document();
  const buffer = doc.createBuffer();
  const scene = doc.createScene();
  doc.getRoot().setDefaultScene(scene);
  const accessor = (type, array) => doc.createAccessor().setType(type).setArray(array).setBuffer(buffer);
  const material = (name, color) => doc.createMaterial(name).setBaseColorFactor(color).setRoughnessFactor(0.8);
  const box = (min, max, mat) => {
    const g = boxGeometry(min, max);
    return doc.createPrimitive()
      .setAttribute('POSITION', accessor('VEC3', g.position))
      .setAttribute('NORMAL', accessor('VEC3', g.normal))
      .setAttribute('TEXCOORD_0', accessor('VEC2', g.uv))
      .setIndices(accessor('SCALAR', g.indices))
      .setMaterial(mat);
  };
  return { doc, scene, accessor, material, box };
}

// figureFile(shift) is the figure's document, its left hand moved by shift metres along +X
export function figureFile(handLShift = 0) {
  const { doc, scene, accessor, material, box } = newDocument();
  const skin = material('skin', [0.86, 0.68, 0.56, 1]);
  const shoe = material('shoe', [0.15, 0.12, 0.1, 1]);
  const clothes = material('clothes', [1, 1, 1, 1]);
  const figure = doc.createNode('figure');
  scene.addChild(figure);
  for (const [name, part] of Object.entries(FIGURE)) {
    const shift = name === 'hand_L' ? handLShift : 0;
    const min = [part.min[0] + shift, part.min[1], part.min[2]];
    const max = [part.max[0] + shift, part.max[1], part.max[2]];
    const mat = name === 'body' ? clothes : name.startsWith('shoe') ? shoe : skin;
    const primitive = box(min, max, mat);
    if (name === 'body') {
      // a shirt at the top fading to trousers at the bottom
      const position = primitive.getAttribute('POSITION').getArray();
      const color = new Float32Array(position.length);
      for (let i = 0; i < position.length; i += 3) {
        color.set(position[i + 1] > 1 ? [0.85, 0.3, 0.25] : [0.2, 0.25, 0.45], i);
      }
      primitive.setAttribute('COLOR_0', accessor('VEC3', color));
    }
    figure.addChild(doc.createNode(name).setMesh(doc.createMesh(name).addPrimitive(primitive)));
  }
  return doc;
}

// figureGLB() is the figure as the bytes of a GLB
export async function figureGLB() {
  return new NodeIO().writeBinary(figureFile());
}
