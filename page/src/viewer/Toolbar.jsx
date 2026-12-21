import { useId, useRef, useState } from "react";
import {
  Button,
  Dropdown,
  Kbd,
  Label,
  ListBox,
  ScrollShadow,
  Select,
  Separator,
  Switch,
  ToggleButton,
  Toolbar as Bar,
  Tooltip,
} from "@heroui/react";
import { Camera, Comments, EllipsisVertical, Hand, MapPin } from "@gravity-ui/icons";
import { OVERRIDES } from "../render/kit.js";
import { useMedia } from "../ui.jsx";
import { MODES_OF } from "./compare.js";
import { CompareControl, PanelsControl } from "./CompareControls.jsx";
import LineupMenu from "./LineupMenu.jsx";
import LodControl from "./LodControl.jsx";
import ProfilePopover from "./ProfilePopover.jsx";
import ProfileSelect from "./ProfileSelect.jsx";
import SectionControl, { sectionWords } from "./SectionControl.jsx";
import SettingsPopover from "./SettingsPopover.jsx";
import ShowPopover from "./ShowPopover.jsx";
import StandControl from "./StandControl.jsx";

// below 640 px Section, Show, Lineup, Stand, Turntable and Notes move into the More Dropdown at the toolbar's end
// (ui-spec.md section 18)
const NARROW = "(max-width: 39.99rem)";

// The View select's names of the look ('none') and the kit's override views (render/kit.js OVERRIDES)
export const VIEW_NAMES = {
  none: "Material",
  clay: "Clay",
  wireframe: "Wireframe",
  normals: "Normals",
  matcap: "Matcap",
  "uv-checker": "UV checker",
  "vertex-colors": "Vertex colours",
  unlit: "Unlit",
};

// The viewer's toolbar (ui-spec.md section 18) above the canvas: a row of controls that wraps onto a next row where
// they do not fit, and below 640 px one row that scrolls sideways in a ScrollShadow. Its controls stand in ui-spec's
// order, left to right: Profile, Settings, View (with UV layout), Ortho, Views, LOD and Distance, Section, Show,
// Lineup, Stand, Turntable; at the right Panels, Compare, Pin, Notes, Adjust, Screenshot. Each control goes in at its
// place in that order. `view` is the viewer's state (url.js), its panels and compare mode as they show, `onView(patch)` changes it;
// `uvReason` says why the UV layout cannot show (null: it can), `ghostReason` why Ghost is off (null: it is not); on
// the `phone` Panels offers 1-2. `look` (look.js useLook's) and `version` are what the Profile select offers,
// onLook(key) chooses one, and about() reads panel A for the profile popover; `settings` is what SettingsPopover takes
// ({look, ui, values, onChange}). `lod` is what LodControl shows besides the view ({lod, gameReason, farAt, distance,
// shown, owner, onKeep, onStart}), and onLod(patch) its changes, which reach every panel; `bounds` are panel A's model's, which the
// section's offset runs across. `show` is what the Show popover takes ({xray, concept, figure, fit}: ShowPopover.jsx),
// `lineup` what the Lineup Dropdown takes (LineupMenu.jsx; without it there is none), `stand` what Stand takes
// (StandControl.jsx; without it there is none), `views` the host's Views Dropdown
// (ViewsMenu.jsx). `pin` is Pin mode and `notes` whether resolved and outdated pins show, each
// changed by its own call (onPin(on), onNotes(on)); without onPin neither shows. `adjust` is Adjust, {on, reason,
// onChange(on)}, while the version has a parts file (disabled with its reason while it cannot work); without it there
// is no Adjust. onScreenshot() takes a Screenshot; without it there is no Screenshot button.
export default function Toolbar({
  view,
  onView,
  uvReason,
  phone = false,
  ghostReason = null,
  look,
  version,
  onLook,
  about,
  settings,
  lod,
  onLod,
  bounds,
  show,
  lineup,
  stand,
  views,
  pin = false,
  onPin,
  notes = false,
  onNotes,
  adjust,
  onScreenshot,
}) {
  const reason = useId();
  const narrow = useMedia(NARROW);
  // below 640 px the More Dropdown opens the Section and Show popovers, which then hang from its button
  const more = useRef(null);
  const [sectionOpen, setSectionOpen] = useState(false);
  const [showOpen, setShowOpen] = useState(false);
  const [lineupOpen, setLineupOpen] = useState(false);
  const [standOpen, setStandOpen] = useState(false);
  const onCut = (cut) => onView({ cut });
  return (
    <ScrollShadow orientation="horizontal" hideScrollBar size={24} className="-mx-1 overflow-x-auto px-1 py-1">
      {/* a flex row at least as wide as its place, so the controls at the right sit at its right; from 640 px as wide as
          its place, wrapping: at 1440 px, beside the side panel, Section, the Turntable and the controls at the right go
          to a second row */}
      <Bar aria-label="3D viewer" className="flex w-max min-w-full sm:w-full sm:flex-wrap">
        <ProfileSelect look={look} version={version} reviewed={view.profile === "reviewed" && Boolean(version.build)} onChoose={onLook} />
        <ProfilePopover look={look} about={about} />
        <SettingsPopover {...settings} />
        <Select aria-label="View" selectedKey={view.override} onSelectionChange={(key) => key !== null && onView({ override: key })} className="w-40">
          {/* as tall as the small buttons beside it */}
          <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox aria-label="Views">
              {OVERRIDES.map((id) => (
                <ListBox.Item key={id} id={id} textValue={VIEW_NAMES[id]}>
                  {VIEW_NAMES[id]}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
            {/* the UV layout, an overlay over any view */}
            <Separator />
            <div className="flex flex-col gap-1 px-3 pt-2 pb-3">
              <Switch
                size="sm"
                isSelected={view.uv && !uvReason}
                isDisabled={Boolean(uvReason)}
                onChange={(uv) => onView({ uv })}
                aria-describedby={uvReason ? reason : undefined}
              >
                <Switch.Content>
                  <Switch.Control>
                    <Switch.Thumb />
                  </Switch.Control>
                  <Label className="text-sm">UV layout</Label>
                </Switch.Content>
              </Switch>
              {uvReason && (
                <p id={reason} className="text-xs text-muted">
                  {uvReason}
                </p>
              )}
            </div>
          </Select.Popover>
        </Select>
        <Tooltip delay={300}>
          <ToggleButton size="sm" isSelected={view.ortho} onChange={(ortho) => onView({ ortho })}>
            Ortho
          </ToggleButton>
          <Tooltip.Content className="flex items-center gap-2">
            Orthographic
            <Kbd>
              <Kbd.Content>O</Kbd.Content>
            </Kbd>
          </Tooltip.Content>
        </Tooltip>
        {views}
        <LodControl view={view} onView={onLod} {...lod} />
        {/* Section, Show and the Turntable go to a next row together */}
        {!narrow && (
          <div className="flex items-center gap-2">
            <SectionControl cut={view.cut} bounds={bounds} onCut={onCut} />
            <ShowPopover {...show} />
            {lineup && <LineupMenu {...lineup} />}
            {stand && <StandControl {...stand} />}
            <Tooltip delay={300}>
              <ToggleButton size="sm" isSelected={view.turn} onChange={(turn) => onView({ turn })} aria-keyshortcuts="T">
                Turntable
              </ToggleButton>
              <Tooltip.Content className="flex items-center gap-2">
                Orbit round the model
                <Kbd>
                  <Kbd.Content>T</Kbd.Content>
                </Kbd>
              </Tooltip.Content>
            </Tooltip>
          </div>
        )}
        {/* at the right, together on whichever row they reach: Panels, then Compare with 2 of them */}
        <div className="ms-auto flex items-center gap-2 sm:flex-wrap sm:justify-end">
          <PanelsControl panels={view.panels} most={phone ? 2 : 4} onView={onView} />
          {view.panels === 2 && <CompareControl modes={MODES_OF.model} cmp={view.cmp} reasons={{ ghost: ghostReason }} onView={onView} />}
          {onPin && (
            <>
              <Tooltip delay={300}>
                <ToggleButton size="sm" isSelected={pin} onChange={onPin} aria-keyshortcuts="N">
                  <MapPin aria-hidden />
                  Pin
                </ToggleButton>
                <Tooltip.Content className="flex items-center gap-2">
                  Pin a note
                  <Kbd>
                    <Kbd.Content>N</Kbd.Content>
                  </Kbd>
                </Tooltip.Content>
              </Tooltip>
              {!narrow && (
                <Tooltip delay={300}>
                  <ToggleButton size="sm" isSelected={notes} onChange={onNotes}>
                    <Comments aria-hidden />
                    Notes
                  </ToggleButton>
                  <Tooltip.Content>Show resolved and outdated notes</Tooltip.Content>
                </Tooltip>
              )}
            </>
          )}
          {adjust && (
            <Tooltip delay={300}>
              {/* a disabled button hears no hover and takes no focus: the tooltip's own trigger, a wrapper the pointer
                  reaches, carries the reason, and Tab while it does (an enabled Adjust is one Tab stop) */}
              <Tooltip.Trigger role="presentation" tabIndex={adjust.reason ? 0 : -1} className="inline-flex">
                <ToggleButton size="sm" isSelected={adjust.on && !adjust.reason} isDisabled={Boolean(adjust.reason)} onChange={adjust.onChange}>
                  <Hand aria-hidden />
                  Adjust
                </ToggleButton>
              </Tooltip.Trigger>
              <Tooltip.Content>{adjust.reason ?? "Move, turn and size the model's parts"}</Tooltip.Content>
            </Tooltip>
          )}
          {onScreenshot && (
            <Button size="sm" variant="secondary" onPress={onScreenshot}>
              <Camera aria-hidden />
              Screenshot
            </Button>
          )}
          {narrow && (
            <>
              <Dropdown>
                <Button ref={more} isIconOnly size="sm" variant="tertiary" aria-label="More">
                  <EllipsisVertical aria-hidden />
                </Button>
                <Dropdown.Popover placement="bottom end">
                  {/* Section, Show, Lineup and Stand open their own; Turntable and Notes are switched on and off in place */}
                  <Dropdown.Menu
                    aria-label="More"
                    onAction={(key) => ({ section: setSectionOpen, show: setShowOpen, lineup: setLineupOpen, stand: setStandOpen })[key]?.(true)}
                  >
                    <Dropdown.Item id="section" textValue="Section">
                      <Label>{sectionWords(view.cut)}</Label>
                    </Dropdown.Item>
                    <Dropdown.Item id="show" textValue="Show">
                      <Label>Show</Label>
                    </Dropdown.Item>
                    {lineup && (
                      <Dropdown.Item id="lineup" textValue="Lineup">
                        <Label>Lineup</Label>
                      </Dropdown.Item>
                    )}
                    {stand && (
                      <Dropdown.Item id="stand" textValue="Stand">
                        <Label>Stand</Label>
                      </Dropdown.Item>
                    )}
                    <Dropdown.Section
                      aria-label="Switches"
                      selectionMode="multiple"
                      selectedKeys={[view.turn && "turn", notes && "notes"].filter(Boolean)}
                      onSelectionChange={(keys) => {
                        const on = (key) => keys === "all" || keys.has(key);
                        if (on("turn") !== view.turn) onView({ turn: on("turn") });
                        if (onPin && on("notes") !== notes) onNotes(on("notes"));
                      }}
                    >
                      <Dropdown.Item id="turn" textValue="Turntable">
                        <Dropdown.ItemIndicator />
                        <Label>Turntable</Label>
                      </Dropdown.Item>
                      {onPin && (
                        <Dropdown.Item id="notes" textValue="Notes">
                          <Dropdown.ItemIndicator />
                          <Label>Notes</Label>
                        </Dropdown.Item>
                      )}
                    </Dropdown.Section>
                  </Dropdown.Menu>
                </Dropdown.Popover>
              </Dropdown>
              <SectionControl cut={view.cut} bounds={bounds} onCut={onCut} anchor={{ ref: more, isOpen: sectionOpen, onOpenChange: setSectionOpen }} />
              <ShowPopover {...show} anchor={{ ref: more, isOpen: showOpen, onOpenChange: setShowOpen }} />
              {lineup && <LineupMenu {...lineup} anchor={{ ref: more, isOpen: lineupOpen, onOpenChange: setLineupOpen }} />}
              {stand && <StandControl {...stand} anchor={{ ref: more, isOpen: standOpen, onOpenChange: setStandOpen }} />}
            </>
          )}
        </div>
      </Bar>
    </ScrollShadow>
  );
}
