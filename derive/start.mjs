// node start.mjs <script> <args>
//
// Runs a script of this folder as `node <script> <args>` would, and tells a tool that cannot start from a file that a
// tool refuses: a script that does not load, as when a package of its own or one of that package's libraries is not
// there or is not of this system, ends with CANNOT_START. It imports no package itself, so that it always runs.

import { basename } from 'node:path';

// The exit status of a tool that could not start: sysexits' EX_UNAVAILABLE, which neither Node.js nor any script here
// gives for what a file holds.
export const CANNOT_START = 69;

const [, self, script, ...args] = process.argv;
if (script && basename(self) === 'start.mjs') {
  process.argv = [process.argv[0], script, ...args];
  // Not awaited: the script imports this module (tool.mjs), which must have ended by then. A script's own failure ends
  // in it (tool.mjs, run), so what is caught here kept it from running at all.
  import(new URL(script, import.meta.url).href).catch((err) => {
    console.error(err.message);
    process.exit(CANNOT_START);
  });
}
