// What the address and the viewers read of a panel's drawing, apart from the modules that draw it (kit.js, lod.js,
// draw.js), so that reading and writing the address (viewer/url.js) never loads three: the 2D viewer reads it too.

// the override views by the name setOverride takes; none is the look
export const OVERRIDES = ["none", "clay", "wireframe", "normals", "matcap", "uv-checker", "vertex-colors", "unlit"];

// how far out the game's LOD choice is looked for (lod.js), which is also as far as the viewer's Distance reaches, in
// metres
export const FARTHEST = 1000;

// the perspective camera's vertical field of view, in degrees
export const FOV = 28;
