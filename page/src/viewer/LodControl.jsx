import { useId } from "react";
import { Button, Description, Header, Label, ListBox, Select, Separator, Slider, Switch } from "@heroui/react";
import { autoReason, detectedLine, lastFrom, levelLine, levelName } from "./levels.js";
import { DISTANCE, distanceMax } from "./url.js";

// The toolbar's LOD select and Distance slider (ui-spec.md section 18, Toolbar and LOD levels): the version's levels,
// Auto (by distance), which draws the level whose rule the camera meets, and As in the game, which places them all for
// the profile's pickLod to choose from (render/panel.js setModels, lod 'auto' and 'game'); detected levels and, for the
// owner, Keep these levels; then how far the camera stands from the bounds' centre and, for the owner, Start <Name>
// here.

// The muted line under the canvas while As in the game is on, from panel A's diagnostics().lod {role, farAt, next}: the
// level the game draws at this distance, and the level its choice changes to from the one at 1 m and where (none, when
// it does not change within reach): "The game draws Model at this distance (Far from 159.6 m)"
export function gameLine({ role, farAt, next }) {
  const from = farAt === null ? "" : ` (${levelName(next)} from ${farAt.toFixed(1)} m)`;
  return `The game draws ${levelName(role)} at this distance${from}`;
}

// metres as the slider says them: "12.5 m"
const METRES = { style: "unit", unit: "meter", unitDisplay: "short", maximumFractionDigits: 1 };

// a switch under the select's levels, with the reason it is greyed under it
function LodSwitch({ label, on, reason, onChange }) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1">
      <Switch size="sm" isSelected={on} isDisabled={Boolean(reason) && !on} onChange={onChange} aria-describedby={reason ? id : undefined}>
        <Switch.Content>
          <Switch.Control>
            <Switch.Thumb />
          </Switch.Control>
          <Label className="text-sm">{label}</Label>
        </Switch.Content>
      </Switch>
      {reason && (
        <p id={id} className="text-xs text-muted">
          {reason}
        </p>
      )}
    </div>
  );
}

// `view` is the viewer's state (url.js) and onView(patch) changes it. `lod` is the version's levels (levels.js
// versionLevels: {levels, source}); gameReason says why As in the game cannot be turned on (null: it can); farAt is
// where the game's choice changes, when the profile reports one (the slider then reaches 1.2 times as far, and under
// Auto 1.2 times as far as the last level starts); distance is the camera's distance in metres; shown the key of the
// level panel A draws (null while it is not known). `owner` shows the owner's buttons: onKeep() keeps detected levels,
// onStart(key, metres) starts a level at a distance.
export default function LodControl({ view, lod, gameReason, farAt, distance, shown, owner, onKeep, onStart, onView }) {
  const { levels, source } = lod;
  const game = view.lod === "game";
  const auto = view.lod === "auto";
  const farthest = distanceMax(auto ? lastFrom(levels) : farAt);
  const detected = detectedLine(lod);
  const chosen = levels.find((l) => l.key === view.role);
  // the level shown, which Start <Name> here starts at the Distance shown: one after the first, of levels more than the
  // plain files
  const level = source === "files" ? null : levels.find((l, i) => i > 0 && l.key === shown);
  return (
    <>
      <Select
        aria-label="LOD"
        // a version with no model or LOD file (a round's candidates) selects none
        placeholder="LOD"
        selectedKey={game || auto ? null : view.role}
        // a level chosen is shown as it is: Auto and As in the game go off
        onSelectionChange={(role) => role !== null && onView({ role, lod: null })}
        className="w-36"
      >
        {/* as tall as the small buttons beside it */}
        <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
          {/* no level is selected while Auto or the game chooses: their words in the value's own colour, not a placeholder's;
              a level chosen reads as its name, without its rule */}
          <Select.Value className={game || auto ? "text-current" : undefined}>
            {({ defaultChildren }) => (game ? "As in the game" : auto ? "Auto" : chosen ? levelName(chosen) : defaultChildren)}
          </Select.Value>
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover className="min-w-64">
          <ListBox aria-label="LOD files">
            <ListBox.Section>
              <Header>Levels</Header>
              {levels.map((l) => (
                <ListBox.Item key={l.key} id={l.key} textValue={levelName(l)}>
                  <div className="flex min-w-0 flex-col">
                    <Label elementType="span">{levelLine(l)}</Label>
                    {/* a level of nodes names its file as a key is named */}
                    {l.nodes?.length > 0 && <Description>{`nodes in ${levelName(l.file)}`}</Description>}
                  </div>
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox.Section>
          </ListBox>
          {/* Auto's and the game's choice among them, exclusive; while either is on, role stays for when it is turned off */}
          <Separator />
          <div className="flex flex-col gap-2 px-3 pt-2 pb-3">
            <LodSwitch label="Auto (by distance)" on={auto} reason={autoReason(levels)} onChange={(on) => onView({ lod: on ? "auto" : null })} />
            <LodSwitch label="As in the game" on={game} reason={gameReason} onChange={(on) => onView({ lod: on ? "game" : null })} />
            {detected && (
              <div className="flex flex-col items-start gap-1">
                <p className="text-xs text-muted">{detected}</p>
                {owner && (
                  <Button size="sm" variant="tertiary" onPress={onKeep}>
                    Keep these levels
                  </Button>
                )}
              </div>
            )}
          </div>
        </Select.Popover>
      </Select>
      <Slider
        minValue={DISTANCE.min}
        maxValue={farthest}
        step={DISTANCE.step}
        value={Math.min(farthest, Math.max(DISTANCE.min, distance))}
        onChange={(d) => onView({ distance: d })}
        formatOptions={METRES}
        // one row: the label, the track, the value
        className="w-64 grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 [grid-template-areas:'label_track_output']"
      >
        <Label className="text-sm font-normal">Distance</Label>
        <Slider.Output className="min-w-14 text-end text-sm font-normal text-muted" />
        <Slider.Track>
          <Slider.Fill />
          <Slider.Thumb />
        </Slider.Track>
      </Slider>
      {owner && level && (
        <Button size="sm" variant="tertiary" onPress={() => onStart(level.key, Math.round(distance / DISTANCE.step) * DISTANCE.step)}>
          {`Start ${levelName(level)} here`}
        </Button>
      )}
    </>
  );
}
