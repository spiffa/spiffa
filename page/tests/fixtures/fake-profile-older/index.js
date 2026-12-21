// The stand-in for an older build of a look: the fake profile without two later hooks, createStand and
// ruledMorphs. It imports the fake and passes the rest on, so the two never drift apart.
export {
  THREE,
  meta,
  settings,
  settingsSchema,
  createRenderer,
  setupScene,
  renderFrame,
  prepareModel,
  poseModel,
  pickLod,
} from "../../profiles/fake/index.js";
