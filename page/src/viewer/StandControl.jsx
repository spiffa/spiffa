import { useEffect, useRef, useState } from "react";
import { Button, Label, NumberField, Popover, Switch, ToggleButton, Tooltip } from "@heroui/react";
import { SlidersVertical } from "@gravity-ui/icons";
import { levelName } from "./levels.js";
import { firstStand, fromDefaults, TREES } from "./stand.js";

// The toolbar's Stand (ui-spec.md sections 18 and 28): a ToggleButton that draws the version's model as a stand of trees
// (stand.js), and beside it an icon Button that opens the Stand Popover while it is on: Trees, where each level after the
// first starts, Seed, Wind and Reset. While Stand cannot be on, it is disabled, with the reason in a Tooltip.
//   stand: the stand drawn (the address's; null: off); reason: why it cannot be on (null: it can); roles: the levels'
//   roles after the first, nearest first; wind: false while the stand reports no wind, windNote then the look's words;
//   onStand(on) turns it on or off; onChange(stand) changes it
//   anchor: {ref, isOpen, onOpenChange}, below 640 px (the toolbar's More Dropdown): no buttons, the popover opens from
//     that menu, hangs from the element ref holds and has Stand's own Switch at its top

// how long a mouse rests on a disabled control before its reason shows, in ms (the toolbar's tooltips' delay)
const HOVER_DELAY = 300;

// a control disabled with `reason` in a Tooltip: a disabled control hears no hover and takes no focus, so the tooltip's
// own trigger, a wrapper the pointer and Tab reach, carries it. The mouse resting on it opens it whatever input came
// last (react-aria opens a tooltip on hover only after a pointer press, so after Tab the reason would never show on
// hover), and keyboard focus opens it as react-aria does.
function Reasoned({ reason, children }) {
  const [open, setOpen] = useState(false);
  const timer = useRef(0);
  useEffect(() => () => clearTimeout(timer.current), []);
  if (!reason) return children;
  const enter = (e) => {
    if (e.pointerType !== "mouse") return;
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setOpen(true), HOVER_DELAY);
  };
  const leave = () => {
    clearTimeout(timer.current);
    setOpen(false);
  };
  return (
    <Tooltip delay={HOVER_DELAY} isOpen={open} onOpenChange={setOpen}>
      <Tooltip.Trigger role="presentation" tabIndex={0} className="inline-flex" onPointerEnter={enter} onPointerLeave={leave}>
        {children}
      </Tooltip.Trigger>
      <Tooltip.Content>{reason}</Tooltip.Content>
    </Tooltip>
  );
}

// a Switch with its label
function LabeledSwitch({ label, isSelected, isDisabled, onChange }) {
  return (
    <Switch size="sm" isSelected={isSelected} isDisabled={isDisabled} onChange={onChange}>
      <Switch.Content>
        <Switch.Control>
          <Switch.Thumb />
        </Switch.Control>
        <Label className="text-sm">{label}</Label>
      </Switch.Content>
    </Switch>
  );
}

// a whole number's NumberField of `label`, from `min`, at most `max`; onChange(value) once it is set
function Field({ label, value, min, max, isDisabled, onChange }) {
  return (
    <NumberField value={value} minValue={min} maxValue={max} step={1} isDisabled={isDisabled} onChange={(v) => Number.isFinite(v) && onChange(v)} className="min-w-0">
      <Label className="text-sm font-normal">{label}</Label>
      <NumberField.Group>
        <NumberField.DecrementButton />
        <NumberField.Input />
        <NumberField.IncrementButton />
      </NumberField.Group>
    </NumberField>
  );
}

export default function StandControl({ stand, reason, roles, wind, windNote, onStand, onChange, anchor = null }) {
  const on = Boolean(stand) && !reason;
  const shown = stand ?? firstStand(roles);
  const set = (patch) => onChange({ ...shown, ...patch });
  const defaults = fromDefaults(roles);
  const fromAt = (i) => shown.from[i] ?? defaults[i];
  const settings = (
    <Popover.Content placement={anchor ? "bottom end" : "bottom start"} triggerRef={anchor?.ref} className="w-72 max-w-[calc(100vw-2rem)]">
      <Popover.Dialog aria-label="Stand" className="flex flex-col gap-4">
        {anchor && (
          <div className="flex flex-col gap-1">
            <Reasoned reason={reason}>
              <LabeledSwitch label="Stand" isSelected={on} isDisabled={Boolean(reason)} onChange={onStand} />
            </Reasoned>
            {/* on the phone no pointer hovers: the reason is said under the switch */}
            {reason && <p className="text-sm text-muted">{reason}</p>}
          </div>
        )}
        <Field label="Trees" value={shown.count} min={TREES.min} max={TREES.max} isDisabled={!on} onChange={(count) => set({ count })} />
        {roles.map((role, i) => (
          <Field key={role} label={`${levelName(role)} from (m)`} value={fromAt(i)} min={0} isDisabled={!on} onChange={(m) => set({ from: roles.map((_, j) => (j === i ? m : fromAt(j))) })} />
        ))}
        <Field label="Seed" value={shown.seed} min={0} isDisabled={!on} onChange={(seed) => set({ seed })} />
        <Reasoned reason={on && wind === false ? windNote : null}>
          <LabeledSwitch label="Wind" isSelected={shown.sway && wind !== false} isDisabled={!on || wind === false} onChange={(sway) => set({ sway })} />
        </Reasoned>
        <Button size="sm" variant="tertiary" className="self-start" isDisabled={!on} onPress={() => onChange(firstStand(roles))}>
          Reset
        </Button>
      </Popover.Dialog>
    </Popover.Content>
  );
  // below 640 px the popover alone, opened from the More Dropdown
  if (anchor) {
    return (
      <Popover isOpen={anchor.isOpen} onOpenChange={anchor.onOpenChange}>
        {settings}
      </Popover>
    );
  }
  return (
    <div className="flex items-center gap-1">
      <Reasoned reason={reason}>
        <ToggleButton size="sm" isSelected={on} isDisabled={Boolean(reason)} onChange={onStand}>
          Stand
        </ToggleButton>
      </Reasoned>
      {/* the popover opens while the stand is on */}
      {on ? (
        <Popover>
          <Button isIconOnly size="sm" variant="tertiary" aria-label="Stand options">
            <SlidersVertical aria-hidden />
          </Button>
          {settings}
        </Popover>
      ) : (
        <Button isIconOnly size="sm" variant="tertiary" aria-label="Stand options" isDisabled>
          <SlidersVertical aria-hidden />
        </Button>
      )}
    </div>
  );
}
