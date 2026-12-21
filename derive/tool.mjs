// What Spiffa's derive scripts share: how one runs, how it reads a GLB, how
// it writes raw samples, and the versions of the tools it ran with.
//
// A script runs as `node <script> <args>`, writes one output file and prints
// one line, {"tool": "<versions>"}, which Spiffa records with what it made. A
// failure prints its message on stderr and exits 1, or CANNOT_START for a
// tool that could not start (cannotStart), which is no file's fault.

import { readFileSync } from 'node:fs';
import { readFile } from 'node:fs/promises';
import { Logger, NodeIO } from '@gltf-transform/core';
import { ALL_EXTENSIONS } from '@gltf-transform/extensions';
import { MeshoptDecoder, MeshoptEncoder } from 'meshoptimizer';
import { CANNOT_START } from './start.mjs';

// run runs main with the script's arguments, which must be count; main
// returns the packages it used, whose versions the tool line names.
export async function run(usage, count, main) {
  const args = process.argv.slice(2);
  if (args.length !== count) {
    console.error(`usage: ${usage}`);
    process.exit(2);
  }
  try {
    const packages = await main(args);
    console.log(JSON.stringify({ tool: versions(packages) }));
  } catch (err) {
    console.error(err.message);
    process.exit(err.cannotStart ? CANNOT_START : 1);
  }
}

// versions names node and each package at the version installed here, as
// "node 24.16.0; sharp 0.35.5".
function versions(packages) {
  const installed = packages.map((name) => {
    const pkg = JSON.parse(readFileSync(new URL(`./node_modules/${name}/package.json`, import.meta.url)));
    return `${name} ${pkg.version}`;
  });
  return [`node ${process.versions.node}`, ...installed].join('; ');
}

// The packages a script that reads GLBs uses.
export const GLTF_PACKAGES = ['@gltf-transform/core', '@gltf-transform/extensions', '@gltf-transform/functions', 'meshoptimizer'];

// gltfIO reads and writes GLBs with every extension glTF-Transform knows,
// meshopt compression included. Its documents log warnings only, on stderr,
// so stdout holds the tool line alone.
export async function gltfIO() {
  await Promise.all([MeshoptDecoder.ready, MeshoptEncoder.ready]);
  return new NodeIO()
    .setLogger(new Logger(Logger.Verbosity.WARN))
    .registerExtensions(ALL_EXTENSIONS)
    .registerDependencies({ 'meshopt.decoder': MeshoptDecoder, 'meshopt.encoder': MeshoptEncoder });
}

// readGLB reads the GLB at path, whatever its name (a blob's has no
// extension). A Draco-compressed one is refused: Spiffa has no Draco decoder.
export async function readGLB(io, path) {
  const glb = new Uint8Array(await readFile(path));
  const json = await io.binaryToJSON(glb).catch((err) => {
    throw new Error(`not a GLB Spiffa can read: ${err.message}`);
  });
  const named = [...(json.json.extensionsUsed ?? []), ...(json.json.extensionsRequired ?? [])];
  if (named.includes('KHR_draco_mesh_compression')) {
    throw new Error('Draco-compressed GLBs are not supported');
  }
  return io.readJSON(json);
}

// triangles is how many triangles a primitive draws: none for points and
// lines.
export function triangles(primitive) {
  const count = (primitive.getIndices() ?? primitive.getAttribute('POSITION'))?.getCount() ?? 0;
  switch (primitive.getMode()) {
    case 4: // TRIANGLES
      return Math.floor(count / 3);
    case 5: // TRIANGLE_STRIP
    case 6: // TRIANGLE_FAN
      return Math.max(count - 2, 0);
    default:
      return 0;
  }
}

// bytes are the bytes a typed array holds.
export function bytes(array) {
  return Buffer.from(array.buffer, array.byteOffset, array.byteLength);
}

// rawCell is samples in Spiffa's raw format (SPIFPX1), which the 2D viewer's
// readout and the placement of notes on pictures read byte for byte: a
// 16-byte header, the ASCII "SPIFPX1" and a zero byte, then little-endian
// uint16 width, uint16 height, uint8 channels, uint8 bytes per sample (1 or
// 2) and two zero bytes; then data, the samples row by row as sharp gives
// them (info its raw output's, deep for 2 bytes a sample).
export function rawCell(info, data, deep) {
  const header = Buffer.alloc(16);
  header.write('SPIFPX1\0', 0, 'latin1');
  header.writeUInt16LE(info.width, 8);
  header.writeUInt16LE(info.height, 10);
  header.writeUInt8(info.channels, 12);
  header.writeUInt8(deep ? 2 : 1, 13);
  return Buffer.concat([header, data]);
}
