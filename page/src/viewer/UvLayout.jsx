import { useMemo } from "react";
import { ListBox, Select } from "@heroui/react";

// The UV layout (ui-spec.md section 18, View): a mesh's UV0 triangles as SVG over the canvas, in the unit square with
// u to the right and v up, as three's UVsDebug draws them on a canvas. The meshes come from the panel's original graph
// (panel.objects()), so the layout is the same under every look; a Select over the canvas picks the mesh.

// a node path's last segment, which names a mesh where the path alone does not repeat it
const lastSegment = (path) => path.split("/").at(-1);

// The meshes with UV0 in the panel's original graph, one per glTF node in the order of the graph: [{node, name,
// meshes}], node its path (userData.spiffaNode, render/node-paths.js), name its last segment, or the whole path where
// two nodes share that segment, and meshes three's meshes of it, one per primitive. None: the model has no UVs.
export function uvMeshes({ roots }) {
  const byNode = new Map();
  for (const root of roots) {
    root.traverse((o) => {
      if (!o.isMesh || !o.geometry.attributes.uv) return;
      const node = o.userData.spiffaNode ?? o.name;
      if (!byNode.has(node)) byNode.set(node, { node, meshes: [] });
      byNode.get(node).meshes.push(o);
    });
  }
  const list = [...byNode.values()];
  const shared = (name) => list.filter((m) => lastSegment(m.node) === name).length > 1;
  return list.map((m) => ({ ...m, name: shared(lastSegment(m.node)) ? m.node : lastSegment(m.node) }));
}

// to 4 decimals, a tenth of a pixel on a 1,000 px square
const round = (v) => Math.round(v * 1e4) / 1e4;

// the meshes' UV0 triangles as one SVG path in the unit square, v up: a closed outline for each triangle
function trianglesPath(meshes) {
  const parts = [];
  for (const { geometry } of meshes) {
    const { index } = geometry;
    const uv = geometry.attributes.uv;
    const corner = (i) => {
      const at = index ? index.getX(i) : i;
      return `${round(uv.getX(at))} ${round(1 - uv.getY(at))}`;
    };
    const count = index ? index.count : uv.count;
    for (let i = 0; i + 2 < count; i += 3) parts.push(`M${corner(i)}L${corner(i + 1)}L${corner(i + 2)}Z`);
  }
  return parts.join("");
}

// The overlay over the canvas box: with more than one mesh, the Select that picks one (onSelect(node)), then the
// selected mesh's layout (`selected`, a node path; else the first mesh) in the room left. The camera still turns
// through it.
export default function UvLayout({ meshes, selected, onSelect }) {
  const shown = meshes.find((m) => m.node === selected) ?? meshes[0];
  const path = useMemo(() => trianglesPath(shown.meshes), [shown]);
  return (
    <div className="pointer-events-none absolute inset-0 flex flex-col gap-2 p-3">
      {meshes.length > 1 && (
        <Select
          aria-label="Mesh"
          selectedKey={shown.node}
          onSelectionChange={(key) => key !== null && onSelect(key)}
          className="pointer-events-auto w-40"
        >
          <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox aria-label="Meshes">
              {meshes.map((m) => (
                <ListBox.Item key={m.node} id={m.node} textValue={m.name}>
                  {m.name}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
      )}
      <svg role="img" aria-label={`UV layout of ${shown.name}`} viewBox="-0.01 -0.01 1.02 1.02" className="min-h-0 w-full flex-1 text-accent">
        <rect width="1" height="1" className="fill-background/85 stroke-border" vectorEffect="non-scaling-stroke" />
        <path d={path} fill="none" stroke="currentColor" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
      </svg>
    </div>
  );
}
