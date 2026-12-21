// The one loader: Spiffa loads every file. GLTFLoader with KTX2 and meshopt, in Spiffa's own three; it stamps
// node paths on what it makes and answers the model's info. Profiles never load files.
import { Box3, Group, REVISION } from "three/webgpu";
import { MeshoptDecoder } from "three/addons/libs/meshopt_decoder.module.js";
import { GLTFLoader } from "three/addons/loaders/GLTFLoader.js";
import { KTX2Loader } from "three/addons/loaders/KTX2Loader.js";
import { clone as cloneSkinned } from "three/addons/utils/SkeletonUtils.js";
import { defaultSceneOnly, stampNodePaths } from "./node-paths.js";

// the KTX2 transcoder of this three, which the page build copies there (package.json build:decoders)
const TRANSCODER = `/dist/basis-r${REVISION}/`;

// how many triangles a glTF primitive draws: none for points and lines (derive/tool.mjs triangles)
function triangles(json, primitive) {
  const count = json.accessors[primitive.indices ?? primitive.attributes.POSITION]?.count ?? 0;
  const mode = primitive.mode ?? 4;
  if (mode === 4) return Math.floor(count / 3);
  if (mode === 5 || mode === 6) return Math.max(count - 2, 0);
  return 0;
}

// the morph targets' names: a mesh's extras.targetNames, else <mesh>#<i> (derive/stats.mjs morphNames)
function morphNames(json) {
  const names = new Set();
  for (const mesh of json.meshes ?? []) {
    const named = mesh.extras?.targetNames ?? [];
    const count = Math.max(0, ...mesh.primitives.map((p) => p.targets?.length ?? 0));
    for (let i = 0; i < count; i++) names.add(named[i] ?? `${mesh.name ?? ""}#${i}`);
  }
  return [...names];
}

// ModelInfo: the meshes as derive/stats.mjs lists them (each node of the default scene's tree with a mesh, in node
// order, by node path: a node without a path is not listed), the clips, the morph targets' names and the bounds as
// loaded, in metres, or null when there is nothing to bound. root is the default scene.
function modelInfo(id, gltf, root, paths) {
  const { json } = gltf.parser;
  const meshes = (json.nodes ?? []).flatMap((node, i) => {
    if (node.mesh === undefined || paths[i] === undefined) return [];
    const mesh = json.meshes[node.mesh];
    return [{ node: paths[i], name: mesh.name ?? "", triangles: mesh.primitives.reduce((n, p) => n + triangles(json, p), 0) }];
  });
  // a skinned mesh is bounded through its bones' world matrices, which nothing has computed yet
  root.updateMatrixWorld(true);
  const box = new Box3().setFromObject(root);
  return {
    id,
    meshes,
    clips: gltf.animations.map(({ name, duration }) => ({ name, duration })),
    morphs: morphNames(json),
    bounds: box.isEmpty() ? null : { min: box.min.toArray(), max: box.max.toArray() },
  };
}

// frees what a graph holds on the renderers that drew it: its geometry, materials and their textures; `shared` keeps
// the geometry and textures a copy shares with the graph it was made from, and frees only its materials
export function disposeGraph(root, { shared = false } = {}) {
  root.traverse((o) => {
    if (!shared) o.geometry?.dispose();
    for (const m of [o.material].flat()) {
      if (!m) continue;
      if (!shared) for (const value of Object.values(m)) if (value?.isTexture) value.dispose();
      m.dispose();
    }
  });
}

// The page's loaders, one for each set of compressed texture formats the renderers take (the KTX2 transcoder's target,
// its workerConfig): renderers that take the same formats share one GLTFLoader, one KTX2 worker pool, and each file,
// fetched and parsed once while anything holds it. {gltf, ktx2, users, files: url → {loading, holders}}
const loaders = new Map();

// createModelLoader(renderer): renderer is the one that will draw the textures, whose compressed formats KTX2 files
// are transcoded to. load(url, id, onProgress) answers {gltf, root, info, release()}, root the default scene (an empty
// Group for a file with no scene): each holder of a file gets a copy of the graph as loaded, which shares its geometry,
// materials and textures, and the loaded graph stays as it was, a template no holder draws or moves, so a panel opened
// beside another starts from the file at rest (Adjust moves parts in its own copy); release() lets it go, and the last
// release frees the file.
// onProgress({loaded, total}) hears the file's bytes come in (total 0 while its size is not known; only the holder
// that started the load hears them). dispose() lets the loader go, and the last user of a shared loader ends its
// transcoder's workers.
export function createModelLoader(renderer) {
  const probe = new KTX2Loader().detectSupport(renderer);
  const key = JSON.stringify(probe.workerConfig);
  let shared = loaders.get(key);
  if (!shared) {
    const ktx2 = new KTX2Loader().setTranscoderPath(TRANSCODER).detectSupport(renderer);
    shared = { ktx2, gltf: new GLTFLoader().setKTX2Loader(ktx2).setMeshoptDecoder(MeshoptDecoder).register(defaultSceneOnly), users: 0, files: new Map() };
    loaders.set(key, shared);
  }
  shared.users++;
  const { files } = shared;
  const parse = async (url, onProgress) => {
    const gltf = await shared.gltf.loadAsync(url, onProgress && ((e) => onProgress({ loaded: e.loaded, total: e.lengthComputable ? e.total : 0 })));
    const paths = stampNodePaths(gltf);
    const root = gltf.scene ?? new Group();
    return { gltf, root, info: modelInfo(null, gltf, root, paths) };
  };
  let disposed = false;
  return {
    async load(url, id = url, onProgress) {
      if (!files.has(url)) {
        const file = { loading: parse(url, onProgress), holders: 0 };
        // a file that fails to load is asked for anew next time
        file.loading.catch(() => files.get(url) === file && files.delete(url));
        files.set(url, file);
      }
      const file = files.get(url);
      file.holders++;
      let loaded;
      try {
        loaded = await file.loading;
      } catch (e) {
        file.holders--;
        throw e;
      }
      let held = true;
      return {
        gltf: loaded.gltf,
        root: cloneSkinned(loaded.root),
        info: { ...loaded.info, id },
        release() {
          if (!held) return;
          held = false;
          if (--file.holders > 0 || files.get(url) !== file) return;
          files.delete(url);
          disposeGraph(loaded.root);
        },
      };
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      if (--shared.users > 0) return;
      loaders.delete(key);
      shared.ktx2.dispose();
    },
  };
}
