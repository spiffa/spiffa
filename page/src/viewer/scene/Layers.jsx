import { useEffect, useRef, useState } from "react";
import { Button, Description, Dropdown, Label } from "@heroui/react";
import { ChevronDown } from "@gravity-ui/icons";
import { overlayPaths } from "./overlays.js";

// A scene's layers and overlays (ui-spec.md section 19, "Layers and overlays"): the toolbar's Layers Dropdown, and
// their paths in a panel's pin layer.

// The Layers Dropdown: a checkbox item for each of `roles` ([{id, label}], overlays.js rolesOf: the layers the data
// defines that have anything to show), those `selected` (a Set of ids) checked, then each id of `selected` the data
// does not define, as written, checked, with why; onChange(ids) gives the ones checked then. Hidden while there are
// none.
export const NOT_IN_DATA = "This layer is not in this scene's data";
export function LayersMenu({ roles, missing = [], selected, onChange }) {
  const items = [...roles, ...missing.map((id) => ({ id, label: id, missing: true }))];
  if (!items.length) return null;
  return (
    <Dropdown>
      <Button size="sm" variant="secondary">
        Layers
        <ChevronDown aria-hidden />
      </Button>
      <Dropdown.Popover placement="bottom start">
        <Dropdown.Menu
          aria-label="Layers"
          selectionMode="multiple"
          selectedKeys={[...selected]}
          onSelectionChange={(keys) => onChange(keys === "all" ? items.map((r) => r.id) : items.map((r) => r.id).filter((id) => keys.has(id)))}
        >
          {items.map((r) => (
            <Dropdown.Item key={r.id} id={r.id} textValue={r.label}>
              <Dropdown.ItemIndicator />
              {r.missing ? (
                <div className="flex flex-col">
                  <Label>{r.label}</Label>
                  <Description>{NOT_IN_DATA}</Description>
                </div>
              ) : (
                <Label>{r.label}</Label>
              )}
            </Dropdown.Item>
          ))}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}

const minus = (a, b) => a.map((v, i) => v - b[i]);
const dot = (a, b) => a.reduce((sum, v, i) => sum + v * b[i], 0);

// where world points land on the panel (its project, CSS pixels), each with whether it is in front of the camera,
// which a path breaks at (an orthographic camera sees all of them); the notes' shapes too (SceneShapes.jsx)
export function projector(panel) {
  const { position, target, projection } = panel.getCamera();
  const way = minus(target, position);
  return (points) => panel.project(points).map(({ x, y }, i) => ({ x, y, front: projection === "orthographic" || dot(minus(points[i], position), way) > 0 }));
}

// The layers of `layers` (a Set of layer ids) of the panel's draw list as SVG in its pin layer (Pins.jsx children):
// polylines and rings stroke-warning 2 px, layer outlines stroke-muted 1 px, labels 12 px fill-foreground with a 3 px
// stroke-background halo; drawn again after each camera the panel drew (subscribe) and when the panel's size changes,
// none while the panel has no draw list in (drawList null)
export function LayersOverlay({ drawList, layers, panelOf, subscribe }) {
  const [paths, setPaths] = useState([]);
  const group = useRef(null);
  useEffect(() => {
    if (!drawList || !layers.size) {
      setPaths([]);
      return undefined;
    }
    let frame = 0;
    const draw = () => {
      frame = 0;
      const panel = panelOf();
      if (panel) setPaths(overlayPaths(drawList, projector(panel), layers));
    };
    const ask = () => (frame ||= requestAnimationFrame(draw));
    ask();
    const stop = subscribe(ask);
    const observer = new ResizeObserver(ask);
    observer.observe(group.current.ownerSVGElement);
    return () => {
      stop();
      observer.disconnect();
      cancelAnimationFrame(frame);
    };
  }, [drawList, layers, panelOf, subscribe]);
  return (
    <g ref={group} data-layers>
      {paths.map(
        (p, i) =>
          p.d && (
            <path
              key={`${p.role}:${i}`}
              d={p.d}
              data-role={p.role}
              data-kind={p.kind}
              fill="none"
              strokeLinejoin="round"
              strokeWidth={p.kind === "outline" ? 1 : 2}
              className={p.kind === "outline" ? "stroke-muted" : "stroke-warning"}
            />
          ),
      )}
      {paths.map(
        (p, i) =>
          p.label && (
            <text
              key={`${p.role}:${i}:label`}
              x={p.at.x}
              y={p.at.y}
              dy={p.kind === "label" ? 0 : -8}
              textAnchor="middle"
              paintOrder="stroke"
              strokeWidth={3}
              strokeLinejoin="round"
              className="fill-foreground stroke-background text-xs"
            >
              {p.label}
            </text>
          ),
      )}
    </g>
  );
}
