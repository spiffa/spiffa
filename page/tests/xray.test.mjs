// The Rig X-ray's skeleton (ui-spec.md section 26, src/viewer/xray.js): every bone under a model's root with its side
// and world place, and the bones between them:
//   node --test page/tests/xray.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { Bone, Group, Mesh } from "three";
import { sideOf, skeletonOf } from "../src/viewer/xray.js";

test("a joint's side comes from its name: _L, .L, Left and left are the left, likewise the right, else the centre", () => {
  for (const name of ["hand_L", "hand.L", "LeftHand", "mixamorig:LeftArm", "arm_left", "hand_L_001"]) assert.equal(sideOf(name), "L", name);
  for (const name of ["hand_R", "hand.R", "RightHand", "arm_right", "foot.R.001"]) assert.equal(sideOf(name), "R", name);
  for (const name of ["spine", "hips", "Upper_Leg", "Root", "head.Lid", "neck"]) assert.equal(sideOf(name), "C", name);
});

test("skeletonOf answers every bone under the root, posed, with the bones between a bone and its parent bone", () => {
  const root = new Group();
  root.position.set(0, 0, 1);
  const hips = new Bone();
  hips.name = "hips";
  hips.position.set(0, 1, 0);
  const hand = new Bone();
  // three's own name is sanitized; the glTF node's raw name is the stamp's last segment
  hand.name = "handL";
  hand.userData.spiffaNode = "hips/hand.L";
  hand.position.set(0.5, 0, 0);
  const mesh = new Mesh();
  hips.add(hand, mesh);
  root.add(hips);
  hips.rotation.z = Math.PI / 2;
  const skeleton = skeletonOf(root);
  assert.deepEqual(
    skeleton.joints.map(({ name, side }) => [name, side]),
    [
      ["hips", "C"],
      ["hand.L", "L"],
    ],
  );
  assert.deepEqual(skeleton.joints[0].world, [0, 1, 1]);
  assert.deepEqual(
    skeleton.joints[1].world.map((v) => Math.round(v * 1000) / 1000),
    [0, 1.5, 1],
  );
  assert.deepEqual(skeleton.bones, [[0, 1]]);
});

test("a model with no bone has no skeleton", () => {
  const root = new Group();
  root.add(new Mesh());
  assert.equal(skeletonOf(root), null);
  assert.equal(skeletonOf(null), null);
});
