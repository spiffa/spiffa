import { Button, Kbd, Label, ListBox, Popover, Select, Slider, Switch, Tooltip } from "@heroui/react";
import { Eye } from "@gravity-ui/icons";

// The toolbar's Show (ui-spec.md sections 18 and 26): an icon Button that opens a Popover of what Spiffa draws over the
// model: the Rig X-ray (X), the concept picture (C) with its Opacity slider under it, the 1.8 m figure beside the
// model, and Size, the size the model is drawn at. A switch that cannot serve is disabled, with its reason in a
// Tooltip.
//   xray: {on, reason (why it cannot be turned on; null: it can), onChange(on)}
//   concept: {opacity (null: off), reason, onChange(on), onOpacity(opacity)}
//   figure: {on, reason, onChange(on)}
//   fit: {value ('figure', 'unit'; null: as published), reason (why it cannot change; null: it can), onChange(value)}
//   anchor: {ref, isOpen, onOpenChange}, below 640 px (the toolbar's More Dropdown): no button, the popover opens from
//     that menu and hangs from the element ref holds

// a Switch with its label and key (a switch may have none), and with `reason` disabled: a disabled switch hears no
// hover and takes no focus, so the tooltip's own trigger, a wrapper the pointer and Tab reach, carries the reason
function ShowSwitch({ label, shortcut = null, on, reason, onChange }) {
  const control = (
    <Switch size="sm" isSelected={on && !reason} isDisabled={Boolean(reason)} onChange={onChange} aria-keyshortcuts={shortcut}>
      <Switch.Content>
        <Switch.Control>
          <Switch.Thumb />
        </Switch.Control>
        <Label className="text-sm">{label}</Label>
      </Switch.Content>
    </Switch>
  );
  return (
    <div className="flex items-center justify-between gap-3">
      {reason ? (
        <Tooltip delay={300}>
          <Tooltip.Trigger role="presentation" tabIndex={0} className="inline-flex">
            {control}
          </Tooltip.Trigger>
          <Tooltip.Content>{reason}</Tooltip.Content>
        </Tooltip>
      ) : (
        control
      )}
      {shortcut && (
        <Kbd>
          <Kbd.Content>{shortcut}</Kbd.Content>
        </Kbd>
      )}
    </div>
  );
}

// the concept picture's opacity, as the slider says it
const PERCENT = { style: "percent" };

// Size's choices: the address's fit (url.js; "published" for none)
const SIZES = [
  ["published", "As published"],
  ["figure", "Fit to a 1.668 m figure"],
  ["unit", "1 m high"],
];

// Size, disabled with its reason in a Tooltip as a ShowSwitch is
function SizeSelect({ fit }) {
  const control = (
    <Select
      selectedKey={fit.value ?? "published"}
      onSelectionChange={(key) => key !== null && fit.onChange(key === "published" ? null : key)}
      isDisabled={Boolean(fit.reason)}
      className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3"
    >
      <Label className="text-sm font-normal">Size</Label>
      <Select.Trigger>
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox aria-label="Size">
          {SIZES.map(([id, words]) => (
            <ListBox.Item key={id} id={id} textValue={words}>
              {words}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
  if (!fit.reason) return control;
  return (
    <Tooltip delay={300}>
      <Tooltip.Trigger role="presentation" tabIndex={0} className="flex">
        {control}
      </Tooltip.Trigger>
      <Tooltip.Content>{fit.reason}</Tooltip.Content>
    </Tooltip>
  );
}

export default function ShowPopover({ xray, concept, figure, fit, anchor = null }) {
  const conceptOn = concept.opacity !== null && !concept.reason;
  return (
    <Popover isOpen={anchor?.isOpen} onOpenChange={anchor?.onOpenChange}>
      {!anchor && (
        <Button isIconOnly size="sm" variant="tertiary" aria-label="Show">
          <Eye aria-hidden />
        </Button>
      )}
      <Popover.Content placement={anchor ? "bottom end" : "bottom start"} triggerRef={anchor?.ref} className="w-72 max-w-[calc(100vw-2rem)]">
        <Popover.Dialog aria-label="Show" className="flex flex-col gap-4">
          <ShowSwitch label="Rig X-ray" shortcut="X" on={xray.on} reason={xray.reason} onChange={xray.onChange} />
          <div className="flex flex-col gap-2">
            <ShowSwitch label="Concept picture" shortcut="C" on={conceptOn} reason={concept.reason} onChange={concept.onChange} />
            {conceptOn && (
              <Slider
                minValue={0}
                maxValue={1}
                step={0.05}
                value={concept.opacity}
                onChange={concept.onOpacity}
                formatOptions={PERCENT}
                // one row: the label, the track, the value
                className="grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 [grid-template-areas:'label_track_output']"
              >
                <Label className="text-sm font-normal">Opacity</Label>
                <Slider.Output className="min-w-10 text-end text-sm font-normal text-muted" />
                <Slider.Track>
                  <Slider.Fill />
                  <Slider.Thumb />
                </Slider.Track>
              </Slider>
            )}
          </div>
          <ShowSwitch label="1.8 m figure" on={figure.on} reason={figure.reason} onChange={figure.onChange} />
          <SizeSelect fit={fit} />
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}
