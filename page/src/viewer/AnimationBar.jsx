import { useSyncExternalStore } from "react";
import { Button, Disclosure, Label, ListBox, Select, Slider, Switch, ToggleButton, ToggleButtonGroup, Tooltip } from "@heroui/react";
import { BackwardStep, ForwardStep, Pause, Play } from "@gravity-ui/icons";
import { clipWords, LEGACY_POSE, NO_RULED, SCRUB, SPEEDS, noClip, timeWords } from "./animation.js";

// The animation bar under the canvas (ui-spec.md section 25): the clip Select, previous, play-pause and next, the scrub
// Slider with the time, speed, Loop and, under a look with poseModel, Shapes; under it the shape sliders. `anim` is
// animation.js useAnimation's, `view` the viewer's (its mo), `phone` below 768 px (two rows, speed a Select).

const REST = "rest";
const clipKey = (name) => (name === null ? REST : `clip:${name}`);
const speedWords = (speed) => `${speed}×`;

// a Select of `items` [{id, label}], named by `label`
function Choice({ label, items, selected, onChange, isDisabled, className = "w-44 shrink-0" }) {
  return (
    <Select aria-label={label} selectedKey={selected} onSelectionChange={(key) => key !== null && onChange(String(key))} isDisabled={isDisabled} className={className}>
      <Select.Trigger className="h-8 min-h-0 items-center py-0">
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox aria-label={label}>
          {items.map(({ id, label: words }) => (
            <ListBox.Item key={id} id={id} textValue={words}>
              {words}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

// a shape's weight, 0 to 1 in steps of 0.05; a long name is cut short with an ellipsis before its value, the whole name
// in a Tooltip on its label
function ShapeSlider({ name, value, onChange }) {
  return (
    <Slider
      minValue={0}
      maxValue={1}
      step={0.05}
      value={value}
      onChange={onChange}
      formatOptions={{ maximumFractionDigits: 2 }}
      className="w-64 grid-cols-[minmax(0,1fr)_auto_minmax(0,2fr)] items-center gap-x-3 [grid-template-areas:'label_output_track']"
    >
      <Tooltip delay={300}>
        <Tooltip.Trigger role="presentation" tabIndex={-1} className="min-w-0">
          <Label className="block w-full min-w-0 truncate text-sm font-normal">{name}</Label>
        </Tooltip.Trigger>
        <Tooltip.Content>{name}</Tooltip.Content>
      </Tooltip>
      <Slider.Output className="min-w-10 text-end text-sm font-normal text-muted" />
      <Slider.Track>
        <Slider.Fill />
        <Slider.Thumb />
      </Slider.Track>
    </Slider>
  );
}

export default function AnimationBar({ anim, view, phone }) {
  const { clock, clips, legacy, shapes, sliders } = anim;
  const state = useSyncExternalStore(clock.onChange, clock.get);
  const { clip, time, duration, playing, speed, loop } = state;
  // a clip no panel's model has (the address's clip=wave): the Select shows "No clip wave" as its choice, the panels stay
  // at rest, and the time and scrub wait for a clip; with several panels, each one without it says so in its header too
  const missing = clip !== null && !clips.some((c) => c.name === clip);
  const resting = clip === null || missing;
  const names = [null, ...clips.map((c) => c.name)];
  const at = missing ? 0 : names.indexOf(clip);
  const speeds = SPEEDS.map((s) => ({ id: String(s), label: speedWords(s) }));
  const disclosure = sliders.length > 0 && (
    <Disclosure defaultExpanded>
      <Disclosure.Heading>
        <Disclosure.Trigger className="flex items-center gap-2 text-start text-sm font-medium">
          {shapes === "rules" ? "Other shapes" : "Shapes"}
          <Disclosure.Indicator />
        </Disclosure.Trigger>
      </Disclosure.Heading>
      <Disclosure.Content>
        <Disclosure.Body className="flex flex-col gap-2 pt-2">
          {anim.unnamed && <p className="text-sm text-muted">{NO_RULED}</p>}
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            {sliders.map((name) => (
              <ShapeSlider key={name} name={name} value={view.mo[name] ?? 0} onChange={(w) => anim.setMorph(name, w)} />
            ))}
          </div>
        </Disclosure.Body>
      </Disclosure.Content>
    </Disclosure>
  );
  if (clips.length === 0) return disclosure || null;

  const row = (
    <div role="toolbar" aria-label="Animation" className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <Choice
        label="Clip"
        items={[
          { id: REST, label: "Rest pose" },
          ...clips.map((c) => ({ id: clipKey(c.name), label: clipWords(c) })),
          ...(missing ? [{ id: clipKey(clip), label: noClip(clip) }] : []),
        ]}
        selected={clipKey(clip)}
        onChange={(key) => anim.choose(key === REST ? null : key.slice("clip:".length))}
        isDisabled={legacy}
      />
      <div className="flex shrink-0 items-center gap-1">
        <Button isIconOnly size="sm" variant="tertiary" aria-label="Previous clip" isDisabled={legacy || at <= 0} onPress={() => anim.choose(names[at - 1])}>
          <BackwardStep aria-hidden />
        </Button>
        <Button isIconOnly size="sm" variant="tertiary" aria-label={playing ? "Pause" : "Play"} aria-keyshortcuts="K" isDisabled={legacy || resting} onPress={anim.toggle}>
          {playing ? <Pause aria-hidden /> : <Play aria-hidden />}
        </Button>
        <Button isIconOnly size="sm" variant="tertiary" aria-label="Next clip" isDisabled={legacy || at >= names.length - 1} onPress={() => anim.choose(names[at + 1])}>
          <ForwardStep aria-hidden />
        </Button>
      </div>
      <Slider
        aria-label="Time"
        minValue={0}
        maxValue={SCRUB}
        value={duration > 0 ? Math.round((time / duration) * SCRUB) : 0}
        onChange={anim.scrub}
        isDisabled={legacy || resting}
        className={`min-w-40 flex-1 ${phone ? "basis-full" : ""}`}
      >
        <Slider.Track>
          <Slider.Fill />
          <Slider.Thumb />
        </Slider.Track>
      </Slider>
      <span className="font-mono text-code whitespace-nowrap text-muted tabular-nums">{missing ? timeWords(0, 0) : timeWords(time, duration)}</span>
      {phone ? (
        <Choice label="Speed" items={speeds} selected={String(speed)} onChange={(s) => anim.setSpeed(Number(s))} isDisabled={legacy} className="w-24 shrink-0" />
      ) : (
        <ToggleButtonGroup
          aria-label="Speed"
          size="sm"
          selectionMode="single"
          disallowEmptySelection
          selectedKeys={[String(speed)]}
          onSelectionChange={(keys) => {
            const [next] = [...keys];
            if (next) anim.setSpeed(Number(next));
          }}
          isDisabled={legacy}
        >
          {speeds.map(({ id, label }) => (
            <ToggleButton key={id} id={id}>
              {label}
            </ToggleButton>
          ))}
        </ToggleButtonGroup>
      )}
      <Switch size="sm" isSelected={loop} onChange={anim.setLoop} isDisabled={legacy}>
        <Switch.Content>
          <Switch.Control>
            <Switch.Thumb />
          </Switch.Control>
          <Label className="text-sm">Loop</Label>
        </Switch.Content>
      </Switch>
      {anim.hasRules && (
        <Choice
          label="Shapes"
          items={[
            { id: "rules", label: "The look's rules" },
            { id: "manual", label: "Manual" },
          ]}
          selected={shapes}
          onChange={anim.setShapes}
          isDisabled={legacy}
        />
      )}
    </div>
  );
  return (
    <div className="flex flex-col gap-3">
      {legacy ? (
        <Tooltip delay={300}>
          <Tooltip.Trigger role="presentation">{row}</Tooltip.Trigger>
          <Tooltip.Content>{LEGACY_POSE}</Tooltip.Content>
        </Tooltip>
      ) : (
        row
      )}
      {disclosure}
    </div>
  );
}
