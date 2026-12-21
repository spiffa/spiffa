// node fixtures.mjs <dir>
//
// Writes the deterministic test files Spiffa's tests share into <dir>, the same
// bytes on every run with the pinned tools:
//
//   box.glb        node and mesh `box`: one box, 12 triangles, normals, UVs
//   parts-v1.glb   a 1.7 m figure: under the root node `figure`, the nodes
//                  `body` (with COLOR_0), `head`, `hand_L`, `hand_R`,
//                  `shoe_L` and `shoe_R`, each a box at its place
//   parts-v2.glb   parts-v1 with `hand_L`'s vertices moved 1 cm along +X,
//                  every other mesh byte-identical
//   parts.json     the parts file for parts-v1
//   names.glb      an unnamed node, two sibling nodes both named `Cube.001`,
//                  one of them with a two-primitive mesh; node indices differ
//                  from the nodes' places among their siblings; besides the
//                  default scene, a node `orphan` in no scene and a node
//                  `elsewhere` in a second scene, each with a mesh
//   skinned.glb    a box skinned to two bones, with one morph target
//   rig.glb        a 1.7 m figure of boxes, each its own mesh `<bone>_box`
//                  skinned whole to one of the bones RIG names; clips `idle`
//                  (1.0 s, the spine sways ±5°) and `wave` (2.0 s,
//                  `upperarm_R` lifts 120° out to the side and back); morph
//                  targets `Grip.L` and `Grip.R` (the hand boxes close up)
//                  and `HatOff` (the head box's top comes down)
//   rig-noclip.glb rig.glb with only the clip `idle`
//   textured.glb   a box with a 4096² RGB PNG base colour
//   alpha.glb      a box with a 4096² RGBA PNG base colour, alphaMode BLEND
//   corrupt.glb    a valid GLB header and a truncated JSON chunk
//   bodies.glb     two levels in one file: root nodes `body` (a 4 × 1.4 ×
//                  1.6 m box, material `near`), `body_far` (the same box,
//                  material `far`) and `wheel_a` … `wheel_d` (0.6 m boxes at
//                  the corners, material `tyre`), 12 triangles each, 72 in all
//   bodies-v2.glb  bodies.glb with a 2-triangle quad added to `body_far`'s
//                  mesh (14 triangles), every other mesh byte-identical
//   instanced.glb  bodies.glb with one mesh `wheel` (a 0.6 m box about its
//                  origin) that the nodes `wheel_a` … `wheel_d` all use,
//                  each moved to its corner
//   concept_front.png  512 × 1024, a flat #e8e4dc ground with a 200 × 800 px
//                  figure from x 156 and y 150 to x 356 and y 950: its left
//                  half (as the picture shows it) red, its right half blue
//   concept_back.png   concept_front.png mirrored: red on the right
//   mislabelled.png    a JPEG named .png, 848 × 1264: a flat #785a3c
//   deep.png       512 × 512 16-bit RGB: red rises with x and green with y
//                  (256 a pixel), blue 32768, and (10, 10) = [1000, 2000, 3000]
//   big.png        4096 × 4096 RGBA: red x mod 256, green y mod 256, blue
//                  (x + y) mod 256, alpha from 64 to 255 down the picture,
//                  and (1000, 2000) = [12, 34, 56, 78]: a picture that gets
//                  zoom tiles
//   truncated.png  big.png's first 64 KB: its header says 4096 × 4096, its
//                  data ends early
//   v1.png         1024 × 1024, a flat #8ca0b4 ground
//   v2.png         v1.png with a red 100 × 100 box at (700, 700)
//   tall.png       683 × 1024, a flat #5a7850
//   small.png      800 × 600, a flat #b4966e: a picture that needs no tiles
//   grey.png       256 × 256 8-bit grey, 1 channel: (x + y) mod 256, and
//                  (10, 10) = 77
//   palette.png    256 × 256, a palette PNG of 8 colours in 32 px squares,
//                  and (10, 10) = [200, 40, 40]
//   turned-6.jpg   a phone photo: stored 300 × 200, a flat #808080 with a red
//                  60 × 40 block in its stored top left corner, and EXIF
//                  Orientation 6 (turn 90° clockwise to show it): upright it
//                  is 200 × 300 with the block in its top right corner
//   turned-8.jpg   the same stored pixels with Orientation 8 (turn 90°
//                  anticlockwise): upright 200 × 300, the block bottom left
//   turned-6.png, turned-6.webp, turned-6.tiff  turned-6.jpg's pixels with
//                  Orientation 6 in a PNG (eXIf), a WebP and a TIFF
//
// glTF axes: +Y up, the figure faces +Z, so its left (`_L`) is +X.

import { mkdir, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { NodeIO } from '@gltf-transform/core';
import sharp from 'sharp';
import { FIGURE, figureFile, figureGLB, newDocument } from '../figure.mjs';

const dir = process.argv[2];
if (!dir || process.argv.length > 3) {
  console.error('usage: node fixtures.mjs <dir>');
  process.exit(2);
}

// how far parts-v2.glb's left hand is from parts-v1.glb's, in metres
const HAND_L_SHIFT = 0.01;

function boxFile() {
  const { doc, scene, material, box } = newDocument();
  const mesh = doc.createMesh('box').addPrimitive(box([-0.5, -0.5, -0.5], [0.5, 0.5, 0.5], material('box', [0.8, 0.8, 0.8, 1])));
  scene.addChild(doc.createNode('box').setMesh(mesh));
  return doc;
}

function partsFile() {
  const parts = Object.entries(FIGURE).map(([name, part]) => ({
    name,
    nodes: [name],
    pivot: part.pivot,
    axes: part.axes,
    ...(part.mirror ? { mirror: part.mirror } : {}),
  }));
  return `${JSON.stringify({ spiffaParts: 1, mirrorX: true, parts }, null, 2)}\n`;
}

function namesFile() {
  const { doc, scene, material, box } = newDocument();
  const grey = material('grey', [0.6, 0.6, 0.6, 1]);
  const red = material('red', [0.8, 0.2, 0.2, 1]);
  const cube = (min, max) => box(min, max, grey);
  // created in another order than the scene lists them, so each node's index
  // differs from its place among its siblings
  const twoParts = doc.createNode('Cube.001').setTranslation([1.5, 0, 0]).setMesh(
    doc.createMesh('cube_two_parts')
      .addPrimitive(cube([-0.5, -0.5, -0.5], [0.5, 0, 0.5]))
      .addPrimitive(box([-0.5, 0, -0.5], [0.5, 0.5, 0.5], red)),
  );
  const unnamed = doc.createNode().setTranslation([-1.5, 0, 0]).setMesh(
    doc.createMesh('plain').addPrimitive(cube([-0.5, -0.5, -0.5], [0.5, 0.5, 0.5])),
  );
  const onePart = doc.createNode('Cube.001').setMesh(
    doc.createMesh('cube').addPrimitive(cube([-0.5, -0.5, -0.5], [0.5, 0.5, 0.5])),
  );
  scene.addChild(unnamed).addChild(onePart).addChild(twoParts);
  // nodes 3 and 4, outside the default scene: no node path lists them
  doc.createNode('orphan').setMesh(doc.createMesh('orphan').addPrimitive(cube([-0.5, -0.5, -0.5], [0.5, 0.5, 0.5])));
  doc.createScene('other').addChild(
    doc.createNode('elsewhere').setMesh(doc.createMesh('elsewhere').addPrimitive(cube([-0.5, -0.5, -0.5], [0.5, 0.5, 0.5]))),
  );
  return doc;
}

// The bodies' box and the wheels' centres (metres).
const BODY = { min: [-2, 0.3, -0.8], max: [2, 1.7, 0.8] };
const WHEELS = { wheel_a: [1.3, 0.3, 0.8], wheel_b: [1.3, 0.3, -0.8], wheel_c: [-1.3, 0.3, 0.8], wheel_d: [-1.3, 0.3, -0.8] };

function bodiesFile(withQuad, instanced = false) {
  const { doc, scene, accessor, material, box } = newDocument();
  const far = material('far', [0.45, 0.5, 0.6, 1]);
  const bodyFar = doc.createMesh('body_far').addPrimitive(box(BODY.min, BODY.max, far));
  scene.addChild(doc.createNode('body').setMesh(doc.createMesh('body').addPrimitive(box(BODY.min, BODY.max, material('near', [0.8, 0.3, 0.2, 1])))));
  scene.addChild(doc.createNode('body_far').setMesh(bodyFar));
  const tyre = material('tyre', [0.1, 0.1, 0.1, 1]);
  const wheel = instanced && doc.createMesh('wheel').addPrimitive(box([-0.3, -0.3, -0.3], [0.3, 0.3, 0.3], tyre));
  for (const [name, c] of Object.entries(WHEELS)) {
    if (instanced) {
      scene.addChild(doc.createNode(name).setMesh(wheel).setTranslation(c));
      continue;
    }
    const mesh = doc.createMesh(name).addPrimitive(box(c.map((x) => x - 0.3), c.map((x) => x + 0.3), tyre));
    scene.addChild(doc.createNode(name).setMesh(mesh));
  }
  if (withQuad) {
    // made last, so the other meshes' accessors keep their bytes and places:
    // a plate facing up, 1 cm over the box's top
    const y = BODY.max[1] + 0.01;
    bodyFar.addPrimitive(doc.createPrimitive()
      .setAttribute('POSITION', accessor('VEC3', new Float32Array([-1, y, 0.6, 1, y, 0.6, 1, y, -0.6, -1, y, -0.6])))
      .setAttribute('NORMAL', accessor('VEC3', new Float32Array([0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, 0])))
      .setAttribute('TEXCOORD_0', accessor('VEC2', new Float32Array([0, 1, 1, 1, 1, 0, 0, 0])))
      .setIndices(accessor('SCALAR', new Uint16Array([0, 1, 2, 0, 2, 3])))
      .setMaterial(far));
  }
  return doc;
}

function skinnedFile() {
  const { doc, scene, accessor, material, box } = newDocument();
  const primitive = box([-0.25, 0, -0.25], [0.25, 1, 0.25], material('skinned', [0.4, 0.6, 0.8, 1]));
  const position = primitive.getAttribute('POSITION').getArray();
  const count = position.length / 3;
  const joints = new Uint8Array(count * 4);
  const weights = new Float32Array(count * 4);
  const flare = new Float32Array(count * 3);
  for (let i = 0; i < count; i++) {
    const top = position[i * 3 + 1] > 0.5;
    // the bottom follows bone_root, the top bone_tip
    joints[i * 4] = top ? 1 : 0;
    weights[i * 4] = 1;
    if (top) flare.set([Math.sign(position[i * 3]) * 0.15, 0, Math.sign(position[i * 3 + 2]) * 0.15], i * 3);
  }
  primitive
    .setAttribute('JOINTS_0', accessor('VEC4', joints))
    .setAttribute('WEIGHTS_0', accessor('VEC4', weights))
    .addTarget(doc.createPrimitiveTarget('flare').setAttribute('POSITION', accessor('VEC3', flare)));
  const mesh = doc.createMesh('skinned_box').addPrimitive(primitive).setWeights([0]).setExtras({ targetNames: ['flare'] });

  const tip = doc.createNode('bone_tip').setTranslation([0, 0.5, 0]);
  const root = doc.createNode('bone_root').addChild(tip);
  // inverse bind matrices, column-major: bone_root sits at the origin,
  // bone_tip 0.5 m up
  const inverseBind = new Float32Array([
    1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1,
    1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, -0.5, 0, 1,
  ]);
  const skin = doc.createSkin('rig').addJoint(root).addJoint(tip).setSkeleton(root)
    .setInverseBindMatrices(accessor('MAT4', inverseBind));
  // a skinned mesh's node is a scene root: parent transforms never move it
  scene.addChild(doc.createNode('skinned_box').setMesh(mesh).setSkin(skin)).addChild(root);
  return doc;
}

// The rig's bones: each its parent, where it sits at rest (metres, no turn), and the box skinned to it.
const RIG = {
  hips: { parent: null, at: [0, 0.95, 0], min: [-0.15, 0.85, -0.1], max: [0.15, 1.05, 0.1] },
  spine: { parent: 'hips', at: [0, 1.05, 0], min: [-0.16, 1.05, -0.1], max: [0.16, 1.42, 0.1] },
  neck: { parent: 'spine', at: [0, 1.42, 0], min: [-0.05, 1.42, -0.05], max: [0.05, 1.5, 0.05] },
  head: { parent: 'neck', at: [0, 1.5, 0], min: [-0.1, 1.5, -0.11], max: [0.1, 1.7, 0.11], morph: 'HatOff' },
  upperarm_L: { parent: 'spine', at: [0.22, 1.42, 0], min: [0.18, 1.13, -0.04], max: [0.26, 1.42, 0.04] },
  forearm_L: { parent: 'upperarm_L', at: [0.22, 1.13, 0], min: [0.185, 0.88, -0.035], max: [0.255, 1.13, 0.035] },
  hand_L: { parent: 'forearm_L', at: [0.22, 0.88, 0], min: [0.19, 0.7, -0.03], max: [0.25, 0.88, 0.03], morph: 'Grip.L' },
  upperarm_R: { parent: 'spine', at: [-0.22, 1.42, 0], min: [-0.26, 1.13, -0.04], max: [-0.18, 1.42, 0.04] },
  forearm_R: { parent: 'upperarm_R', at: [-0.22, 1.13, 0], min: [-0.255, 0.88, -0.035], max: [-0.185, 1.13, 0.035] },
  hand_R: { parent: 'forearm_R', at: [-0.22, 0.88, 0], min: [-0.25, 0.7, -0.03], max: [-0.19, 0.88, 0.03], morph: 'Grip.R' },
  thigh_L: { parent: 'hips', at: [0.09, 0.85, 0], min: [0.03, 0.5, -0.07], max: [0.15, 0.85, 0.07] },
  shin_L: { parent: 'thigh_L', at: [0.09, 0.5, 0], min: [0.04, 0.08, -0.06], max: [0.14, 0.5, 0.06] },
  foot_L: { parent: 'shin_L', at: [0.09, 0.08, 0], min: [0.04, 0, -0.07], max: [0.14, 0.08, 0.18] },
  thigh_R: { parent: 'hips', at: [-0.09, 0.85, 0], min: [-0.15, 0.5, -0.07], max: [-0.03, 0.85, 0.07] },
  shin_R: { parent: 'thigh_R', at: [-0.09, 0.5, 0], min: [-0.14, 0.08, -0.06], max: [-0.04, 0.5, 0.06] },
  foot_R: { parent: 'shin_R', at: [-0.09, 0.08, 0], min: [-0.14, 0, -0.07], max: [-0.04, 0.08, 0.18] },
};

// a turn of `degrees` about the z axis as a quaternion [x, y, z, w]
const aboutZ = (degrees) => {
  const half = (degrees * Math.PI) / 360;
  return [0, 0, Math.sin(half), Math.cos(half)];
};

function rigFile(clips) {
  const { doc, scene, accessor, material, box } = newDocument();
  const skinColour = material('skin', [0.86, 0.68, 0.56, 1]);
  const clothes = material('clothes', [0.2, 0.25, 0.45, 1]);
  const bones = {};
  for (const [name, { parent, at }] of Object.entries(RIG)) {
    const from = parent ? RIG[parent].at : [0, 0, 0];
    bones[name] = doc.createNode(name).setTranslation(at.map((v, i) => v - from[i]));
    if (parent) bones[parent].addChild(bones[name]);
  }
  const joints = Object.keys(RIG);
  // inverse bind matrices, column-major: each bone at its rest place, unturned
  const inverseBind = new Float32Array(joints.flatMap((name) => {
    const [x, y, z] = RIG[name].at;
    return [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -x, -y, -z, 1];
  }));
  const skin = doc.createSkin('rig').setSkeleton(bones.hips).setInverseBindMatrices(accessor('MAT4', inverseBind));
  for (const name of joints) skin.addJoint(bones[name]);
  for (const [index, [name, part]] of joints.map((n) => [n, RIG[n]]).entries()) {
    const bare = name.startsWith('hand') || name === 'head';
    const primitive = box(part.min, part.max, bare ? skinColour : clothes);
    const position = primitive.getAttribute('POSITION').getArray();
    const count = position.length / 3;
    const boneOf = new Uint8Array(count * 4);
    const weights = new Float32Array(count * 4);
    for (let i = 0; i < count; i++) {
      boneOf[i * 4] = index;
      weights[i * 4] = 1;
    }
    primitive.setAttribute('JOINTS_0', accessor('VEC4', boneOf)).setAttribute('WEIGHTS_0', accessor('VEC4', weights));
    const mesh = doc.createMesh(`${name}_box`).addPrimitive(primitive);
    if (part.morph) {
      // a hand closes: its bottom comes up 8 cm and forward 4 cm; the head's top comes down 6 cm
      const moved = new Float32Array(count * 3);
      const middle = (part.min[1] + part.max[1]) / 2;
      for (let i = 0; i < count; i++) {
        const top = position[i * 3 + 1] > middle;
        if (part.morph === 'HatOff' && top) moved.set([0, -0.06, 0], i * 3);
        if (part.morph !== 'HatOff' && !top) moved.set([0, 0.08, 0.04], i * 3);
      }
      primitive.addTarget(doc.createPrimitiveTarget(part.morph).setAttribute('POSITION', accessor('VEC3', moved)));
      mesh.setWeights([0]).setExtras({ targetNames: [part.morph] });
    }
    // a skinned mesh's node is a scene root: parent transforms never move it
    scene.addChild(doc.createNode(`${name}_box`).setMesh(mesh).setSkin(skin));
  }
  scene.addChild(bones.hips);

  // each clip: a rotation channel per bone it turns, keyframes [seconds, degrees about z]; LINEAR between them
  const CLIPS = {
    idle: { spine: [[0, 0], [0.25, 5], [0.5, 0], [0.75, -5], [1, 0]] },
    // the right arm hangs along -y: turning it -120° about z lifts it out to the figure's right (-x)
    wave: { upperarm_R: [[0, 0], [1, -120], [2, 0]] },
  };
  for (const clip of clips) {
    const animation = doc.createAnimation(clip);
    for (const [bone, keys] of Object.entries(CLIPS[clip])) {
      const sampler = doc.createAnimationSampler()
        .setInput(accessor('SCALAR', new Float32Array(keys.map(([t]) => t))))
        .setOutput(accessor('VEC4', new Float32Array(keys.flatMap(([, degrees]) => aboutZ(degrees)))))
        .setInterpolation('LINEAR');
      const channel = doc.createAnimationChannel().setTargetNode(bones[bone]).setTargetPath('rotation').setSampler(sampler);
      animation.addSampler(sampler).addChannel(channel);
    }
  }
  return doc;
}

// A 4096² checker of 16 × 16 cells in two colours (RGB or RGBA) as a PNG.
function checkerPNG(even, odd) {
  const size = 4096;
  const cell = size / 16;
  const channels = even.length;
  const pixels = Buffer.alloc(size * size * channels);
  const rowBytes = size * channels;
  for (let cellRow = 0; cellRow < 16; cellRow++) {
    const row = Buffer.alloc(rowBytes);
    for (let x = 0; x < size; x++) row.set((Math.floor(x / cell) + cellRow) % 2 ? odd : even, x * channels);
    for (let y = cellRow * cell; y < (cellRow + 1) * cell; y++) row.copy(pixels, y * rowBytes);
  }
  return sharp(pixels, { raw: { width: size, height: size, channels } }).png().toBuffer();
}

function texturedFile(name, png, alphaMode) {
  const { doc, scene, material, box } = newDocument();
  const texture = doc.createTexture(name).setImage(png).setMimeType('image/png');
  const mat = material(name, [1, 1, 1, 1]).setBaseColorTexture(texture).setAlphaMode(alphaMode);
  scene.addChild(doc.createNode(name).setMesh(doc.createMesh(name).addPrimitive(box([-0.5, -0.5, -0.5], [0.5, 0.5, 0.5], mat))));
  return doc;
}

// A GLB cut in the middle of its JSON chunk; the header's length is the cut
// file's, the chunk's header still claims the whole JSON.
function corrupt(glb) {
  const view = new DataView(glb.buffer, glb.byteOffset, glb.byteLength);
  const jsonLength = view.getUint32(12, true);
  const cut = new Uint8Array(glb.subarray(0, 20 + Math.floor(jsonLength / 2)));
  new DataView(cut.buffer).setUint32(8, cut.byteLength, true);
  return cut;
}

// A concept picture: a 512 × 1024 flat ground with a 200 × 800 px figure in
// the middle from y 150 to 950, its two halves `left` and `right` (RGB).
function conceptPNG(left, right) {
  const [width, height] = [512, 1024];
  const pixels = Buffer.alloc(width * height * 3);
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const inFigure = x >= 156 && x < 356 && y >= 150 && y < 950;
      pixels.set(inFigure ? (x < 256 ? left : right) : [0xe8, 0xe4, 0xdc], (y * width + x) * 3);
    }
  }
  return sharp(pixels, { raw: { width, height, channels: 3 } }).png().toBuffer();
}
const RED = [200, 40, 40];

// A JPEG under a PNG's name, as some pictures are: 848 × 1264, one flat colour.
function mislabelledJPEG() {
  return sharp({ create: { width: 848, height: 1264, channels: 3, background: { r: 0x78, g: 0x5a, b: 0x3c } } }).jpeg({ quality: 90 }).toBuffer();
}

// A 16-bit RGB PNG, 512 × 512: red x · 256, green y · 256, blue 32768, and
// the pixel (10, 10) [1000, 2000, 3000], so a reader that keeps 8 bits
// gets it wrong. A Uint16Array is read by sharp as 16-bit samples.
function deepPNG() {
  const size = 512;
  const samples = new Uint16Array(size * size * 3);
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) samples.set([x * 256, y * 256, 32768], (y * size + x) * 3);
  }
  samples.set([1000, 2000, 3000], (10 * size + 10) * 3);
  return sharp(samples, { raw: { width: size, height: size, channels: 3 } }).toColourspace('rgb16').png().toBuffer();
}
const BLUE = [40, 60, 200];

// A large RGBA picture (big.png): every channel varies, so its tiles differ
// and its alpha is kept or lost visibly, and one pixel has a value of its
// own to read back.
function bigPNG() {
  const size = 4096;
  const pixels = Buffer.alloc(size * size * 4);
  for (let y = 0; y < size; y++) {
    const alpha = 64 + Math.floor((y * 191) / (size - 1));
    for (let x = 0; x < size; x++) pixels.set([x % 256, y % 256, (x + y) % 256, alpha], (y * size + x) * 4);
  }
  pixels.set([12, 34, 56, 78], (2000 * size + 1000) * 4);
  return sharp(pixels, { raw: { width: size, height: size, channels: 4 } }).png().toBuffer();
}

// A flat picture of w × h in one RGB colour, with a red 100 × 100 box at
// (700, 700) when boxed (v2.png).
function flatPNG(width, height, colour, boxed = false) {
  const pixels = Buffer.alloc(width * height * 3);
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const inBox = boxed && x >= 700 && x < 800 && y >= 700 && y < 800;
      pixels.set(inBox ? [255, 0, 0] : colour, (y * width + x) * 3);
    }
  }
  return sharp(pixels, { raw: { width, height, channels: 3 } }).png().toBuffer();
}
const GROUND = [0x8c, 0xa0, 0xb4];

// A 256 × 256 8-bit grey picture of one channel: (x + y) mod 256, and the
// pixel (10, 10) 77, so a reader that expands grey to RGB is seen.
function greyPNG() {
  const size = 256;
  const pixels = Buffer.alloc(size * size);
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) pixels[y * size + x] = (x + y) % 256;
  }
  pixels[10 * size + 10] = 77;
  return sharp(pixels, { raw: { width: size, height: size, channels: 1 } }).toColourspace('b-w').png().toBuffer();
}

// A 256 × 256 palette PNG of PALETTE's 8 colours in 32 px squares, (10, 10)
// red: 8 colours or fewer are kept exactly (no dither).
function palettePNG() {
  const size = 256;
  const pixels = Buffer.alloc(size * size * 3);
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) pixels.set(PALETTE[(Math.floor(x / 32) + Math.floor(y / 32)) % 8], (y * size + x) * 3);
  }
  pixels.set(RED, (10 * size + 10) * 3);
  return sharp(pixels, { raw: { width: size, height: size, channels: 3 } }).png({ palette: true, colours: 8, dither: 0 }).toBuffer();
}
// A phone photo's stored pixels (turned-*): 300 × 200 grey with a red
// 60 × 40 block at the stored top left, written as format with the EXIF
// Orientation orientation (a TIFF LZW-compressed, which Go's reader reads).
function turned(orientation, format) {
  const [width, height] = [300, 200];
  const pixels = Buffer.alloc(width * height * 3, 0x80);
  for (let y = 0; y < 40; y++) {
    for (let x = 0; x < 60; x++) pixels.set(RED, (y * width + x) * 3);
  }
  return sharp(pixels, { raw: { width, height, channels: 3 } }).withMetadata({ orientation })[format](format === 'tiff' ? { compression: 'lzw' } : {}).toBuffer();
}

const PALETTE = [RED, BLUE, [240, 200, 60], [60, 160, 90], [20, 20, 20], [230, 230, 230], [140, 90, 160], [90, 200, 210]];

const io = new NodeIO();
const [rgb, rgba] = await Promise.all([
  checkerPNG([222, 120, 60], [60, 110, 200]),
  checkerPNG([240, 200, 60, 255], [60, 160, 90, 96]),
]);
const box = await io.writeBinary(boxFile());
const big = await bigPNG();
const files = {
  'box.glb': box,
  'parts-v1.glb': await figureGLB(),
  'parts-v2.glb': await io.writeBinary(figureFile(HAND_L_SHIFT)),
  'parts.json': partsFile(),
  'names.glb': await io.writeBinary(namesFile()),
  'skinned.glb': await io.writeBinary(skinnedFile()),
  'rig.glb': await io.writeBinary(rigFile(['idle', 'wave'])),
  'rig-noclip.glb': await io.writeBinary(rigFile(['idle'])),
  'textured.glb': await io.writeBinary(texturedFile('textured', rgb, 'OPAQUE')),
  'alpha.glb': await io.writeBinary(texturedFile('alpha', rgba, 'BLEND')),
  'corrupt.glb': corrupt(box),
  'bodies.glb': await io.writeBinary(bodiesFile(false)),
  'bodies-v2.glb': await io.writeBinary(bodiesFile(true)),
  'instanced.glb': await io.writeBinary(bodiesFile(false, true)),
  'concept_front.png': await conceptPNG(RED, BLUE),
  'concept_back.png': await conceptPNG(BLUE, RED),
  'mislabelled.png': await mislabelledJPEG(),
  'deep.png': await deepPNG(),
  'big.png': big,
  'truncated.png': big.subarray(0, 64 * 1024),
  'v1.png': await flatPNG(1024, 1024, GROUND),
  'v2.png': await flatPNG(1024, 1024, GROUND, true),
  'tall.png': await flatPNG(683, 1024, [0x5a, 0x78, 0x50]),
  'small.png': await flatPNG(800, 600, [0xb4, 0x96, 0x6e]),
  'grey.png': await greyPNG(),
  'palette.png': await palettePNG(),
  'turned-6.jpg': await turned(6, 'jpeg'),
  'turned-8.jpg': await turned(8, 'jpeg'),
  'turned-6.png': await turned(6, 'png'),
  'turned-6.webp': await turned(6, 'webp'),
  'turned-6.tiff': await turned(6, 'tiff'),
};
await mkdir(dir, { recursive: true });
await Promise.all(Object.entries(files).map(([name, bytes]) => writeFile(path.join(dir, name), bytes)));
