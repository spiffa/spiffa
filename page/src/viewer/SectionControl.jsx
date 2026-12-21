import { Button, Label, Popover, Slider, Switch, ToggleButton, ToggleButtonGroup, Tooltip } from "@heroui/react";

// The toolbar's Section (ui-spec.md section 18): a cut across one of glTF's axes at an offset within the model's
// bounds, Flip and Caps, in a Popover. The panel cuts the look in its own frame, or shows the section on clay where the
// look cannot clip (render/panel.js setClipping); it is never disabled.

// the axes, glTF's: [key, name, what it runs between]
const AXES = [
  ["x", "X", "left–right"],
  ["y", "Y", "up–down"],
  ["z", "Z", "front–back"],
];
const indexOf = (axis) => "xyz".indexOf(axis);

// sectionPlane({axis, offset, flip}) → [nx, ny, nz, constant], the plane setClipping takes: across `axis` at `offset`
// metres, cutting away the side beyond it, which the first view faces (from the front, the left and above), so the cut
// shows; flipped, the side before it
export function sectionPlane({ axis, offset, flip }) {
  const normal = [0, 0, 0];
  normal[indexOf(axis)] = flip ? 1 : -1;
  return [...normal, flip ? -offset : offset];
}

// the bounds ({min, max} as ModelInfo has them; null: a metre round the origin) on an axis: [low, high]
function spanOn(bounds, axis) {
  const { min, max } = bounds ?? { min: [-0.5, -0.5, -0.5], max: [0.5, 0.5, 0.5] };
  return [min[indexOf(axis)], max[indexOf(axis)]];
}

// metres to the millimetre: "0.120 m"
const METRES = { style: "unit", unit: "meter", unitDisplay: "short", minimumFractionDigits: 3, maximumFractionDigits: 3 };

// what Section's button says: "Section", or "Section X" while one is on
export const sectionWords = (cut) => (cut ? `Section ${cut.axis.toUpperCase()}` : "Section");

// `cut` is the section ({axis, offset, flip, caps}, or null for none) and onCut(next) changes it; `bounds` are the
// model's. With `anchor` ({ref, isOpen, onOpenChange}: below 640 px, the toolbar's More Dropdown) there is no button:
// the popover opens from that menu and hangs from the element `ref` holds.
export default function SectionControl({ cut, bounds, onCut, anchor = null }) {
  const [low, high] = spanOn(bounds, cut?.axis ?? "x");
  // an axis chosen cuts through the middle of the bounds on it, keeping Flip and Caps (on at first)
  const choose = (axis) => {
    if (axis === "off") return onCut(null);
    const [from, to] = spanOn(bounds, axis);
    onCut({ axis, offset: (from + to) / 2, flip: cut?.flip ?? false, caps: cut?.caps ?? true });
  };
  return (
    <Popover isOpen={anchor?.isOpen} onOpenChange={anchor?.onOpenChange}>
      {!anchor && (
        <Button size="sm" variant="tertiary">
          {sectionWords(cut)}
        </Button>
      )}
      <Popover.Content placement={anchor ? "bottom end" : "bottom start"} triggerRef={anchor?.ref} className="w-80 max-w-[calc(100vw-2rem)]">
        <Popover.Dialog aria-label="Section" className="flex flex-col gap-4">
          <ToggleButtonGroup
            aria-label="Axis"
            size="sm"
            selectionMode="single"
            disallowEmptySelection
            selectedKeys={[cut?.axis ?? "off"]}
            onSelectionChange={(keys) => {
              const [next] = [...keys];
              if (next) choose(next);
            }}
          >
            <ToggleButton id="off">Off</ToggleButton>
            {AXES.map(([id, name, runs]) => (
              <Tooltip key={id} delay={300}>
                <ToggleButton id={id}>
                  <ToggleButtonGroup.Separator />
                  {name}
                </ToggleButton>
                <Tooltip.Content>{runs}</Tooltip.Content>
              </Tooltip>
            ))}
          </ToggleButtonGroup>
          <Slider
            isDisabled={!cut}
            minValue={low}
            maxValue={high}
            step={0.001}
            value={cut ? Math.min(high, Math.max(low, cut.offset)) : (low + high) / 2}
            onChange={(offset) => onCut({ ...cut, offset })}
            formatOptions={METRES}
          >
            <Label className="text-sm font-normal">Offset</Label>
            <Slider.Output className="text-sm font-normal text-muted" />
            <Slider.Track>
              <Slider.Fill />
              <Slider.Thumb />
            </Slider.Track>
          </Slider>
          <div className="flex items-center justify-between gap-3">
            <ToggleButton size="sm" isDisabled={!cut} isSelected={cut?.flip ?? false} onChange={(flip) => onCut({ ...cut, flip })}>
              Flip
            </ToggleButton>
            <Switch size="sm" isDisabled={!cut} isSelected={cut?.caps ?? true} onChange={(caps) => onCut({ ...cut, caps })}>
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
                <Label className="text-sm">Caps</Label>
              </Switch.Content>
            </Switch>
          </div>
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}
