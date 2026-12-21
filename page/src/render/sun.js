// The sun Spiffa finds in a panel's stage (render-profiles.md, "Bring your own renderer"): no profile reports it. It is
// the strongest DirectionalLight in the scene, found by three's own flag (the scene may be of another copy of three),
// outside what Spiffa put there itself (the models, whose glTF may hold lights, and the kit).

// findSun(scene, outside) → {direction: [x, y, z]} | null: the way from the light's target to the light, normalised,
// in world space (glTF axes), of the DirectionalLight with the highest intensity under scene but not under any of
// `outside`; null when there is none, or its light sits on its target
export function findSun(scene, outside = []) {
  let sun = null;
  const look = (o) => {
    if (outside.includes(o)) return;
    if (o.isDirectionalLight && o.visible && (!sun || o.intensity > sun.intensity)) sun = o;
    for (const child of o.children) look(child);
  };
  look(scene);
  if (!sun) return null;
  scene.updateMatrixWorld(true);
  // a target the stage never added to the scene is placed by its own transform alone
  if (!sun.target.parent) sun.target.updateMatrixWorld(true);
  const at = (o) => o.matrixWorld.elements.slice(12, 15);
  const [from, to] = [at(sun.target), at(sun)];
  const way = to.map((v, i) => v - from[i]);
  const length = Math.hypot(...way);
  return length > 0 ? { direction: way.map((v) => v / length) } : null;
}
