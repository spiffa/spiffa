// Lineups (ui-spec.md section 28): several model versions drawn together in one panel, from a version's `lineup` file
// ({spiffaLineup: 1, layout: 'row' | 'given', members}, checked at publish) or the address's `line` (base64url JSON of
// the members). A member is {asset, version, role?, label?, position?, yaw?, scale?} (role model unless named; position
// in glTF metres, yaw in degrees about +Y, scale a size), as a note's view.line keeps it. No React and no three.
import { FOV } from "../render/constants.js";
import { fromBase64url, toBase64url } from "./base64url.js";
import { assetName } from "../project.js";

// the most members a lineup has (the server refuses more), and the gap between two members' bounds in a row, in metres
export const MOST_MEMBERS = 16;
const GAP = 0.3;
// the place a member with no bounds takes in a row (one left out, or with no vertex): a 1 m box on the ground
const UNIT = { min: [-0.5, 0, -0.5], max: [0.5, 1, 0.5] };

const isNumber = (v) => typeof v === "number" && Number.isFinite(v);

// a member as the lineup keeps it, with only a member's fields, or null for a value that is none
export function memberOf(m) {
  if (!m || typeof m !== "object" || typeof m.asset !== "string" || !m.asset || !Number.isInteger(m.version) || m.version < 1) return null;
  const { asset, version, role, label, position, yaw, scale } = m;
  if (role !== undefined && typeof role !== "string") return null;
  if (label !== undefined && typeof label !== "string") return null;
  if (position !== undefined && !(Array.isArray(position) && position.length === 3 && position.every(isNumber))) return null;
  if ((yaw !== undefined && !isNumber(yaw)) || (scale !== undefined && !(isNumber(scale) && scale > 0))) return null;
  return {
    asset,
    version,
    ...(role !== undefined && { role }),
    ...(label !== undefined && { label }),
    ...(position !== undefined && { position }),
    ...(yaw !== undefined && { yaw }),
    ...(scale !== undefined && { scale }),
  };
}

// a list of 1 to MOST_MEMBERS members, or null
function membersOf(list) {
  if (!Array.isArray(list) || list.length < 1 || list.length > MOST_MEMBERS) return null;
  const members = list.map(memberOf);
  return members.every(Boolean) ? members : null;
}

// parseLineup(json) → {layout, members}: a lineup file's text (or its JSON), each member's role model unless named
export function parseLineup(json) {
  let file;
  try {
    file = typeof json === "string" ? JSON.parse(json) : json;
  } catch {
    file = null;
  }
  const members = file?.spiffaLineup === 1 && ["row", "given"].includes(file.layout) ? membersOf(file.members) : null;
  if (!members) throw new Error("This file is not a lineup file Spiffa can read");
  return { layout: file.layout, members: members.map((m) => ({ ...m, role: m.role ?? "model" })) };
}

// the address's `line`: base64url JSON of the members, and back (null for a value that is no line)
export const encodeLine = (members) => toBase64url(JSON.stringify(members));
export function decodeLine(s) {
  try {
    return membersOf(JSON.parse(fromBase64url(s ?? "")));
  } catch {
    return null;
  }
}

// membersIn(lineup, of) → the lineup of a lineup file of the asset `of`, its members named in that asset's project: the
// server checked a lineup file's members in its asset's project, so a lineup named <project>:<slug> (another project's,
// as a link names it) names its members <project>:<member> too; any other is as it is
export function membersIn(lineup, of) {
  const at = of?.indexOf(":") ?? -1;
  if (at < 0) return lineup;
  const project = of.slice(0, at + 1);
  return { ...lineup, members: lineup.members.map((m) => ({ ...m, asset: project + m.asset })) };
}

// a member's model id in its panel, `<i>:<slug>@<n>:<role>`, i its index in the list, so equal members stay apart
export const memberId = (m, i) => `${i}:${m.asset}@${m.version}:${m.role ?? "model"}`;
// the name floating over a member: its label, else its asset and version, "chair-03 v12"
export const memberName = (m) => m.label || `${assetName(m.asset)} v${m.version}`;

// Four sides: four members of a version ({asset, version, role}), turned 0, 90, 180 and −90 degrees
export const fourSides = ({ asset, version, role }) =>
  [0, 90, 180, -90].map((yaw) => ({ asset, version, ...(role && role !== "model" && { role }), yaw }));
// a member at the row's end (a full row stays as it is)
export const withMember = (line, member) => (line.length < MOST_MEMBERS ? [...line, member] : line);

// [x, y, z] of a member's own model, where its placement ({position, yaw, scale}) puts it: sized, turned about +Y,
// then moved
export function placePoint([x, y, z], { position = [0, 0, 0], yaw = 0, scale = 1 }) {
  const turn = (yaw * Math.PI) / 180;
  const [c, s] = [Math.cos(turn), Math.sin(turn)];
  return [position[0] + scale * (x * c + z * s), position[1] + scale * y, position[2] + scale * (z * c - x * s)];
}

// the box round a member's bounds ({min, max} of its own model; null takes a 1 m place) as its placement puts them
export function placedBounds(bounds, placement) {
  const { min, max } = bounds ?? UNIT;
  const corners = [0, 1, 2, 3, 4, 5, 6, 7].map((k) => placePoint([k & 1 ? max[0] : min[0], k & 2 ? max[1] : min[1], k & 4 ? max[2] : min[2]], placement));
  return {
    min: [0, 1, 2].map((a) => Math.min(...corners.map((p) => p[a]))),
    max: [0, 1, 2].map((a) => Math.max(...corners.map((p) => p[a]))),
  };
}

// the box round several boxes ({min, max})
export const unionBounds = (list) => ({
  min: [0, 1, 2].map((a) => Math.min(...list.map((b) => b.min[a]))),
  max: [0, 1, 2].map((a) => Math.max(...list.map((b) => b.max[a]))),
});

// layoutRow(members, bounds[]) → [{position, yaw, scale}]: the members side by side along +x in the listed order, GAP
// between their bounds as each is turned and sized, the row centred on x 0, each member's feet on y 0 (its own z kept)
export function layoutRow(members, bounds) {
  const turned = members.map((m, i) => ({ yaw: m.yaw ?? 0, scale: m.scale ?? 1, box: placedBounds(bounds[i], { yaw: m.yaw ?? 0, scale: m.scale ?? 1 }) }));
  const width = turned.reduce((sum, t) => sum + t.box.max[0] - t.box.min[0], 0) + GAP * (members.length - 1);
  let left = -width / 2;
  return turned.map(({ yaw, scale, box }) => {
    // (+ 0: no −0 on the ground)
    const position = [left - box.min[0], -box.min[1] + 0, 0];
    left += box.max[0] - box.min[0] + GAP;
    return { position, yaw, scale };
  });
}

// each member's placement in a lineup ({layout, members}): a row's (layoutRow), or `given` the file's own
export const placements = ({ layout, members }, bounds) =>
  layout === "given" ? members.map((m) => ({ position: m.position ?? [0, 0, 0], yaw: m.yaw ?? 0, scale: m.scale ?? 1 })) : layoutRow(members, bounds);

// the first view of a lineup (bounds {min, max}, its row's) in a view of width / height = aspect: from the front, 10°
// above, looking at the bounds' centre, as near as keeps every corner of the bounds within ROW_FILL of the view's half
// width and half height (the corners as the camera projects them, near ones larger): the row fills about 88 % of the
// view's width or height, whichever binds first, for any aspect. (render/draw.js firstView frames a model's bounding
// sphere from the front-left, which would leave a long row small and running away into the picture.)
const ROW_ELEVATION = 10;
export const ROW_FILL = 0.88;
export function rowView({ min, max }, aspect) {
  const target = min.map((v, i) => (v + max[i]) / 2);
  const tanV = Math.tan((FOV * Math.PI) / 360);
  const tanH = tanV * aspect;
  const up = (ROW_ELEVATION * Math.PI) / 180;
  // the way from the target to the camera, and the camera's right and up
  const back = [0, Math.sin(up), Math.cos(up)];
  const upward = [0, Math.cos(up), -Math.sin(up)];
  let distance = 0.5;
  for (const x of [min[0], max[0]])
    for (const y of [min[1], max[1]])
      for (const z of [min[2], max[2]]) {
        const rel = [x - target[0], y - target[1], z - target[2]];
        // the corner's depth before the camera is distance − rel·back; it must be at least its offset over the fill
        const toward = rel[1] * back[1] + rel[2] * back[2];
        const side = Math.abs(rel[0]) / (ROW_FILL * tanH);
        const height = Math.abs(rel[1] * upward[1] + rel[2] * upward[2]) / (ROW_FILL * tanV);
        distance = Math.max(distance, toward + side, toward + height);
      }
  return { position: target.map((v, i) => v + back[i] * distance), target, fov: FOV };
}
