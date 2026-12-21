import { useId } from "react";
import { Sliders } from "@gravity-ui/icons";
import { Button, Disclosure, Input, Label, ListBox, NumberField, Popover, Select, Slider, Switch, TextField, Tooltip } from "@heroui/react";
import { controlsOf, nonDefault, optionAt, schemaOf, shows, validValue, valueAt, withValue } from "./schema-controls.js";

// The toolbar's Settings (ui-spec.md section 18, "Settings popover"): an icon Button that opens a Popover of the look's
// settings, drawn from its plain JSON Schema or the types of its defaults (schema-controls.js), with Spiffa's
// presentation config for the profile on top, and Reset. A look without settings has the Button disabled, with why.

// a number's decimals as its step has them: 0.05 → 2
const decimals = (step) => (step && !Number.isInteger(step) ? (String(step).split(".")[1]?.length ?? 2) : 0);

// a field's description, muted under it
function Help({ id, children }) {
  return (
    children && (
      <p id={id} className="text-xs text-muted">
        {children}
      </p>
    )
  );
}

// one control at its value, which calls set(control, value) on a change
function Control({ control, value, set, values, ui }) {
  const help = useId();
  const described = control.description ? help : undefined;
  if (control.kind === "group") {
    const children = control.children.filter((c) => shows(c, values, ui));
    if (!children.length) return null;
    return (
      <Disclosure defaultExpanded>
        <Disclosure.Heading>
          <Disclosure.Trigger className="flex w-full items-center justify-between gap-2 text-start text-sm font-medium">
            {control.label}
            <Disclosure.Indicator />
          </Disclosure.Trigger>
        </Disclosure.Heading>
        <Disclosure.Content>
          <Disclosure.Body className="flex flex-col gap-4 pt-3">
            {children.map((c) => (
              <Control key={c.path} control={c} value={valueAt(values, c.path)} set={set} values={values} ui={ui} />
            ))}
          </Disclosure.Body>
        </Disclosure.Content>
      </Disclosure>
    );
  }
  let field;
  if (control.kind === "switch") {
    field = (
      <Switch size="sm" isSelected={value === true} onChange={(on) => set(control, on)} aria-describedby={described}>
        <Switch.Content>
          <Switch.Control>
            <Switch.Thumb />
          </Switch.Control>
          <Label className="text-sm">{control.label}</Label>
        </Switch.Content>
      </Switch>
    );
  } else if (control.kind === "slider") {
    field = (
      <Slider
        minValue={control.min}
        maxValue={control.max}
        step={control.step}
        value={value}
        onChange={(v) => set(control, v)}
        formatOptions={{ maximumFractionDigits: decimals(control.step) }}
        aria-describedby={described}
      >
        <Label className="text-sm font-normal">{control.label}</Label>
        <Slider.Output className="text-sm font-normal text-muted" />
        <Slider.Track>
          <Slider.Fill />
          <Slider.Thumb />
        </Slider.Track>
      </Slider>
    );
  } else if (control.kind === "number") {
    field = (
      <NumberField
        value={value}
        minValue={control.min}
        maxValue={control.max}
        step={control.step}
        onChange={(v) => set(control, v)}
        formatOptions={{ maximumFractionDigits: control.step ? decimals(control.step) : 6 }}
        aria-describedby={described}
      >
        <Label className="text-sm font-normal">{control.label}</Label>
        <NumberField.Group>
          <NumberField.DecrementButton />
          <NumberField.Input />
          <NumberField.IncrementButton />
        </NumberField.Group>
      </NumberField>
    );
  } else if (control.kind === "select") {
    // the choices by their place in the list: a choice's value need not be a string
    const at = optionAt(control, value);
    field = (
      <Select selectedKey={at < 0 ? null : String(at)} onSelectionChange={(key) => key !== null && set(control, control.options[Number(key)].value)} aria-describedby={described}>
        <Label className="text-sm font-normal">{control.label}</Label>
        <Select.Trigger>
          <Select.Value />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover>
          <ListBox aria-label={control.label}>
            {control.options.map((o, i) => (
              <ListBox.Item key={String(i)} id={String(i)} textValue={o.label}>
                {o.label}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            ))}
          </ListBox>
        </Select.Popover>
      </Select>
    );
  } else {
    field = (
      <TextField value={value ?? ""} onChange={(v) => set(control, v)} aria-describedby={described}>
        <Label className="text-sm font-normal">{control.label}</Label>
        <Input />
      </TextField>
    );
  }
  return (
    <div className="flex flex-col gap-1">
      {field}
      <Help id={help}>{control.description}</Help>
    </div>
  );
}

// `look` holds the settings of what draws, {schema, defaults} (Three.js's, or the profile's settingsSchema and
// settings), null until it draws; `ui` is the profile's presentation config; `values` the settings that differ from the defaults (the
// address's ps), and onChange(next) gives the next such settings, each value checked against its field first.
export default function SettingsPopover({ look, ui, values, onChange }) {
  const schema = look && schemaOf(look);
  // nothing draws yet
  if (!look) {
    return (
      <Button isIconOnly size="sm" variant="tertiary" aria-label="Settings" isDisabled>
        <Sliders aria-hidden />
      </Button>
    );
  }
  if (!schema) {
    // a disabled button hears no hover: a wrapper carries the reason
    return (
      <Tooltip delay={300}>
        <span className="inline-flex">
          <Button isIconOnly size="sm" variant="tertiary" aria-label="Settings" isDisabled>
            <Sliders aria-hidden />
          </Button>
        </span>
        <Tooltip.Content>This profile has no settings</Tooltip.Content>
      </Tooltip>
    );
  }
  const defaults = look.defaults ?? {};
  const full = { ...defaults, ...values };
  const config = ui ?? {};
  const set = (control, value) => {
    if (validValue(control, value)) onChange(nonDefault(defaults, withValue(full, control.path, value)));
  };
  return (
    <Popover>
      <Button isIconOnly size="sm" variant="tertiary" aria-label="Settings">
        <Sliders aria-hidden />
      </Button>
      <Popover.Content placement="bottom start" className="w-80 max-w-[calc(100vw-2rem)]">
        <Popover.Dialog aria-label="Settings" className="flex max-h-[70vh] flex-col gap-4 overflow-y-auto">
          {controlsOf(schema, config)
            .filter((c) => shows(c, full, config))
            .map((c) => (
              <Control key={c.path ?? c.label} control={c} value={c.path && valueAt(full, c.path)} set={set} values={full} ui={config} />
            ))}
          <Button size="sm" variant="tertiary" className="self-start" isDisabled={!Object.keys(values).length} onPress={() => onChange({})}>
            Reset
          </Button>
        </Popover.Dialog>
      </Popover.Content>
    </Popover>
  );
}
