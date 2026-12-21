// Rehoming: Spiffa loads every file with its own three, and a profile that exports its own three gets each
// panel's model re-created in it, so its renderer meets only objects of its own copy (a light from another copy brings
// that copy's node class with it). The twin keeps every node's name, uuid, transform and node path; its geometry is
// new attributes over the same typed arrays, its materials the same classes with the parameters copied, its textures
// new textures over the same image or mip data, its skeletons the rehomed bones with the same inverse bind matrices,
// and glTF punctual lights become the profile's own lights. Classes are found by name in the profile's namespace
// (object.type, material.type, a texture's isX flags), never by instanceof, so any revision that has them will do.

// a texture's class by its flags, the most specific first
const TEXTURE_CLASSES = [
  ["isCompressedArrayTexture", "CompressedArrayTexture"],
  ["isCompressedCubeTexture", "CompressedCubeTexture"],
  ["isCompressedTexture", "CompressedTexture"],
  ["isDataArrayTexture", "DataArrayTexture"],
  ["isData3DTexture", "Data3DTexture"],
  ["isDataTexture", "DataTexture"],
  ["isCubeTexture", "CubeTexture"],
  ["isCanvasTexture", "CanvasTexture"],
  ["isTexture", "Texture"],
];

// each Map holds Spiffa's object → its twin, so what Spiffa's graph shares the twin shares too
function twins(THREE, dropped) {
  const sources = new Map();
  const textures = new Map();
  const buffers = new Map();
  const attributes = new Map();
  const geometries = new Map();
  const materials = new Map();
  const once = (map, key, make) => {
    if (!map.has(key)) map.set(key, make(key));
    return map.get(key);
  };
  const classOf = (name) => (typeof THREE[name] === "function" ? THREE[name] : null);

  const texture = (t) =>
    once(textures, t, () => {
      const Class = classOf(TEXTURE_CLASSES.find(([flag]) => t[flag])[1]) ?? THREE.Texture;
      const made = new Class();
      // Texture.copy reads everything from its argument: a view of t whose source is the twin's own, so t's source
      // is neither shared nor marked for upload again
      const source = once(sources, t.source, (s) => new (THREE.TextureSource ?? THREE.Source)(s.data));
      made.copy(Object.create(t, { source: { value: source } }));
      return made;
    });

  const buffer = (b) =>
    once(buffers, b, () => {
      const made = new THREE.InterleavedBuffer(b.array, b.stride);
      made.setUsage(b.usage);
      return made;
    });

  const attribute = (a) =>
    once(attributes, a, () => {
      let made;
      if (a.isInterleavedBufferAttribute) {
        made = new THREE.InterleavedBufferAttribute(buffer(a.data), a.itemSize, a.offset, a.normalized);
      } else {
        const Class = a.isInstancedBufferAttribute ? THREE.InstancedBufferAttribute : THREE.BufferAttribute;
        made = new Class(a.array, a.itemSize, a.normalized, a.meshPerAttribute);
        made.setUsage(a.usage);
        made.gpuType = a.gpuType;
      }
      made.name = a.name;
      return made;
    });

  const geometry = (g) =>
    once(geometries, g, () => {
      const made = new THREE.BufferGeometry();
      made.name = g.name;
      for (const [name, a] of Object.entries(g.attributes)) made.setAttribute(name, attribute(a));
      if (g.index) made.setIndex(attribute(g.index));
      for (const [name, list] of Object.entries(g.morphAttributes)) made.morphAttributes[name] = list.map(attribute);
      made.morphTargetsRelative = g.morphTargetsRelative;
      for (const { start, count, materialIndex } of g.groups) made.addGroup(start, count, materialIndex);
      made.setDrawRange(g.drawRange.start, g.drawRange.count);
      if (g.boundingBox) made.boundingBox = new THREE.Box3().copy(g.boundingBox);
      if (g.boundingSphere) made.boundingSphere = new THREE.Sphere().copy(g.boundingSphere);
      made.userData = { ...g.userData };
      return made;
    });

  // a material whose class the profile's three lacks is null: its mesh is left out
  const material = (m) =>
    once(materials, m, () => {
      const Class = classOf(m.type);
      if (!Class) return null;
      const made = new Class();
      made.copy(m);
      for (const [key, value] of Object.entries(made)) if (value?.isTexture) made[key] = texture(value);
      made.clippingPlanes = m.clippingPlanes?.map((p) => new THREE.Plane().copy(p)) ?? null;
      return made;
    });
  const materialsOf = (m) => {
    const list = [m].flat().map(material);
    if (list.includes(null)) return null;
    return Array.isArray(m) ? list : list[0];
  };

  // the profile's object for one of Spiffa's, without children; a class it lacks is a plain Object3D that keeps the
  // node's place and children, with a line in dropped
  function object(o) {
    const where = o.userData.spiffaNode ?? (o.name || o.type);
    const lacks = (what) => {
      dropped.push(`${where}: three r${THREE.REVISION} has no ${what}; left out`);
      return new THREE.Object3D();
    };
    const Class = classOf(o.type);
    if (!Class) return lacks(o.type);
    if (o.isMesh || o.isLine || o.isPoints) {
      const m = materialsOf(o.material);
      if (!m) return lacks([o.material].flat().map((x) => x.type).join(", "));
      const made = o.isInstancedMesh ? new Class(geometry(o.geometry), m, o.count) : new Class(geometry(o.geometry), m);
      if (o.morphTargetInfluences) made.morphTargetInfluences = [...o.morphTargetInfluences];
      if (o.morphTargetDictionary) made.morphTargetDictionary = { ...o.morphTargetDictionary };
      if (o.isSkinnedMesh) {
        made.bindMode = o.bindMode;
        made.bindMatrix.copy(o.bindMatrix);
        made.bindMatrixInverse.copy(o.bindMatrixInverse);
      }
      if (o.isInstancedMesh) {
        made.instanceMatrix = attribute(o.instanceMatrix);
        made.instanceColor = o.instanceColor && attribute(o.instanceColor);
        made.morphTexture = o.morphTexture && texture(o.morphTexture);
      }
      return made;
    }
    const made = new Class();
    if (o.isLight) {
      made.color.copy(o.color);
      made.intensity = o.intensity;
      for (const key of ["distance", "decay", "angle", "penumbra", "width", "height"]) if (key in o) made[key] = o[key];
      if (o.groundColor) made.groundColor.copy(o.groundColor);
    }
    if (o.isCamera) {
      for (const key of ["fov", "aspect", "near", "far", "zoom", "focus", "filmGauge", "filmOffset", "left", "right", "top", "bottom"]) {
        if (key in o) made[key] = o[key];
      }
      made.updateProjectionMatrix?.();
    }
    return made;
  }
  return object;
}

function copyPlace(from, to) {
  to.name = from.name;
  to.uuid = from.uuid;
  to.position.copy(from.position);
  to.quaternion.copy(from.quaternion);
  to.scale.copy(from.scale);
  to.up.copy(from.up);
  to.matrixAutoUpdate = from.matrixAutoUpdate;
  to.matrixWorldAutoUpdate = from.matrixWorldAutoUpdate;
  if (!from.matrixAutoUpdate) to.matrix.copy(from.matrix);
  to.visible = from.visible;
  to.castShadow = from.castShadow;
  to.receiveShadow = from.receiveShadow;
  to.frustumCulled = from.frustumCulled;
  to.renderOrder = from.renderOrder;
  to.layers.mask = from.layers.mask;
  to.userData = { ...from.userData };
  to.animations = from.animations;
}

// rehome answers root re-created in the namespace THREE. Each node the profile's three has no class for
// is a plain Object3D, and dropped gets a line naming it.
export function rehome(root, THREE, dropped = []) {
  const object = twins(THREE, dropped);
  const made = new Map();
  const twin = (o) => {
    const t = object(o);
    copyPlace(o, t);
    made.set(o, t);
    for (const child of o.children) t.add(twin(child));
    return t;
  };
  const copy = twin(root);
  const skeletons = new Map();
  for (const [o, t] of made) {
    if (o.isSkinnedMesh && t.isSkinnedMesh) {
      t.skeleton =
        skeletons.get(o.skeleton) ??
        new THREE.Skeleton(
          o.skeleton.bones.map((bone) => made.get(bone) ?? new THREE.Bone()),
          o.skeleton.boneInverses.map((m) => new THREE.Matrix4().copy(m)),
        );
      skeletons.set(o.skeleton, t.skeleton);
    }
    // a glTF spot or directional light aims at its target, a child node
    if (o.isLight && o.target && made.has(o.target)) t.target = made.get(o.target);
  }
  return copy;
}

// objects by node path, in traversal order: a node's Group and the meshes of its primitives share its path
function byPath(root) {
  const paths = new Map();
  root.traverse((o) => {
    const path = o.userData.spiffaNode;
    if (path === undefined) return;
    if (!paths.has(path)) paths.set(path, []);
    paths.get(path).push(o);
  });
  return paths;
}

// syncBack poses Spiffa's original graph as the profile's instance is posed: the root's placement, each node's local
// transform and visibility and each mesh's morph weights, matched by node path. Spiffa calls it only while the original
// is needed (an override view, a hit).
export function syncBack(rehomed, original) {
  const pose = (from, to) => {
    to.position.copy(from.position);
    to.quaternion.copy(from.quaternion);
    to.scale.copy(from.scale);
    to.visible = from.visible;
    if (from.morphTargetInfluences && to.morphTargetInfluences) {
      for (let i = 0; i < to.morphTargetInfluences.length; i++) to.morphTargetInfluences[i] = from.morphTargetInfluences[i] ?? 0;
    }
  };
  pose(rehomed, original);
  const originals = byPath(original);
  for (const [path, list] of byPath(rehomed)) {
    const targets = originals.get(path) ?? [];
    list.forEach((from, i) => targets[i] && pose(from, targets[i]));
  }
  original.updateMatrixWorld(true);
}
