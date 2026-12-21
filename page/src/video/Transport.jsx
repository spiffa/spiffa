import { Button, Chip, Description, Dropdown, Header, Kbd, Label, ListBox, Select, ToggleButton, Toolbar as Bar, Tooltip } from "@heroui/react";
import { ArrowRotateRight, BackwardStep, Camera, Comments, EllipsisVertical, ForwardStep, Frame, MapPin, Pause, Play } from "@gravity-ui/icons";
import { formatTime, frameSeconds } from "../media/time.js";
import { useMedia } from "../ui.jsx";
import { MODES_OF } from "../viewer/compare.js";
import { CompareControl } from "../viewer/CompareControls.jsx";
import { fileParam } from "../views/index.js";
import { GUIDES, zoneId } from "./guides.js";

// The video viewer's transport row (ui-spec.md section 33, Transport): section 18's Toolbar under the frame, wrapping
// where its controls do not fit, its times in font-mono tabular-nums.

// below 640 px Guides, Compare and Notes move into the More Dropdown at the row's end (section 33, Transport)
const NARROW = "(max-width: 39.99rem)";
const NO_ZONES = "This video names no UI zones";

// a control's tooltip: its words and its key
function Keyed({ label, shortcut, children }) {
  return (
    <Tooltip delay={300}>
      {children}
      <Tooltip.Content className="flex items-center gap-2">
        {label}
        <Kbd>
          <Kbd.Content>{shortcut}</Kbd.Content>
        </Kbd>
      </Tooltip.Content>
    </Tooltip>
  );
}

// an icon button of the row, a touch target of 44 px on the phone (section 33, Touch)
function IconButton({ label, shortcut, icon: Icon, onPress }) {
  return (
    <Keyed label={label} shortcut={shortcut}>
      <Button size="sm" variant="tertiary" isIconOnly aria-label={label} aria-keyshortcuts={shortcut} onPress={onPress} className="max-md:size-11">
        <Icon aria-hidden />
      </Button>
    </Keyed>
  );
}

// the File Select of the version's `videos`, `file` the one shown; onFile(key) another (views/index.js fileParam)
export function FileSelect({ videos, file, onFile }) {
  return (
    <Select aria-label="File" selectedKey={fileParam(file)} onSelectionChange={(key) => key !== null && onFile(String(key))} className="w-48">
      <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
        <Select.Value>{({ selectedText }) => selectedText}</Select.Value>
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox aria-label="Videos">
          {videos.map((f) => (
            <ListBox.Item key={fileParam(f)} id={fileParam(f)} textValue={f.name}>
              <div className="flex min-w-0 flex-col">
                <Label className="truncate">{f.name}</Label>
                <span className="truncate font-mono text-xs text-muted">{f.role}</span>
              </div>
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

// the Guides menu's items, Title safe, Action safe, 9:16 crop and one per UI zone of `zones` (names), or, with none, the
// disabled UI zones with its reason in a Tooltip (a disabled item hears no pointer: its label does)
function guideItems(zones) {
  const item = (id, name) => (
    <Dropdown.Item key={id} id={id} textValue={name}>
      <Dropdown.ItemIndicator />
      <Label>{name}</Label>
    </Dropdown.Item>
  );
  return [
    ...GUIDES.map(([id, name]) => item(id, name)),
    ...(zones.length
      ? zones.map((name) => item(zoneId(name), name))
      : [
          <Dropdown.Item key="zones" id="zones" textValue="UI zones" isDisabled>
            <Dropdown.ItemIndicator />
            <Tooltip delay={300}>
              <Tooltip.Trigger role="presentation" className="pointer-events-auto">
                <Label>UI zones</Label>
              </Tooltip.Trigger>
              <Tooltip.Content>{NO_ZONES}</Tooltip.Content>
            </Tooltip>
          </Dropdown.Item>,
        ]),
  ];
}

// a selection of the Guides menu as the guides' ids shown, in the menu's order
const guidesChosen = (keys, zones) => [...GUIDES.map(([id]) => id), ...zones.map(zoneId)].filter((id) => keys === "all" || keys.has(id));

// Guides, a Dropdown of checkboxes: `guides` {zones, shown, onGuides(ids)}
function GuidesMenu({ guides: { zones, shown, onGuides } }) {
  return (
    <Dropdown>
      <Button size="sm" variant="tertiary">
        <Frame aria-hidden />
        Guides
      </Button>
      <Dropdown.Popover placement="bottom end">
        <Dropdown.Menu aria-label="Guides" selectionMode="multiple" selectedKeys={shown} onSelectionChange={(keys) => onGuides(guidesChosen(keys, zones))}>
          {guideItems(zones)}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}

// Below 640 px, Guides (`guides`), in a comparison Compare (`compare`, or null) and with notes Notes (`notes`, {on,
// onNotes(on)}, or null) in one Dropdown at the row's end; a mode that cannot serve is disabled with its reason under it
function More({ guides: { zones, shown, onGuides }, compare, notes }) {
  return (
    <Dropdown>
      <Button isIconOnly size="sm" variant="tertiary" aria-label="More" className="max-md:size-11">
        <EllipsisVertical aria-hidden />
      </Button>
      <Dropdown.Popover placement="bottom end">
        <Dropdown.Menu aria-label="More" disabledKeys={compare ? MODES_OF.video.filter(([id]) => compare.reasons[id]).map(([id]) => id) : []}>
          <Dropdown.Section aria-label="Guides" selectionMode="multiple" selectedKeys={shown} onSelectionChange={(keys) => onGuides(guidesChosen(keys, zones))}>
            <Header>Guides</Header>
            {guideItems(zones)}
          </Dropdown.Section>
          {compare && (
            <Dropdown.Section
              aria-label="Compare"
              selectionMode="single"
              selectedKeys={[compare.cmp]}
              onSelectionChange={(keys) => {
                const [key] = [...keys];
                if (key) compare.onCmp(String(key));
              }}
            >
              <Header>Compare</Header>
              {MODES_OF.video.map(([id, name]) => (
                <Dropdown.Item key={id} id={id} textValue={name}>
                  <Dropdown.ItemIndicator />
                  <div className="flex min-w-0 flex-col">
                    <Label>{name}</Label>
                    {compare.reasons[id] && <Description>{compare.reasons[id]}</Description>}
                  </div>
                </Dropdown.Item>
              ))}
            </Dropdown.Section>
          )}
          {notes && (
            <Dropdown.Section aria-label="Notes" selectionMode="multiple" selectedKeys={notes.on ? ["notes"] : []} onSelectionChange={(keys) => notes.onNotes(keys === "all" || keys.has("notes"))}>
              <Header>Notes</Header>
              <Dropdown.Item id="notes" textValue="Notes">
                <Dropdown.ItemIndicator />
                <div className="flex min-w-0 flex-col">
                  <Label>Notes</Label>
                  <Description>Show resolved and outdated notes</Description>
                </div>
              </Dropdown.Item>
            </Dropdown.Section>
          )}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}

// The row, left to right: File (`videos`, shown with more than one; `file`, onFile); Play or Pause (`playing`,
// onPlay()), Step back and Step forward (onStep(by)); the time of `frame` with its number, of `count` frames at `rate`;
// `speed`'s Chip while J or L run at other than 1× ("2×", "−1×"; null: none); In and Out (onIn(), onOut()) with the
// range of `inAt` and `outAt` (frames, null when unset) once one is set; Loop (`loop`, onLoop(on)). At the right,
// `chips`, the frames' own states, then Guides (`guides`, {zones, shown, onGuides(ids)}: the file's UI zones' names,
// the guides' ids shown) and, in a comparison, Compare (`compare`, {cmp, reasons, onCmp(id)}, reasons {id: why a mode
// cannot serve}; null: none); then, with the notes (`notes`, {pin, onPin(on), on, onNotes(on), onScreenshot()}; null:
// none), Pin (N), Notes (whether resolved and outdated notes show) and Screenshot; below 640 px Guides, Compare and Notes
// in More.
export default function Transport(props) {
  const { videos, file, onFile, playing, onPlay, onStep, frame, count, rate, speed, inAt, outAt, onIn, onOut, loop, onLoop, chips, guides, compare, notes } = props;
  const narrow = useMedia(NARROW);
  const time = (n) => formatTime(frameSeconds(n, rate));
  const ranged = inAt !== null || outAt !== null;
  return (
    <Bar aria-label="Video transport" className="flex w-full flex-wrap items-center">
      {videos.length > 1 && <FileSelect videos={videos} file={file} onFile={onFile} />}
      <IconButton label={playing ? "Pause" : "Play"} shortcut="K" icon={playing ? Pause : Play} onPress={onPlay} />
      <IconButton label="Step back" shortcut="←" icon={BackwardStep} onPress={() => onStep(-1)} />
      <IconButton label="Step forward" shortcut="→" icon={ForwardStep} onPress={() => onStep(1)} />
      <span data-video-time="" data-frame={frame} className="flex items-baseline gap-2 font-mono text-sm whitespace-nowrap tabular-nums">
        {time(frame)}
        <span className="text-muted">{`f ${frame}`}</span>
        <span className="text-muted">{`/ ${time(count)}`}</span>
      </span>
      {speed && (
        <Chip size="sm" variant="soft">
          <Chip.Label className="font-mono tabular-nums">{speed}</Chip.Label>
        </Chip>
      )}
      <div className="flex items-center gap-2">
        <Keyed label="Set In" shortcut="I">
          <Button size="sm" variant="tertiary" aria-keyshortcuts="I" onPress={onIn}>
            In
          </Button>
        </Keyed>
        <Keyed label="Set Out" shortcut="O">
          <Button size="sm" variant="tertiary" aria-keyshortcuts="O" onPress={onOut}>
            Out
          </Button>
        </Keyed>
        {ranged && (
          <span data-video-range="" className="font-mono text-sm whitespace-nowrap text-muted tabular-nums">
            {`${inAt === null ? "" : time(inAt)}–${outAt === null ? "" : time(outAt)}`}
          </span>
        )}
        <Keyed label="Loop" shortcut="Shift+L">
          <ToggleButton size="sm" isSelected={loop} onChange={onLoop} aria-keyshortcuts="Shift+L">
            <ArrowRotateRight aria-hidden />
            Loop
          </ToggleButton>
        </Keyed>
      </div>
      <div className="ms-auto flex flex-wrap items-center justify-end gap-2">
        {chips}
        {!narrow && (
          <>
            <GuidesMenu guides={guides} />
            {compare && <CompareControl modes={MODES_OF.video} cmp={compare.cmp} reasons={compare.reasons} onView={({ cmp }) => compare.onCmp(cmp)} />}
          </>
        )}
        {notes && (
          <>
            <Keyed label="Pin a note" shortcut="N">
              <ToggleButton size="sm" isSelected={notes.pin} onChange={notes.onPin} aria-keyshortcuts="N" className="max-md:h-11">
                <MapPin aria-hidden />
                Pin
              </ToggleButton>
            </Keyed>
            {!narrow && (
              <Tooltip delay={300}>
                <ToggleButton size="sm" isSelected={notes.on} onChange={notes.onNotes}>
                  <Comments aria-hidden />
                  Notes
                </ToggleButton>
                <Tooltip.Content>Show resolved and outdated notes</Tooltip.Content>
              </Tooltip>
            )}
            <Button size="sm" variant="secondary" onPress={notes.onScreenshot} className="max-md:h-11">
              <Camera aria-hidden />
              Screenshot
            </Button>
          </>
        )}
        {narrow && <More guides={guides} compare={compare} notes={notes} />}
      </div>
    </Bar>
  );
}
